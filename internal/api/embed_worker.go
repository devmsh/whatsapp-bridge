package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"time"

	"whatsapp-bridge-v2/internal/db"
	"whatsapp-bridge-v2/internal/embed"
	"whatsapp-bridge-v2/internal/embed/adapters"
)

// EmbedWorker is the second signal for the meeting scanner.
//
// The keyword rule misses many meetings. So a small local model gives each
// message a vector (a list of numbers that holds its meaning), and a tiny
// classifier scores how "meeting-like" each vector is. The scanner counts a
// message when the keyword rule matches OR the score is in the top 10%.
//
// Two jobs run here:
//   - Embed: every few minutes, give a vector to messages that have none yet
//     (newest first, a few hundred per pass). Old messages get one through the
//     same loop, so there is no separate backfill.
//   - Train: fit the classifier on start, every 24 hours, and once when the
//     first backfill is done. Labels come from meetings already found.
//
// Until the model and the classifier are ready, the scanner works exactly as
// before, with the keyword rule only.
type EmbedWorker struct {
	s        *Server
	enabled  bool
	modelDir string

	// The adapter hooks. Tests replace them with fakes.
	modelReady    func(dir string) bool
	downloadModel func(ctx context.Context, dir string) error
	openModel     func(ctx context.Context, dir string) (embed.Embedder, error)
	removeModel   func(dir string)

	mu          sync.Mutex
	emb         embed.Embedder
	clf         *embed.Classifier
	state       string // off | waiting | downloading | loading | ready | error
	lastErr     string
	lastPassAt  int64
	lastPassN   int
	trainNote   string // why there is no classifier, when there is none
	drainedOnce bool
	wipedOnce   bool // model files were deleted once after a failed load
}

const (
	embedStartDelay   = 2 * time.Minute // let the boot-time sync settle first
	embedTick         = 2 * time.Minute
	embedBacklogTick  = 30 * time.Second // when the last pass was full
	embedPassSize     = 256
	embedRetrainEvery = 24 * time.Hour
	embedRetryModel   = time.Hour // after a failed download or load
	embedMinPositives = 50
	// At most this many negatives are used to train (a fixed-seed sample).
	// Every positive is kept.
	embedMaxNegatives  = 20000
	embedClassifierKey = "embed_meeting_classifier"
)

func newEmbedWorker(s *Server, enabled bool, modelDir string) *EmbedWorker {
	w := &EmbedWorker{
		s:             s,
		enabled:       enabled,
		modelDir:      modelDir,
		modelReady:    adapters.E5SmallReady,
		downloadModel: adapters.DownloadE5Small,
		openModel: func(ctx context.Context, dir string) (embed.Embedder, error) {
			return adapters.NewHugot(ctx, dir)
		},
		removeModel: adapters.RemoveE5Small,
		state:       "waiting",
	}
	if !enabled {
		w.state = "off"
	}
	return w
}

// Start launches the background loop. It does nothing when the feature is off.
func (w *EmbedWorker) Start() {
	if !w.enabled {
		return
	}
	// A classifier saved by an earlier run can score the stored vectors at
	// once, even before the model is loaded again.
	w.loadSavedClassifier()
	go w.run(context.Background())
}

func (w *EmbedWorker) run(ctx context.Context) {
	time.Sleep(embedStartDelay)
	for !w.prepareModel(ctx) {
		time.Sleep(embedRetryModel)
	}
	w.train()

	for {
		n, err := w.pass(ctx)
		if err != nil {
			fmt.Printf("embed: pass failed: %v\n", err)
		}
		// Train once when the first backfill is done, so the classifier does
		// not wait a whole day to see the old messages.
		if err == nil && n == 0 {
			w.mu.Lock()
			first := !w.drainedOnce
			w.drainedOnce = true
			w.mu.Unlock()
			if first {
				w.train()
			}
		}
		if w.trainDue() {
			w.train()
		}
		wait := embedTick
		if n >= embedPassSize {
			wait = embedBacklogTick
		}
		time.Sleep(wait)
	}
}

// prepareModel downloads the model files when missing, then loads them. It
// returns false when this did not work; the caller tries again later.
func (w *EmbedWorker) prepareModel(ctx context.Context) bool {
	if !w.modelReady(w.modelDir) {
		w.setState("downloading", "")
		fmt.Printf("embed: model not found in %s, downloading (about 490 MB)\n", w.modelDir)
		if err := w.downloadModel(ctx, w.modelDir); err != nil {
			w.setState("error", "download: "+err.Error())
			fmt.Printf("embed: download failed: %v\n", err)
			return false
		}
	}
	w.setState("loading", "")
	emb, err := w.openModel(ctx, w.modelDir)
	if err != nil {
		w.setState("error", "load: "+err.Error())
		fmt.Printf("embed: load failed: %v\n", err)
		// A file may be broken (a cut copy, a bad disk write). Delete the
		// files once, so the next try downloads them fresh. Only once: if a
		// fresh download fails to load too, the problem is not the files.
		w.mu.Lock()
		wipe := !w.wipedOnce
		w.wipedOnce = true
		w.mu.Unlock()
		if wipe {
			fmt.Printf("embed: deleting the model files in %s, they will be downloaded again\n", w.modelDir)
			w.removeModel(w.modelDir)
		}
		return false
	}
	w.mu.Lock()
	w.emb = emb
	w.mu.Unlock()
	w.setState("ready", "")
	fmt.Printf("embed: model %s ready\n", emb.Name())
	return true
}

func (w *EmbedWorker) setState(state, errMsg string) {
	w.mu.Lock()
	w.state, w.lastErr = state, errMsg
	w.mu.Unlock()
}

func (w *EmbedWorker) embedder() embed.Embedder {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.emb
}

// pass gives vectors to up to embedPassSize messages. It returns how many.
func (w *EmbedWorker) pass(ctx context.Context) (int, error) {
	emb := w.embedder()
	if emb == nil {
		return 0, nil
	}
	store := w.s.store
	// A chat hidden after it got vectors loses them here.
	store.DeleteHiddenEmbeddings()

	// Hidden, archived and deleted chats, in both JID forms (phone and LID).
	excludedList := store.AIExcludedJIDsWithTwins()
	excluded := make(map[string]bool, len(excludedList))
	for _, j := range excludedList {
		excluded[j] = true
	}
	cands, err := store.MessagesToEmbed(emb.Name(), excludedList, embedPassSize)
	if err != nil {
		return 0, err
	}
	keep := cands[:0]
	texts := make([]string, 0, len(cands))
	for _, c := range cands {
		if excluded[c.ChatJID] || c.Text == "" {
			continue
		}
		keep = append(keep, c)
		texts = append(texts, c.Text)
	}
	if len(keep) == 0 {
		w.notePass(0)
		return 0, nil
	}
	vecs, err := emb.Embed(ctx, texts)
	if err != nil {
		return 0, err
	}
	if len(vecs) != len(keep) {
		return 0, fmt.Errorf("model gave %d vectors for %d texts", len(vecs), len(keep))
	}
	rows := make([]db.MessageEmbedding, len(keep))
	for i, c := range keep {
		rows[i] = db.MessageEmbedding{MessageID: c.MessageID, ChatJID: c.ChatJID, Vec: embed.EncodeVec(vecs[i])}
	}
	// SaveEmbeddings checks the excluded chats once more, right before it
	// writes: a chat may have been hidden while the model was running.
	if err := store.SaveEmbeddings(emb.Name(), rows); err != nil {
		return 0, err
	}
	w.notePass(len(rows))
	return len(rows), nil
}

func (w *EmbedWorker) notePass(n int) {
	w.mu.Lock()
	w.lastPassAt = time.Now().Unix()
	w.lastPassN = n
	w.mu.Unlock()
}

func (w *EmbedWorker) trainDue() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.clf == nil {
		// No classifier: try again a day after the last try.
		_, at, _ := w.s.store.GetSyncState(embedClassifierKey + "_tried_at")
		return at == 0 || time.Since(time.Unix(at, 0)) >= embedRetrainEvery
	}
	return time.Since(time.Unix(w.clf.TrainedAt, 0)) >= embedRetrainEvery
}

// modelName is the model the vectors come from. When the model is not loaded
// yet, the saved classifier's model is used.
func (w *EmbedWorker) modelName() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.emb != nil {
		return w.emb.Name()
	}
	if w.clf != nil {
		return w.clf.Model
	}
	return adapters.E5SmallName
}

// train fits a new classifier from the meetings found so far. With fewer
// than embedMinPositives meeting messages it keeps no classifier, and the
// scanner uses the keyword rule only.
func (w *EmbedWorker) train() {
	store := w.s.store
	store.PutSyncState(embedClassifierKey+"_tried_at", time.Now().Format(time.RFC3339))
	model := w.modelName()
	set, err := store.MeetingTrainingSet(model, store.AIExcludedJIDsWithTwins(), embedMaxNegatives)
	if err != nil {
		w.noteTrain(nil, "training data: "+err.Error())
		return
	}
	examples := set.Examples
	x := make([][]float32, 0, len(examples))
	y := make([]bool, 0, len(examples))
	pos := 0
	for _, ex := range examples {
		v := embed.DecodeVec(ex.Vec)
		if v == nil {
			continue
		}
		x = append(x, v)
		y = append(y, ex.Meeting)
		if ex.Meeting {
			pos++
		}
	}
	if pos < embedMinPositives {
		w.noteTrain(nil, fmt.Sprintf("only %d meeting messages have a vector, need %d", pos, embedMinPositives))
		store.PutSyncState(embedClassifierKey, "")
		return
	}
	t0 := time.Now()
	clf, err := embed.Train(x, y, embed.TrainOptions{})
	if err != nil {
		w.noteTrain(nil, "train: "+err.Error())
		return
	}
	clf.Model = model
	clf.TrainedAt = time.Now().Unix()
	clf.NegativesTotal = set.NegativesTotal
	if b, err := json.Marshal(clf); err == nil {
		store.PutSyncState(embedClassifierKey, string(b))
	}
	w.noteTrain(clf, "")
	fmt.Printf("embed: classifier trained on %d messages (%d meetings, %d of %d others sampled, %d skipped) in %s, AUC %.3f, threshold %.3f\n",
		len(x), pos, clf.Negatives, set.NegativesTotal, clf.Skipped, time.Since(t0).Round(time.Millisecond), clf.AUCTrain, clf.Threshold)
}

func (w *EmbedWorker) noteTrain(clf *embed.Classifier, note string) {
	w.mu.Lock()
	w.clf, w.trainNote = clf, note
	w.mu.Unlock()
}

func (w *EmbedWorker) loadSavedClassifier() {
	v, _, _ := w.s.store.GetSyncState(embedClassifierKey)
	if v == "" {
		return
	}
	var c embed.Classifier
	if json.Unmarshal([]byte(v), &c) != nil || len(c.Weights) == 0 || c.Positives < embedMinPositives {
		return
	}
	w.mu.Lock()
	w.clf = &c
	w.mu.Unlock()
}

// Classifier returns the current meeting classifier, or nil when there is
// none (then only the keyword rule counts). Safe on a nil worker.
func (w *EmbedWorker) Classifier() *embed.Classifier {
	if w == nil {
		return nil
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.enabled {
		return nil
	}
	return w.clf
}

// embedStatus is what GET /api/v2/embeddings/status returns.
type embedStatus struct {
	Enabled    bool             `json:"enabled"`
	ModelReady bool             `json:"model_ready"`
	State      string           `json:"state"`
	Error      string           `json:"error,omitempty"`
	Model      string           `json:"model"`
	ModelDir   string           `json:"model_dir"`
	Embedded   int              `json:"embedded"`
	Waiting    int              `json:"waiting"`
	LastPassAt int64            `json:"last_pass_at,omitempty"`
	LastPassN  int              `json:"last_pass_count"`
	Classifier embedClassStatus `json:"classifier"`
}

type embedClassStatus struct {
	Ready     bool `json:"ready"`
	Positives int  `json:"positives"`
	// Negatives is the sample used to train (at most embedMaxNegatives);
	// NegativesTotal is how many there were before sampling.
	Negatives      int     `json:"negatives"`
	NegativesTotal int     `json:"negatives_total"`
	SampleSize     int     `json:"sample_size"` // positives + sampled negatives
	Skipped        int     `json:"skipped"`
	Threshold      float64 `json:"threshold"`
	TrainedAt      int64   `json:"trained_at"`
	AUCTrain       float64 `json:"auc_train"`
	Note           string  `json:"note,omitempty"`
}

func (w *EmbedWorker) status() embedStatus {
	model := w.modelName()
	w.mu.Lock()
	st := embedStatus{
		Enabled:    w.enabled,
		ModelReady: w.emb != nil,
		State:      w.state,
		Error:      w.lastErr,
		Model:      model,
		ModelDir:   w.modelDir,
		LastPassAt: w.lastPassAt,
		LastPassN:  w.lastPassN,
	}
	if c := w.clf; c != nil {
		st.Classifier = embedClassStatus{
			Ready: true, Positives: c.Positives, Negatives: c.Negatives,
			NegativesTotal: c.NegativesTotal, SampleSize: c.Positives + c.Negatives, Skipped: c.Skipped,
			Threshold: c.Threshold, TrainedAt: c.TrainedAt, AUCTrain: c.AUCTrain,
		}
	} else {
		st.Classifier.Note = w.trainNote
	}
	enabled := w.enabled
	w.mu.Unlock()
	if enabled {
		st.Embedded, st.Waiting = w.s.store.EmbeddingCounts(model, w.s.store.AIExcludedJIDsWithTwins())
	}
	return st
}

// handleEmbeddingsStatus reports the embedding filter.
// GET /api/v2/embeddings/status
func (s *Server) handleEmbeddingsStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w)
		return
	}
	if s.embedder == nil {
		jsonError(w, 503, "embedding worker not initialised")
		return
	}
	jsonOK(w, s.embedder.status())
}

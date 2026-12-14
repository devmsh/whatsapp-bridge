package api

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"go.mau.fi/whatsmeow"
	waE2E "go.mau.fi/whatsmeow/proto/waE2E"
	"google.golang.org/protobuf/proto"
)

// Listen-first voice replies.
//
// The user never sends a voice note blind. First POST /voice-preview makes
// the voice note and keeps it on disk. The user listens to it (GET). Only
// then POST /voice-preview/{id}/send sends exactly that file. The sha256 is
// checked, so the file the user heard is the file that goes out.

const (
	// voiceDeliveryTag tells eleven_v3 how to say the text. Other models
	// would read it out loud, so it is only added for models with tags.
	voiceDeliveryTag = "[casual, low and unhurried voice]"
	// voicePreviewMaxAge: older previews are deleted.
	voicePreviewMaxAge = time.Hour
	// voiceHeardTimeout: the longest we wait for whisper.
	voiceHeardTimeout = 60 * time.Second
)

// voicePreviewIDRe: ids are 32 hex chars. Anything else is refused, so an id
// can never point outside the preview folder.
var voicePreviewIDRe = regexp.MustCompile(`^[0-9a-f]{32}$`)

// voicePreview is the JSON sidecar next to each preview .ogg file.
type voicePreview struct {
	ID        string  `json:"id"`
	JID       string  `json:"jid"`
	Text      string  `json:"text"`
	SHA256    string  `json:"sha256"`
	Seconds   float64 `json:"seconds"`
	Waveform  []byte  `json:"waveform"`
	CreatedAt int64   `json:"created_at"`
}

// ffmpegPath finds ffmpeg. The LaunchAgent PATH may not have Homebrew, so
// fall back to the Homebrew path. Returns "" when there is no ffmpeg.
func ffmpegPath() string { return findTool("ffmpeg") }

// ffprobePath finds ffprobe the same way.
func ffprobePath() string { return findTool("ffprobe") }

func findTool(name string) string {
	if p, err := exec.LookPath(name); err == nil {
		return p
	}
	p := "/opt/homebrew/bin/" + name
	if _, err := os.Stat(p); err == nil {
		return p
	}
	return ""
}

// modelSupportsAudioTags: only eleven_v3 reads tags like [casual].
func modelSupportsAudioTags(model string) bool {
	return strings.HasPrefix(model, "eleven_v3")
}

func (s *Server) voicePreviewDir() string {
	return filepath.Join(s.mediaDir, "voice-previews")
}

func (s *Server) voicePreviewPaths(id string) (ogg, side string) {
	dir := s.voicePreviewDir()
	return filepath.Join(dir, id+".ogg"), filepath.Join(dir, id+".json")
}

// loadVoicePreview reads the sidecar of one preview.
func (s *Server) loadVoicePreview(id string) (voicePreview, error) {
	var p voicePreview
	if !voicePreviewIDRe.MatchString(id) {
		return p, errors.New("bad id")
	}
	_, side := s.voicePreviewPaths(id)
	b, err := os.ReadFile(side)
	if err != nil {
		return p, err
	}
	err = json.Unmarshal(b, &p)
	return p, err
}

func (s *Server) deleteVoicePreview(id string) {
	ogg, side := s.voicePreviewPaths(id)
	os.Remove(ogg)
	os.Remove(side)
	os.Remove(voiceSendingPath(ogg))
}

// voiceSendingPath is where a preview .ogg moves while it is being sent.
func voiceSendingPath(ogg string) string {
	return strings.TrimSuffix(ogg, ".ogg") + ".sending.ogg"
}

// claimVoicePreview moves the preview file to its "sending" name. A rename
// is atomic, so only one send request can win; a second one at the same
// time gets an error. The caller calls release when the send failed, so the
// user can try again.
func (s *Server) claimVoicePreview(id string) (path string, release func(), err error) {
	ogg, _ := s.voicePreviewPaths(id)
	sending := voiceSendingPath(ogg)
	if err := os.Rename(ogg, sending); err != nil {
		return "", nil, err
	}
	return sending, func() { os.Rename(sending, ogg) }, nil
}

// sweepVoicePreviews deletes previews older than voicePreviewMaxAge. It is
// cheap (one folder read), so it runs each time a preview is made.
func (s *Server) sweepVoicePreviews(now time.Time) {
	entries, err := os.ReadDir(s.voicePreviewDir())
	if err != nil {
		return
	}
	for _, e := range entries {
		info, err := e.Info()
		if err != nil || e.IsDir() {
			continue
		}
		if now.Sub(info.ModTime()) > voicePreviewMaxAge {
			os.Remove(filepath.Join(s.voicePreviewDir(), e.Name()))
		}
	}
}

// processVoice makes the voice note from the TTS file:
//  1. tighten: long pauses are cut down. We use ffmpeg silenceremove and keep
//     it simple: every stop longer than ~0.12 s becomes ~0.12 s, and quiet
//     audio at the start is trimmed. (voice.py does a finer cut; this is
//     close enough for a short reply.)
//  2. convert to OGG/Opus, mono, 48 kHz, 32 kbps (what WhatsApp voice notes use).
//
// Then it reads the length (ffprobe) and a 64-value waveform (0-100).
func processVoice(ctx context.Context, src, dst string) (seconds float64, waveform []byte, err error) {
	ffmpeg := ffmpegPath()
	if ffmpeg == "" {
		return 0, nil, errors.New("ffmpeg not found; install with: brew install ffmpeg")
	}
	tighten := "silenceremove=start_periods=1:start_threshold=-45dB:" +
		"stop_periods=-1:stop_duration=0.12:stop_threshold=-45dB"
	out, err := exec.CommandContext(ctx, ffmpeg, "-hide_banner", "-loglevel", "error", "-y",
		"-i", src, "-af", tighten,
		"-c:a", "libopus", "-b:a", "32k", "-ac", "1", "-ar", "48000", "-vn", dst).CombinedOutput()
	if err != nil {
		return 0, nil, fmt.Errorf("ffmpeg: %v: %s", err, snippet(string(out), 240))
	}
	if probe := ffprobePath(); probe != "" {
		if b, err := exec.CommandContext(ctx, probe, "-v", "quiet", "-show_entries", "format=duration",
			"-of", "csv=p=0", dst).Output(); err == nil {
			seconds, _ = strconv.ParseFloat(strings.TrimSpace(string(b)), 64)
		}
	}
	pcm, err := exec.CommandContext(ctx, ffmpeg, "-hide_banner", "-loglevel", "error",
		"-i", dst, "-ac", "1", "-ar", "8000", "-f", "s16le", "-").Output()
	if err == nil {
		waveform = waveformFromPCM(pcm)
		if seconds == 0 {
			seconds = float64(len(pcm)/2) / 8000
		}
	}
	if waveform == nil {
		waveform = make([]byte, 64)
	}
	return seconds, waveform, nil
}

// heardText transcribes the preview with the local whisper, so the user can
// see what the voice really said. "" when whisper is missing or slow.
func heardText(path string) string {
	bin := detectWhisperBinary()
	if bin == "" || findWhisperModel() == "" {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), voiceHeardTimeout)
	defer cancel()
	text, err := whisperTranscribe(ctx, bin, path)
	if err != nil {
		return ""
	}
	return text
}

func fileSHA256(path string) (string, []byte, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", nil, err
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), data, nil
}

func newVoicePreviewID() string {
	b := make([]byte, 16)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// handleVoicePreview routes /api/v2/voice-preview and /api/v2/voice-preview/{id}[/send].
func (s *Server) handleVoicePreview(w http.ResponseWriter, r *http.Request) {
	rest := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/v2/voice-preview"), "/")
	if rest == "" {
		s.handleVoicePreviewCreate(w, r)
		return
	}
	parts := strings.Split(rest, "/")
	id := parts[0]
	if !voicePreviewIDRe.MatchString(id) {
		jsonError(w, 404, "not found")
		return
	}
	switch {
	case len(parts) == 2 && parts[1] == "send":
		s.handleVoicePreviewSend(w, r, id)
	case len(parts) == 1:
		s.handleVoicePreviewFile(w, r, id)
	default:
		jsonError(w, 404, "not found")
	}
}

// handleVoicePreviewCreate makes a voice note and keeps it for listening.
//
// POST /api/v2/voice-preview {jid, text} -> {id, url, duration_s, heard}
func (s *Server) handleVoicePreviewCreate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w)
		return
	}
	var req struct {
		JID  string `json:"jid"`
		Text string `json:"text"`
	}
	if err := decodeJSON(r, &req); err != nil {
		jsonError(w, 400, "invalid JSON")
		return
	}
	req.Text = strings.TrimSpace(req.Text)
	if req.JID == "" || req.Text == "" {
		jsonError(w, 400, "jid and text are required")
		return
	}
	if !s.guardChatAccess(w, r, req.JID) {
		return
	}
	if s.notAllowedForAI(w, req.JID) {
		return
	}
	if s.cfg == nil || s.cfg.ElevenLabsAPIKey == "" || s.cfg.ElevenLabsVoiceID == "" {
		jsonError(w, 400, "voice is not set up: set ELEVENLABS_API_KEY and ELEVENLABS_VOICE_ID in .env")
		return
	}
	model := s.cfg.ElevenLabsModelID
	if model == "" {
		model = "eleven_multilingual_v2"
	}
	ttsText := req.Text
	if modelSupportsAudioTags(model) {
		ttsText = voiceDeliveryTag + " " + req.Text
	}

	s.sweepVoicePreviews(time.Now())
	if err := os.MkdirAll(s.voicePreviewDir(), 0o755); err != nil {
		jsonError(w, 500, "cannot make the preview folder")
		return
	}

	mp3, err := generateTTS(s.cfg.ElevenLabsAPIKey, s.cfg.ElevenLabsVoiceID, model, ttsText, s.mediaDir)
	if err != nil {
		jsonError(w, 502, fmt.Sprintf("voice generation failed: %v", err))
		return
	}
	defer os.Remove(mp3)

	p, err := s.saveVoicePreview(r.Context(), req.JID, req.Text, mp3)
	if err != nil {
		jsonError(w, 500, err.Error())
		return
	}
	ogg, _ := s.voicePreviewPaths(p.ID)
	jsonOK(w, map[string]any{
		"id":         p.ID,
		"url":        "/api/v2/voice-preview/" + p.ID,
		"duration_s": p.Seconds,
		"heard":      heardText(ogg),
	})
}

// saveVoicePreview turns the TTS file into the preview .ogg and writes its
// sidecar. It does not call ElevenLabs, so tests can use it.
func (s *Server) saveVoicePreview(ctx context.Context, jid, text, src string) (voicePreview, error) {
	if err := os.MkdirAll(s.voicePreviewDir(), 0o755); err != nil {
		return voicePreview{}, err
	}
	id := newVoicePreviewID()
	ogg, side := s.voicePreviewPaths(id)
	pctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	secs, wave, err := processVoice(pctx, src, ogg)
	if err != nil {
		os.Remove(ogg)
		return voicePreview{}, fmt.Errorf("audio processing failed: %v", err)
	}
	sum, _, err := fileSHA256(ogg)
	if err != nil {
		os.Remove(ogg)
		return voicePreview{}, err
	}
	p := voicePreview{ID: id, JID: jid, Text: text, SHA256: sum, Seconds: secs, Waveform: wave,
		CreatedAt: time.Now().Unix()}
	b, _ := json.Marshal(p)
	if err := os.WriteFile(side, b, 0o644); err != nil {
		os.Remove(ogg)
		return voicePreview{}, err
	}
	return p, nil
}

// handleVoicePreviewFile serves (GET) or deletes (DELETE) one preview.
func (s *Server) handleVoicePreviewFile(w http.ResponseWriter, r *http.Request, id string) {
	p, err := s.loadVoicePreview(id)
	if err != nil {
		jsonError(w, 404, "not found")
		return
	}
	if !s.guardChatAccess(w, r, p.JID) {
		return
	}
	switch r.Method {
	case http.MethodGet:
		ogg, _ := s.voicePreviewPaths(id)
		w.Header().Set("Content-Type", "audio/ogg")
		w.Header().Set("Cache-Control", "no-store")
		http.ServeFile(w, r, ogg)
	case http.MethodDelete:
		s.deleteVoicePreview(id)
		jsonOK(w, map[string]any{"ok": true})
	default:
		methodNotAllowed(w)
	}
}

// handleVoicePreviewSend sends exactly the stored preview as a voice note.
//
// POST /api/v2/voice-preview/{id}/send {jid, quote_msg_id?} -> {success, message_id}
func (s *Server) handleVoicePreviewSend(w http.ResponseWriter, r *http.Request, id string) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w)
		return
	}
	var req struct {
		JID        string `json:"jid"`
		QuoteMsgID string `json:"quote_msg_id"`
	}
	if err := decodeJSON(r, &req); err != nil {
		jsonError(w, 400, "invalid JSON")
		return
	}
	p, err := s.loadVoicePreview(id)
	if err != nil {
		jsonError(w, 404, "preview not found (it may be older than 1 hour)")
		return
	}
	if req.JID == "" || req.JID != p.JID {
		jsonError(w, 400, "jid does not match this preview")
		return
	}
	if !s.guardChatAccess(w, r, req.JID) {
		return
	}
	if s.chatExcludedFromAI(req.JID) {
		jsonError(w, 403, "AI features are disabled for hidden and archived chats")
		return
	}
	// Claim the file first, so two clicks can never send it twice.
	claimed, release, err := s.claimVoicePreview(id)
	if err != nil {
		jsonError(w, 409, "this preview is already being sent, or it is gone")
		return
	}
	sent := false
	defer func() {
		if !sent {
			release()
		}
	}()
	sum, data, err := fileSHA256(claimed)
	if err != nil {
		jsonError(w, 404, "preview file is missing")
		return
	}
	if sum != p.SHA256 {
		jsonError(w, 409, "preview file changed since you listened; make a new preview")
		return
	}
	chatJID, err := parseJID(req.JID)
	if err != nil {
		jsonError(w, 400, fmt.Sprintf("invalid JID: %v", err))
		return
	}
	if s.client == nil {
		jsonError(w, 503, "WhatsApp is not connected")
		return
	}

	wa := s.client.GetWhatsmeowClient()
	msg, err := buildVoiceNoteMessage(r.Context(), wa, data, p.Seconds, p.Waveform)
	if err != nil {
		jsonError(w, 500, err.Error())
		return
	}
	if req.QuoteMsgID != "" {
		msg.AudioMessage.ContextInfo = s.quoteContext(req.JID, req.QuoteMsgID, nil)
	}
	resp, err := wa.SendMessage(r.Context(), chatJID, msg)
	if err != nil {
		jsonError(w, 500, fmt.Sprintf("send failed: %v", err))
		return
	}
	sent = true
	s.storeOutgoingMessage(resp.ID, chatJID.String(), "", "media")
	s.deleteVoicePreview(id)
	jsonOK(w, map[string]any{"success": true, "message_id": resp.ID})
}

// buildVoiceNoteMessage uploads an OGG/Opus file that is ready as it is (no
// new convert, so the bytes the user heard are the bytes that go out) and
// returns a voice note (PTT) message with its length and waveform.
func buildVoiceNoteMessage(ctx context.Context, wa *whatsmeow.Client, data []byte, seconds float64, waveform []byte) (*waE2E.Message, error) {
	resp, err := wa.Upload(ctx, data, whatsmeow.MediaAudio)
	if err != nil {
		return nil, fmt.Errorf("upload voice note: %w", err)
	}
	secs := uint32(math.Ceil(seconds))
	return &waE2E.Message{AudioMessage: &waE2E.AudioMessage{
		Mimetype:      proto.String("audio/ogg; codecs=opus"),
		URL:           &resp.URL,
		DirectPath:    &resp.DirectPath,
		MediaKey:      resp.MediaKey,
		FileEncSHA256: resp.FileEncSHA256,
		FileSHA256:    resp.FileSHA256,
		FileLength:    &resp.FileLength,
		Seconds:       &secs,
		PTT:           proto.Bool(true),
		Waveform:      waveform,
	}}, nil
}

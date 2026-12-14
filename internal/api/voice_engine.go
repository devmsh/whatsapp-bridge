package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
	"unicode"
)

// Which engine makes the voice notes, and with which voice.
//
// Two engines:
//   - "api": ELEVENLABS_API_KEY is set. We call the ElevenLabs REST API
//     directly (generateTTS). This is the old path.
//   - "connector": no API key. A Claude Agent SDK sidecar (agent/voice-tts.mjs)
//     uses the user's ElevenLabs MCP connector. It returns an https link to
//     the audio, and we download it.
//
// The voice id and the model come from Settings first (sync_state), then
// from .env.

// Keys in sync_state for the voice settings.
const (
	styleVoiceIDKey    = "style:voice_id"
	styleVoiceModelKey = "style:voice_model"
	// styleVoiceTagKey: how the voice should sound, e.g. "casual, low and
	// unhurried voice". Sent as [tag] before the text, only to models that
	// read tags (eleven_v3, eleven_v4). Other models would say it out loud.
	styleVoiceTagKey = "style:voice_tag"
	// styleVoiceFathaTaKey: "1" (default) or "0". See addFathaBeforeTaMarbuta.
	styleVoiceFathaTaKey = "style:voice_fatha_ta"
)

// defaultVoiceTag is the tag when none is saved.
const defaultVoiceTag = "casual, low and unhurried voice"

const (
	voiceEngineAPI       = "api"
	voiceEngineConnector = "connector"

	// Default models when nothing is set. The API path keeps its old default.
	defaultAPIVoiceModel       = "eleven_multilingual_v2"
	defaultConnectorVoiceModel = "eleven_v4"

	// voiceAgentTimeout: one take plus polling can take a few minutes.
	voiceAgentTimeout = 4 * time.Minute
	// voiceListTimeout: listing voices is quick, but the connector may need
	// time to connect.
	voiceListTimeout = 3 * time.Minute
	// voiceDownloadTimeout and voiceDownloadMax limit the audio download.
	voiceDownloadTimeout = 60 * time.Second
	voiceDownloadMax     = 20 << 20 // 20 MB
)

// voiceEngine says which engine makes voice notes now.
func (s *Server) voiceEngine() string {
	if s.cfg != nil && s.cfg.ElevenLabsAPIKey != "" {
		return voiceEngineAPI
	}
	return voiceEngineConnector
}

// voiceID is the voice picked in Settings, else ELEVENLABS_VOICE_ID.
func (s *Server) voiceID() string {
	if s.store != nil {
		if v, _, _ := s.store.GetSyncState(styleVoiceIDKey); strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	if s.cfg != nil {
		return s.cfg.ElevenLabsVoiceID
	}
	return ""
}

// voiceModel is the model saved in Settings, else ELEVENLABS_MODEL_ID, else
// the default of the engine.
func (s *Server) voiceModel() string {
	if s.store != nil {
		if v, _, _ := s.store.GetSyncState(styleVoiceModelKey); strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	if s.cfg != nil && s.cfg.ElevenLabsModelID != "" {
		return s.cfg.ElevenLabsModelID
	}
	if s.voiceEngine() == voiceEngineAPI {
		return defaultAPIVoiceModel
	}
	return defaultConnectorVoiceModel
}

// callVoiceAgent runs agent/voice-tts.mjs once and decodes its last line.
func (s *Server) callVoiceAgent(ctx context.Context, timeout time.Duration, input map[string]any, out any) error {
	in, _ := json.Marshal(input)
	var stdout string
	var err error
	if s.voiceAgent != nil {
		stdout, err = s.voiceAgent(ctx, string(in))
	} else {
		stdout, err = s.runAgentInput(timeout, string(in), "voice-tts.mjs")
	}
	line := lastJSONLine(stdout)
	if line == nil {
		if err != nil {
			return fmt.Errorf("voice sidecar: %v", err)
		}
		return errors.New("voice sidecar gave no answer")
	}
	if jerr := json.Unmarshal(line, out); jerr != nil {
		return fmt.Errorf("voice sidecar: bad answer: %v", jerr)
	}
	return nil
}

// connectorTTS makes one voice take through the ElevenLabs connector and
// downloads it to a temp file in dir. The caller removes the file.
func (s *Server) connectorTTS(ctx context.Context, voiceID, model, text, dir string) (string, error) {
	var res struct {
		OK    bool   `json:"ok"`
		URL   string `json:"url"`
		Error string `json:"error"`
	}
	err := s.callVoiceAgent(ctx, voiceAgentTimeout, map[string]any{
		"mode": "speak", "text": text, "voice_id": voiceID, "model_id": model,
	}, &res)
	if err != nil {
		return "", err
	}
	if !res.OK || res.URL == "" {
		msg := res.Error
		if msg == "" {
			msg = "no audio came back"
		}
		return "", fmt.Errorf("ElevenLabs connector: %s", msg)
	}
	return s.downloadVoiceAudio(ctx, res.URL, dir)
}

// errVoiceDownloadAuth: the audio link needs a login we do not have.
var errVoiceDownloadAuth = errors.New("the audio link needs a login, so the bridge cannot download it")

// voiceHostOK says if an audio link may be downloaded. Only ElevenLabs
// hosts (and the Google storage it uses for previews). Tests replace it.
var voiceHostOK = func(host string) bool {
	h := strings.ToLower(strings.TrimSuffix(host, "."))
	for _, d := range []string{"elevenlabs.io", "elevenlabsusercontent.com"} {
		if h == d || strings.HasSuffix(h, "."+d) {
			return true
		}
	}
	return h == "storage.googleapis.com"
}

// downloadVoiceAudio downloads the audio at rawURL to a temp .mp3 in dir.
// Only https links. At most voiceDownloadMax bytes, at most
// voiceDownloadTimeout.
func (s *Server) downloadVoiceAudio(ctx context.Context, rawURL, dir string) (string, error) {
	u, err := url.Parse(rawURL)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return "", errors.New("audio link is not an https link")
	}
	if !voiceHostOK(u.Hostname()) {
		return "", errors.New("audio link is not on an ElevenLabs host")
	}
	ctx, cancel := context.WithTimeout(ctx, voiceDownloadTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return "", err
	}
	base := s.voiceHTTP
	if base == nil {
		base = http.DefaultClient
	}
	// Copy the client so we can check every redirect: each hop must stay
	// https and on an ElevenLabs host. This blocks a redirect to http or to
	// a local server.
	client := *base
	client.CheckRedirect = func(r *http.Request, via []*http.Request) error {
		if len(via) >= 5 {
			return errors.New("too many redirects")
		}
		if r.URL.Scheme != "https" || !voiceHostOK(r.URL.Hostname()) {
			return errors.New("audio link redirects away from ElevenLabs")
		}
		return nil
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("download audio: %v", err)
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return "", errVoiceDownloadAuth
	case resp.StatusCode != http.StatusOK:
		return "", fmt.Errorf("download audio: status %d", resp.StatusCode)
	}
	if resp.ContentLength > voiceDownloadMax {
		return "", errors.New("audio file is too big")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	f, err := os.CreateTemp(dir, "tts-connector-*.mp3")
	if err != nil {
		return "", err
	}
	path := f.Name()
	n, err := io.Copy(f, io.LimitReader(resp.Body, voiceDownloadMax+1))
	f.Close()
	if err != nil {
		os.Remove(path)
		return "", fmt.Errorf("download audio: %v", err)
	}
	if n > voiceDownloadMax {
		os.Remove(path)
		return "", errors.New("audio file is too big")
	}
	if n == 0 {
		os.Remove(path)
		return "", errors.New("audio file is empty")
	}
	return path, nil
}

// voiceOption is one voice in the Settings picker.
type voiceOption struct {
	VoiceID  string `json:"voice_id"`
	Name     string `json:"name"`
	Category string `json:"category"`
}

// listVoices lists the voices the user can pick, with the engine in use.
func (s *Server) listVoices(ctx context.Context) ([]voiceOption, error) {
	if s.voiceEngine() == voiceEngineAPI {
		return s.listVoicesAPI(ctx)
	}
	var res struct {
		OK     bool          `json:"ok"`
		Voices []voiceOption `json:"voices"`
		Error  string        `json:"error"`
	}
	if err := s.callVoiceAgent(ctx, voiceListTimeout, map[string]any{"mode": "voices"}, &res); err != nil {
		return []voiceOption{}, err
	}
	if !res.OK {
		msg := res.Error
		if msg == "" {
			msg = "could not list voices"
		}
		return []voiceOption{}, fmt.Errorf("ElevenLabs connector: %s", msg)
	}
	return cleanVoices(res.Voices), nil
}

// elevenLabsAPIBase is the REST API root. Tests change it.
var elevenLabsAPIBase = "https://api.elevenlabs.io"

// listVoicesAPI lists voices with the REST API and the key.
func (s *Server) listVoicesAPI(ctx context.Context) ([]voiceOption, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, elevenLabsAPIBase+"/v1/voices", nil)
	if err != nil {
		return []voiceOption{}, err
	}
	req.Header.Set("xi-api-key", s.cfg.ElevenLabsAPIKey)
	client := s.voiceHTTP
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return []voiceOption{}, fmt.Errorf("ElevenLabs API: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 300))
		return []voiceOption{}, fmt.Errorf("ElevenLabs API returned %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
	}
	var body struct {
		Voices []voiceOption `json:"voices"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 10<<20)).Decode(&body); err != nil {
		return []voiceOption{}, fmt.Errorf("ElevenLabs API: bad answer: %v", err)
	}
	// The user's own voices first, like the connector list.
	own, rest := []voiceOption{}, []voiceOption{}
	for _, v := range cleanVoices(body.Voices) {
		if v.Category == "premade" {
			rest = append(rest, v)
		} else {
			own = append(own, v)
		}
	}
	return append(own, rest...), nil
}

// cleanVoices drops empty ids and repeats. Never returns nil.
func cleanVoices(in []voiceOption) []voiceOption {
	out := []voiceOption{}
	seen := map[string]bool{}
	for _, v := range in {
		v.VoiceID = strings.TrimSpace(v.VoiceID)
		if v.VoiceID == "" || seen[v.VoiceID] {
			continue
		}
		seen[v.VoiceID] = true
		if v.Name == "" {
			v.Name = v.VoiceID
		}
		out = append(out, v)
	}
	return out
}

// voiceTag is the saved voice tag, else the default. A blank value means
// the default.
func (s *Server) voiceTag() string {
	if s.store != nil {
		if v, _, _ := s.store.GetSyncState(styleVoiceTagKey); strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return defaultVoiceTag
}

// voiceFathaTa: add a fatha before a final ta marbuta? On unless saved "0".
func (s *Server) voiceFathaTa() bool {
	if s.store != nil {
		if v, _, _ := s.store.GetSyncState(styleVoiceFathaTaKey); v == "0" {
			return false
		}
	}
	return true
}

// voiceTTSText is the text we send to ElevenLabs (both engines): the fatha
// fix when it is on, then [tag] in front for models that read tags.
func (s *Server) voiceTTSText(text, model string) string {
	if s.voiceFathaTa() {
		text = addFathaBeforeTaMarbuta(text)
	}
	if modelSupportsAudioTags(model) {
		text = "[" + s.voiceTag() + "] " + text
	}
	return text
}

const (
	taMarbuta = '\u0629' // ة
	fatha     = '\u064E'
)

// isHarakah: an Arabic short vowel or other mark (tanween, shadda, sukun,
// dagger alef).
func isHarakah(r rune) bool {
	return (r >= '\u064B' && r <= '\u065F') || r == '\u0670'
}

// addFathaBeforeTaMarbuta puts a fatha before every ة that ends a word,
// when there is no harakah before it yet. "تجربة صغيرة" -> "تجربَة صغيرَة".
// The voice then says "-a" (Gaza accent), not "-e" (Lebanese).
func addFathaBeforeTaMarbuta(text string) string {
	rs := []rune(text)
	out := make([]rune, 0, len(rs)+8)
	for i, r := range rs {
		if r == taMarbuta && len(out) > 0 && !isHarakah(out[len(out)-1]) && wordEndsAfter(rs, i) {
			prev := out[len(out)-1]
			if unicode.IsLetter(prev) {
				out = append(out, fatha)
			}
		}
		out = append(out, r)
	}
	return string(out)
}

// wordEndsAfter: the rune at i is the last letter of its word. Marks after
// it (like tanween on the ة) do not count as more letters.
func wordEndsAfter(rs []rune, i int) bool {
	for j := i + 1; j < len(rs); j++ {
		if isHarakah(rs[j]) || unicode.Is(unicode.Mn, rs[j]) {
			continue
		}
		return !unicode.IsLetter(rs[j])
	}
	return true
}

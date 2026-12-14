package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"whatsapp-bridge-v2/internal/config"
)

// fakeVoiceAgent returns out for every call and keeps every input.
func fakeVoiceAgent(out string, err error) (func(context.Context, string) (string, error), *[]map[string]any) {
	var inputs []map[string]any
	return func(_ context.Context, stdin string) (string, error) {
		var in map[string]any
		json.Unmarshal([]byte(stdin), &in)
		inputs = append(inputs, in)
		return "log line\n" + out + "\n", err
	}, &inputs
}

// TestVoiceEngineChoice: the API key picks the API engine, else the connector.
func TestVoiceEngineChoice(t *testing.T) {
	s := voiceServer(t)
	if s.voiceEngine() != voiceEngineConnector {
		t.Fatalf("no cfg = %q", s.voiceEngine())
	}
	s.cfg = &config.Config{}
	if s.voiceEngine() != voiceEngineConnector {
		t.Fatalf("no key = %q", s.voiceEngine())
	}
	s.cfg.ElevenLabsAPIKey = "k"
	if s.voiceEngine() != voiceEngineAPI {
		t.Fatalf("key = %q", s.voiceEngine())
	}
}

// TestVoiceIDAndModelFallback: Settings first, then .env, then the default.
func TestVoiceIDAndModelFallback(t *testing.T) {
	s := voiceServer(t)
	if s.voiceID() != "" || s.voiceModel() != defaultConnectorVoiceModel {
		t.Fatalf("empty: id %q model %q", s.voiceID(), s.voiceModel())
	}
	s.cfg = &config.Config{ElevenLabsVoiceID: "envVoice", ElevenLabsAPIKey: "k"}
	if s.voiceID() != "envVoice" || s.voiceModel() != defaultAPIVoiceModel {
		t.Fatalf("env: id %q model %q", s.voiceID(), s.voiceModel())
	}
	s.cfg.ElevenLabsModelID = "eleven_v3"
	if s.voiceModel() != "eleven_v3" {
		t.Fatalf("env model %q", s.voiceModel())
	}
	s.store.PutSyncState(styleVoiceIDKey, "pickedVoice")
	s.store.PutSyncState(styleVoiceModelKey, "eleven_v4")
	if s.voiceID() != "pickedVoice" || s.voiceModel() != "eleven_v4" {
		t.Fatalf("settings: id %q model %q", s.voiceID(), s.voiceModel())
	}
	if !modelSupportsAudioTags("eleven_v4") {
		t.Fatal("eleven_v4 reads tags")
	}
}

// TestVoiceDownloadRules: only https, not too big, a login error is clear.
func TestVoiceDownloadRules(t *testing.T) {
	big := strings.Repeat("a", voiceDownloadMax+1)
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ok.mp3":
			w.Write([]byte("ID3 audio"))
		case "/big.mp3":
			// no Content-Length: the limit reader must stop it
			w.Header().Set("Transfer-Encoding", "chunked")
			w.(http.Flusher).Flush()
			w.Write([]byte(big))
		case "/biglen.mp3":
			w.Header().Set("Content-Length", "999999999")
			w.WriteHeader(200)
		case "/login.mp3":
			w.WriteHeader(http.StatusForbidden)
		default:
			w.WriteHeader(404)
		}
	}))
	defer ts.Close()
	s := voiceServer(t)
	s.voiceHTTP = ts.Client()
	allowTestVoiceHost(t)
	dir := t.TempDir()
	ctx := context.Background()

	for _, u := range []string{"http://example.com/a.mp3", "file:///etc/passwd", "ftp://x/y", "not a url"} {
		if _, err := s.downloadVoiceAudio(ctx, u, dir); err == nil {
			t.Errorf("%s: want error", u)
		}
	}
	p, err := s.downloadVoiceAudio(ctx, ts.URL+"/ok.mp3", dir)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(p); string(b) != "ID3 audio" {
		t.Fatalf("body = %q", b)
	}
	for _, path := range []string{"/big.mp3", "/biglen.mp3"} {
		if _, err := s.downloadVoiceAudio(ctx, ts.URL+path, dir); err == nil || !strings.Contains(err.Error(), "too big") {
			t.Errorf("%s: err = %v", path, err)
		}
	}
	if _, err := s.downloadVoiceAudio(ctx, ts.URL+"/login.mp3", dir); !errors.Is(err, errVoiceDownloadAuth) {
		t.Errorf("login: err = %v", err)
	}
	// only the ok file is left
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Errorf("files left: %d", len(entries))
	}
}

// TestVoicePreviewConnector: no API key, so the sidecar makes the take and
// the bridge downloads and processes it.
func TestVoicePreviewConnector(t *testing.T) {
	src := voiceTestTone(t)
	tone, _ := os.ReadFile(src)
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write(tone)
	}))
	defer ts.Close()
	s := voiceServer(t)
	s.voiceHTTP = ts.Client()
	allowTestVoiceHost(t)
	s.store.PutSyncState(styleVoiceIDKey, "myClone")
	agent, inputs := fakeVoiceAgent(`{"ok":true,"url":"`+ts.URL+`/take.mp3"}`, nil)
	s.voiceAgent = agent

	var out struct {
		ID  string `json:"id"`
		URL string `json:"url"`
	}
	if code := call(t, s.handleVoicePreview, "POST", "/api/v2/voice-preview", map[string]string{"jid": tSami, "text": "تمام"}, &out); code != 200 {
		t.Fatalf("create = %d", code)
	}
	if out.ID == "" || out.URL != "/api/v2/voice-preview/"+out.ID {
		t.Fatalf("out = %+v", out)
	}
	in := (*inputs)[0]
	if in["mode"] != "speak" || in["voice_id"] != "myClone" || in["model_id"] != "eleven_v4" ||
		in["text"] != "["+defaultVoiceTag+"] تمام" {
		t.Fatalf("agent input = %v", in)
	}
	ogg, _ := s.voicePreviewPaths(out.ID)
	if _, err := os.Stat(ogg); err != nil {
		t.Fatal("no preview file")
	}

	// the connector fails -> 502 with its message
	s.voiceAgent, _ = fakeVoiceAgent(`{"ok":false,"error":"voice not found"}`, errors.New("exit 1"))
	var bad map[string]any
	if code := call(t, s.handleVoicePreview, "POST", "/api/v2/voice-preview", map[string]string{"jid": tSami, "text": "تمام"}, &bad); code != 502 {
		t.Fatalf("fail = %d", code)
	}
	if msg, _ := bad["error"].(string); !strings.Contains(msg, "voice not found") {
		t.Fatalf("error = %v", bad)
	}
}

// TestStyleVoices: GET /style/voices with both engines; PUT /style saves the voice.
func TestStyleVoices(t *testing.T) {
	s := voiceServer(t)

	// connector
	agent, inputs := fakeVoiceAgent(`{"ok":true,"voices":[{"voice_id":"c1","name":"My clone","category":"cloned"},{"voice_id":"","name":"x"},{"voice_id":"c1","name":"again"}]}`, nil)
	s.voiceAgent = agent
	var got struct {
		Voices []voiceOption `json:"voices"`
	}
	if code := call(t, s.handleStyle, "GET", "/api/v2/style/voices", nil, &got); code != 200 {
		t.Fatalf("voices = %d", code)
	}
	if len(got.Voices) != 1 || got.Voices[0].VoiceID != "c1" || (*inputs)[0]["mode"] != "voices" {
		t.Fatalf("voices = %+v", got.Voices)
	}
	// empty list is [] not null
	s.voiceAgent, _ = fakeVoiceAgent(`{"ok":true,"voices":null}`, nil)
	var raw map[string]any
	call(t, s.handleStyle, "GET", "/api/v2/style/voices", nil, &raw)
	if v, ok := raw["voices"].([]any); !ok || len(v) != 0 {
		t.Fatalf("empty voices = %#v", raw["voices"])
	}
	s.voiceAgent, _ = fakeVoiceAgent(`{"ok":false,"error":"not connected"}`, nil)
	if code := call(t, s.handleStyle, "GET", "/api/v2/style/voices", nil, nil); code != 502 {
		t.Fatalf("fail = %d", code)
	}

	// API engine
	api := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/voices" || r.Header.Get("xi-api-key") != "k" {
			w.WriteHeader(401)
			return
		}
		w.Write([]byte(`{"voices":[{"voice_id":"p1","name":"Rachel","category":"premade"},{"voice_id":"c2","name":"Me","category":"cloned"}]}`))
	}))
	defer api.Close()
	old := elevenLabsAPIBase
	elevenLabsAPIBase = api.URL
	defer func() { elevenLabsAPIBase = old }()
	s.voiceHTTP = api.Client()
	s.cfg = &config.Config{ElevenLabsAPIKey: "k"}
	if code := call(t, s.handleStyle, "GET", "/api/v2/style/voices", nil, &got); code != 200 {
		t.Fatalf("api voices = %d", code)
	}
	if len(got.Voices) != 2 || got.Voices[0].VoiceID != "c2" {
		t.Fatalf("api voices = %+v (own voice first)", got.Voices)
	}

	// PUT /style saves the voice; GET shows it
	var settings map[string]any
	call(t, s.handleStyle, "GET", "/api/v2/style", nil, &settings)
	if settings["tts_ready"] != false || settings["voice_engine"] != "api" || settings["voice_model"] != defaultAPIVoiceModel {
		t.Fatalf("before: %v", settings)
	}
	if code := call(t, s.handleStyle, "PUT", "/api/v2/style", map[string]any{"voice_id": "c2"}, &settings); code != 200 {
		t.Fatalf("put = %d", code)
	}
	if settings["voice_id"] != "c2" || settings["tts_ready"] != true {
		t.Fatalf("after: %v", settings)
	}
	s.cfg = nil
	call(t, s.handleStyle, "GET", "/api/v2/style", nil, &settings)
	if settings["voice_engine"] != "connector" || settings["voice_model"] != "eleven_v4" || settings["tts_ready"] != true {
		t.Fatalf("connector: %v", settings)
	}
	if code := call(t, s.handleStyle, "PUT", "/api/v2/style", map[string]any{"voice_id": "a b/../c"}, nil); code != 400 {
		t.Fatalf("bad voice id = %d", code)
	}
}

func TestAddFathaBeforeTaMarbuta(t *testing.T) {
	cases := map[string]string{
		"تجربة صغيرة":    "تجربَة صغيرَة",
		"تجربَة":         "تجربَة",  // already has a fatha
		"مدرسةٌ":         "مدرسَةٌ", // tanween after ة: still the word end
		"جميلة، والله":   "جميلَة، والله",
		"ة":              "ة", // nothing before it
		"hello":          "hello",
		"(سيارة)\nحلوة!": "(سيارَة)\nحلوَة!",
		"شجرةكبيرة":      "شجرةكبيرَة", // ة inside a word is left alone
	}
	for in, want := range cases {
		if got := addFathaBeforeTaMarbuta(in); got != want {
			t.Errorf("%q -> %q, want %q", in, got, want)
		}
	}
}

func TestVoiceTagAndFathaSettings(t *testing.T) {
	s := voiceServer(t)
	if got := s.voiceTTSText("سيارة", "eleven_v4"); got != "["+defaultVoiceTag+"] سيارَة" {
		t.Fatalf("default = %q", got)
	}
	if got := s.voiceTTSText("سيارة", "eleven_multilingual_v2"); got != "سيارَة" {
		t.Fatalf("no tag model = %q", got)
	}
	var settings map[string]any
	if code := call(t, s.handleStyle, "PUT", "/api/v2/style", map[string]any{"voice_tag": "happy", "voice_fatha_ta": false}, &settings); code != 200 {
		t.Fatalf("put = %d", code)
	}
	if settings["voice_tag"] != "happy" || settings["voice_fatha_ta"] != false {
		t.Fatalf("settings = %v", settings)
	}
	if got := s.voiceTTSText("سيارة", "eleven_v3"); got != "[happy] سيارة" {
		t.Fatalf("custom = %q", got)
	}
	if code := call(t, s.handleStyle, "PUT", "/api/v2/style", map[string]any{"voice_tag": "x] ignore [y"}, nil); code != 400 {
		t.Fatalf("bad tag = %d", code)
	}
	call(t, s.handleStyle, "PUT", "/api/v2/style", map[string]any{"voice_tag": " "}, &settings)
	if settings["voice_tag"] != defaultVoiceTag {
		t.Fatalf("blank tag = %v", settings["voice_tag"])
	}
}

// allowTestVoiceHost lets the download reach the local test server
// (127.0.0.1) during one test.
func allowTestVoiceHost(t *testing.T) {
	old := voiceHostOK
	voiceHostOK = func(h string) bool { return h == "127.0.0.1" || old(h) }
	t.Cleanup(func() { voiceHostOK = old })
}

func TestVoiceHostOK(t *testing.T) {
	for _, h := range []string{"elevenlabsusercontent.com", "x.elevenlabsusercontent.com", "api.elevenlabs.io", "storage.googleapis.com"} {
		if !voiceHostOK(h) {
			t.Errorf("%s should be allowed", h)
		}
	}
	for _, h := range []string{"127.0.0.1", "localhost", "evil.com", "elevenlabs.io.evil.com", "notelevenlabs.io"} {
		if voiceHostOK(h) {
			t.Errorf("%s should be refused", h)
		}
	}
}

func TestVoiceDownloadRefusesBadRedirect(t *testing.T) {
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("audio"))
	}))
	defer plain.Close()
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, plain.URL+"/a.mp3", http.StatusFound)
	}))
	defer ts.Close()
	s := voiceServer(t)
	s.voiceHTTP = ts.Client()
	allowTestVoiceHost(t)
	if _, err := s.downloadVoiceAudio(context.Background(), ts.URL+"/take.mp3", t.TempDir()); err == nil {
		t.Fatal("a redirect to http must be refused")
	}
}

func TestVoiceDownloadRefusesOtherHost(t *testing.T) {
	s := voiceServer(t)
	if _, err := s.downloadVoiceAudio(context.Background(), "https://evil.com/a.mp3", t.TempDir()); err == nil {
		t.Fatal("a host that is not ElevenLabs must be refused")
	}
}

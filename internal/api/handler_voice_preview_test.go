package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"whatsapp-bridge-v2/internal/config"
)

// voiceTestTone makes a 5 s test file: 1 s tone, 1 s silence, 1 s tone,
// 1 s silence, 1 s tone. Skips the test when ffmpeg is missing.
func voiceTestTone(t *testing.T) string {
	t.Helper()
	ff := ffmpegPath()
	if ff == "" {
		t.Skip("ffmpeg not found")
	}
	src := filepath.Join(t.TempDir(), "tone.mp3")
	expr := "aevalsrc='if(lt(mod(t\\,2)\\,1)\\,0.5*sin(2*PI*440*t)\\,0)':s=44100:d=5"
	if out, err := exec.Command(ff, "-hide_banner", "-loglevel", "error", "-y", "-f", "lavfi", "-i", expr, src).CombinedOutput(); err != nil {
		t.Skipf("ffmpeg cannot make a test tone: %v %s", err, out)
	}
	return src
}

func voiceServer(t *testing.T) *Server {
	s, _ := tasksServer(t)
	s.mediaDir = t.TempDir()
	return s
}

func TestVoiceProcessTightens(t *testing.T) {
	src := voiceTestTone(t)
	dst := filepath.Join(t.TempDir(), "out.ogg")
	secs, wave, err := processVoice(context.Background(), src, dst)
	if err != nil {
		t.Fatal(err)
	}
	// 3 s of tone + two short pauses: well under the 5 s we started with.
	if secs < 2.9 || secs > 3.8 {
		t.Fatalf("seconds = %.2f, want about 3.3", secs)
	}
	if len(wave) != 64 {
		t.Fatalf("waveform has %d values", len(wave))
	}
	max := byte(0)
	for _, v := range wave {
		if v > 100 {
			t.Fatalf("waveform value %d > 100", v)
		}
		if v > max {
			max = v
		}
	}
	if max != 100 {
		t.Fatalf("loudest waveform value = %d, want 100", max)
	}
	b, _ := os.ReadFile(dst)
	if len(b) < 4 || string(b[:4]) != "OggS" {
		t.Fatal("output is not an OGG file")
	}
}

func TestVoicePreviewFileSendRules(t *testing.T) {
	src := voiceTestTone(t)
	s := voiceServer(t)
	p, err := s.saveVoicePreview(context.Background(), tSami, "تمام", src)
	if err != nil {
		t.Fatal(err)
	}
	base := "/api/v2/voice-preview/" + p.ID

	// GET serves the ogg
	rec := httptest.NewRecorder()
	s.handleVoicePreview(rec, httptest.NewRequest("GET", base, nil))
	if rec.Code != 200 || rec.Header().Get("Content-Type") != "audio/ogg" || !strings.HasPrefix(rec.Body.String(), "OggS") {
		t.Fatalf("GET = %d %q", rec.Code, rec.Header().Get("Content-Type"))
	}

	// send to another chat -> 400
	if code := call(t, s.handleVoicePreview, "POST", base+"/send", map[string]string{"jid": tMe}, nil); code != 400 {
		t.Fatalf("wrong jid = %d", code)
	}

	// file changed after listening -> 409, nothing is sent
	ogg, _ := s.voicePreviewPaths(p.ID)
	f, _ := os.OpenFile(ogg, os.O_APPEND|os.O_WRONLY, 0o644)
	f.Write([]byte("x"))
	f.Close()
	if code := call(t, s.handleVoicePreview, "POST", base+"/send", map[string]string{"jid": tSami}, nil); code != http.StatusConflict {
		t.Fatalf("changed file = %d", code)
	}

	// DELETE removes both files
	if code := call(t, s.handleVoicePreview, "DELETE", base, nil, nil); code != 200 {
		t.Fatalf("DELETE = %d", code)
	}
	if _, err := os.Stat(ogg); !os.IsNotExist(err) {
		t.Fatal("ogg still there after DELETE")
	}
	if code := call(t, s.handleVoicePreview, "GET", base, nil, nil); code != 404 {
		t.Fatalf("GET after delete = %d", code)
	}
}

func TestVoicePreviewBadIDAndSetup(t *testing.T) {
	s := voiceServer(t)
	for _, u := range []string{"/api/v2/voice-preview/../../etc", "/api/v2/voice-preview/ABC", "/api/v2/voice-preview/0123456789abcdef0123456789abcdef/x"} {
		if code := call(t, s.handleVoicePreview, "GET", u, nil, nil); code != 404 {
			t.Errorf("%s = %d, want 404", u, code)
		}
	}
	// no ElevenLabs key -> 400 with a clear message
	var out map[string]any
	if code := call(t, s.handleVoicePreview, "POST", "/api/v2/voice-preview", map[string]string{"jid": tSami, "text": "hi"}, &out); code != 400 {
		t.Fatalf("no cfg = %d", code)
	}
	s.cfg = &config.Config{ElevenLabsAPIKey: "k"}
	call(t, s.handleVoicePreview, "POST", "/api/v2/voice-preview", map[string]string{"jid": tSami, "text": "hi"}, &out)
	if msg, _ := out["error"].(string); !strings.Contains(msg, "ELEVENLABS_VOICE_ID") {
		t.Fatalf("error = %#v", out)
	}
	if code := call(t, s.handleVoicePreview, "POST", "/api/v2/voice-preview", map[string]string{"jid": tSami}, nil); code != 400 {
		t.Fatalf("no text = %d", code)
	}
}

func TestVoicePreviewSweep(t *testing.T) {
	s := voiceServer(t)
	os.MkdirAll(s.voicePreviewDir(), 0o755)
	oldOgg, oldSide := s.voicePreviewPaths("0123456789abcdef0123456789abcdef")
	newOgg, _ := s.voicePreviewPaths("fedcba9876543210fedcba9876543210")
	for _, p := range []string{oldOgg, oldSide, newOgg} {
		os.WriteFile(p, []byte("x"), 0o644)
	}
	past := time.Now().Add(-2 * time.Hour)
	os.Chtimes(oldOgg, past, past)
	os.Chtimes(oldSide, past, past)
	s.sweepVoicePreviews(time.Now())
	if _, err := os.Stat(oldOgg); !os.IsNotExist(err) {
		t.Fatal("old preview not deleted")
	}
	if _, err := os.Stat(newOgg); err != nil {
		t.Fatal("new preview deleted")
	}
}

func TestVoiceAudioTags(t *testing.T) {
	if !modelSupportsAudioTags("eleven_v3") || modelSupportsAudioTags("eleven_multilingual_v2") {
		t.Fatal("audio tags rule is wrong")
	}
}

// TestVoicePreviewClaim: only one send can claim a preview; a failed send
// gives it back. A chat that is now excluded from AI is refused.
func TestVoicePreviewClaim(t *testing.T) {
	src := voiceTestTone(t)
	s := voiceServer(t)
	p, err := s.saveVoicePreview(context.Background(), tSami, "تمام", src)
	if err != nil {
		t.Fatal(err)
	}
	_, release, err := s.claimVoicePreview(p.ID)
	if err != nil {
		t.Fatalf("first claim: %v", err)
	}
	if _, _, err := s.claimVoicePreview(p.ID); err == nil {
		t.Fatal("second claim at the same time must fail")
	}
	// while claimed, a send request gets 409
	base := "/api/v2/voice-preview/" + p.ID
	if code := call(t, s.handleVoicePreview, "POST", base+"/send", map[string]string{"jid": tSami}, nil); code != http.StatusConflict {
		t.Fatalf("send while claimed = %d", code)
	}
	release()
	if _, rel2, err := s.claimVoicePreview(p.ID); err != nil {
		t.Fatalf("claim after release: %v", err)
	} else {
		rel2()
	}

	// chat archived after the preview -> 403
	s.store.DB.Exec(`INSERT OR REPLACE INTO chats (jid, name, is_archived) VALUES (?, 'Sami', 1)`, tSami)
	if code := call(t, s.handleVoicePreview, "POST", base+"/send", map[string]string{"jid": tSami}, nil); code != http.StatusForbidden {
		t.Fatalf("send to archived chat = %d", code)
	}
}

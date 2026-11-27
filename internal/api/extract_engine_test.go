package api

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"whatsapp-bridge-v2/internal/db"
)

// TestEngineKeepsItsOwnModel checks that switching the engine never hands one
// engine's model name to the other one.
func TestEngineKeepsItsOwnModel(t *testing.T) {
	st, err := db.NewStore(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	s := &Server{store: st}

	if e, m := s.currentEngine(); e != engineOllama || m != defaultModel {
		t.Fatalf("default = %s/%s, want %s/%s", e, m, engineOllama, defaultModel)
	}

	put := func(body string) int {
		req := httptest.NewRequest(http.MethodPut, "/api/v2/extractions/engine", strings.NewReader(body))
		rec := httptest.NewRecorder()
		s.handleExtractionEngine(rec, req)
		return rec.Code
	}
	if code := put(`{"engine":"claude","model":"haiku"}`); code != 200 {
		t.Fatalf("PUT claude = %d", code)
	}
	if e, m := s.currentEngine(); e != engineClaude || m != "haiku" {
		t.Fatalf("after switch = %s/%s, want claude/haiku", e, m)
	}
	if m := s.modelFor(engineOllama); m != defaultModel {
		t.Fatalf("ollama model changed to %s", m)
	}
	if code := put(`{"engine":"ollama"}`); code != 200 {
		t.Fatalf("PUT ollama = %d", code)
	}
	if e, m := s.currentEngine(); e != engineOllama || m != defaultModel {
		t.Fatalf("back to ollama = %s/%s", e, m)
	}
	if code := put(`{"engine":"gpt"}`); code != 400 {
		t.Fatalf("unknown engine = %d, want 400", code)
	}
}

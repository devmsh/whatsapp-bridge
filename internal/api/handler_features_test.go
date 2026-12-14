package api

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"whatsapp-bridge-v2/internal/db"
)

// TestMeetingsFlag: meetings are off by default, the meeting routes answer
// 404 while off, and the flag can be turned on again.
func TestMeetingsFlag(t *testing.T) {
	s, st := tasksServer(t)
	if st.FeatureOn(db.FeatureMeetings) {
		t.Fatal("meetings must be off by default")
	}
	ran := false
	h := s.requireFeature(db.FeatureMeetings, func(w http.ResponseWriter, r *http.Request) { ran = true })
	rec := httptest.NewRecorder()
	h(rec, httptest.NewRequest("GET", "/api/v2/meetings", nil))
	if rec.Code != 404 || ran {
		t.Fatalf("off: want 404 and no run, got %d ran=%v", rec.Code, ran)
	}
	var out map[string]bool
	if code := call(t, s.handleFeatures, "POST", "/api/v2/features", map[string]any{"name": "meetings", "on": true}, &out); code != 200 || !out["meetings"] {
		t.Fatalf("turn on: %d %v", code, out)
	}
	rec = httptest.NewRecorder()
	h(rec, httptest.NewRequest("GET", "/api/v2/meetings", nil))
	if !ran {
		t.Fatal("on: the handler must run")
	}
	if code := call(t, s.handleFeatures, "POST", "/api/v2/features", map[string]any{"name": "nope", "on": true}, nil); code != 400 {
		t.Fatalf("unknown flag: want 400, got %d", code)
	}
}

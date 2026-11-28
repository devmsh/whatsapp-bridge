package api

import (
	"reflect"
	"testing"
)

// TestCircleRecent — a POST puts the circle first, keeps at most 5, and a
// GET leaves out circles that were deleted.
func TestCircleRecent(t *testing.T) {
	s, st := tasksServer(t)
	type out struct {
		IDs []int64 `json:"ids"`
	}
	var got out
	if code := call(t, s.handleCircleRecent, "GET", "/api/v2/circles/recent", nil, &got); code != 200 || got.IDs == nil || len(got.IDs) != 0 {
		t.Fatalf("empty get: %d %+v", code, got)
	}

	var ids []int64
	for _, n := range []string{"A", "B", "C", "D", "E", "F"} {
		c, _ := st.CreateCircle(n, "#fff", "")
		ids = append(ids, c.ID)
		call(t, s.handleCircleRecent, "POST", "/api/v2/circles/recent", map[string]int64{"id": c.ID}, nil)
	}
	// Open B again: it moves to the front, no copy.
	call(t, s.handleCircleRecent, "POST", "/api/v2/circles/recent", map[string]int64{"id": ids[1]}, &got)
	want := []int64{ids[1], ids[5], ids[4], ids[3], ids[2]}
	if !reflect.DeepEqual(got.IDs, want) {
		t.Fatalf("after push: %v, want %v", got.IDs, want)
	}

	// A deleted circle is left out of the GET.
	st.DeleteCircle(ids[5])
	call(t, s.handleCircleRecent, "GET", "/api/v2/circles/recent", nil, &got)
	want = []int64{ids[1], ids[4], ids[3], ids[2]}
	if !reflect.DeepEqual(got.IDs, want) {
		t.Fatalf("after delete: %v, want %v", got.IDs, want)
	}

	// Bad input.
	if code := call(t, s.handleCircleRecent, "POST", "/api/v2/circles/recent", map[string]int64{"id": 0}, nil); code != 400 {
		t.Fatalf("id 0: %d", code)
	}
	if code := call(t, s.handleCircleRecent, "POST", "/api/v2/circles/recent", map[string]int64{"id": 9999}, nil); code != 404 {
		t.Fatalf("missing circle: %d", code)
	}
}

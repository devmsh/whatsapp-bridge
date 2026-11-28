package api

import (
	"fmt"
	"testing"

	"whatsapp-bridge-v2/internal/db"
)

// TestCircleArchiveAPI: archive moves the sub-circle up, the list still has
// the circle (with archived_at, for the "Archived" fold), the home still
// opens by id, and unarchive restores it.
func TestCircleArchiveAPI(t *testing.T) {
	s, st := tasksServer(t)
	top, _ := st.CreateCircle("Top", "", "")
	mid, _ := st.CreateCircle("Mid", "", "")
	leaf, _ := st.CreateCircle("Leaf", "", "")
	st.AddCircleMember(top.ID, db.MemberCircle, fmt.Sprint(mid.ID))
	st.AddCircleMember(mid.ID, db.MemberCircle, fmt.Sprint(leaf.ID))

	if code := call(t, s.handleCircleByID, "GET", fmt.Sprintf("/api/v2/circles/%d/archive", mid.ID), nil, nil); code != 405 {
		t.Fatalf("GET archive: %d", code)
	}
	var res db.ArchiveResult
	if code := call(t, s.handleCircleByID, "POST", fmt.Sprintf("/api/v2/circles/%d/archive", mid.ID), map[string]any{}, &res); code != 200 {
		t.Fatalf("archive: %d", code)
	}
	if res.ArchivedAt == 0 || len(res.MovedUp) != 1 || res.MovedUp[0] != leaf.ID {
		t.Fatalf("archive result %+v", res)
	}

	var list []struct {
		db.Circle
		ChildCircles []int64 `json:"child_circles"`
	}
	call(t, s.handleCircles, "GET", "/api/v2/circles", nil, &list)
	found := false
	for _, c := range list {
		if c.ID == mid.ID {
			found = c.ArchivedAt > 0 && len(c.ChildCircles) == 0
		}
		if c.ID == top.ID && len(c.ChildCircles) != 2 {
			t.Fatalf("top children %v", c.ChildCircles)
		}
	}
	if !found {
		t.Fatalf("archived circle missing from the list or still has children: %+v", list)
	}

	var h db.CircleHome
	if code := call(t, s.handleCircleByID, "GET", fmt.Sprintf("/api/v2/circles/%d/home", mid.ID), nil, &h); code != 200 || h.Circle.ArchivedAt == 0 {
		t.Fatalf("archived home: %d %+v", code, h.Circle)
	}

	if code := call(t, s.handleCircleByID, "POST", fmt.Sprintf("/api/v2/circles/%d/unarchive", mid.ID), map[string]any{}, nil); code != 200 {
		t.Fatalf("unarchive: %d", code)
	}
	if c, _ := st.GetCircle(mid.ID); c.ArchivedAt != 0 {
		t.Fatal("not restored")
	}
	if code := call(t, s.handleCircleByID, "POST", "/api/v2/circles/9999/archive", map[string]any{}, nil); code != 404 {
		t.Fatalf("unknown: %d", code)
	}
}

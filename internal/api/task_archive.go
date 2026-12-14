package api

import (
	"fmt"
	"time"
)

// startTaskArchiver runs the 90-day task sweep once at startup and then once
// a day (the same pattern as startDebugHousekeeping). An open task with no
// action for 90 days becomes "archived" (see db.ArchiveStaleTasks).
func (s *Server) startTaskArchiver() {
	go func() {
		sweep := func() {
			n, err := s.store.ArchiveStaleTasks(time.Now().Unix())
			if err != nil {
				fmt.Printf("Task archive sweep failed: %v\n", err)
				return
			}
			if n > 0 {
				fmt.Printf("Task archive sweep: %d old task(s) archived\n", n)
			}
		}
		sweep()
		t := time.NewTicker(24 * time.Hour)
		defer t.Stop()
		for range t.C {
			sweep()
		}
	}()
}

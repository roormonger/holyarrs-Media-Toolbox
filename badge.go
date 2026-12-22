package main

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"time"
)

// declaredPages are the plugin's pages, with the number of blocked imports in
// their titles. HolyArrs' sidebar rows take only a title, so that is where a
// count can show; it reads the titles again every minute. A pin is kept by
// the page's id, so a new title leaves it in place.
func declaredPages(blocked int) []map[string]any {
	count := ""
	if blocked > 0 {
		count = fmt.Sprintf(" (%d)", blocked)
	}
	side := map[string]string{"section": "activity"}
	return []map[string]any{
		// Also in a title's "More" menu, so the sidebar stays on this row when
		// opened from there. A page has one title, so the menu shows the count
		// too. title.html without a title goes to the dashboard.
		{"id": "jobs", "title": "Media Transcoder" + count, "file": "title.html", "sidebar": side, "on_titles": []string{"movie", "show"}},
		{"id": "blocked", "title": "Fix blocked imports" + count, "file": "blocked.html", "sidebar": side},
	}
}

// declare tells HolyArrs the pages, with the count as it stands.
func (s *site) declare(ctx context.Context) error {
	s.countMu.Lock()
	defer s.countMu.Unlock()
	return s.put(ctx, int(s.blocked.Load()))
}

// put is declare's request; the caller holds countMu.
func (s *site) put(ctx context.Context, n int) error {
	status, _, err := s.q.hub.c.call(ctx, http.MethodPut, pagesHook, declaredPages(n))
	if err == nil && status >= http.StatusMultipleChoices {
		err = fmt.Errorf("declaring pages: HolyArrs answered %d", status)
	}
	if err == nil {
		s.titled = n
	}
	return err
}

// show keeps the count for the tab, and renames the pages when it changed.
func (s *site) show(ctx context.Context, n int) {
	s.countMu.Lock()
	defer s.countMu.Unlock()
	s.blocked.Store(int32(n))
	if n != s.titled {
		if err := s.put(ctx, n); err != nil {
			log.Print(err)
		}
	}
}

// waiting is how many of the listed imports still want a fix.
func waiting(list []blockedEntry, jobs map[int64]Job) int {
	n := 0
	for _, e := range list {
		if j, has := jobs[e.SlotID]; !has || j.Fix.DownloadID != e.DownloadID || j.State != stateDone {
			n++
		}
	}
	return n
}

// count reads the blocked imports and shows how many there are. A failed read
// keeps the last number.
func (s *site) count(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	list, jobs, err := s.entries(ctx)
	if err != nil {
		log.Printf("counting blocked imports: %v", err)
		return
	}
	s.show(ctx, waiting(list, jobs))
}

// counting counts at once, every minute, and when asked.
func (s *site) counting(ctx context.Context, asked <-chan struct{}) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		s.count(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-asked:
		}
	}
}

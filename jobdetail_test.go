package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestCompareTracks(t *testing.T) {
	a := func(lang, format, name string) Track { return Track{"Audio", lang, format, name} }
	got, reordered := compareTracks(
		[]Track{a("FRE", "AC3 5.1", ""), a("ENG", "AC3 5.1", "Inglish"), a("ENG", "DTS 5.1", "")},
		[]Track{a("ENG", "AC3 5.1", "English"), a("ENG", "AAC 2.0", "")})
	want := []string{trackRemoved, trackChanged, trackRenamed}
	if len(got) != len(want) || reordered {
		t.Fatalf("%+v %v", got, reordered)
	}
	for i := range want {
		if got[i].What != want[i] {
			t.Errorf("line %d: %+v, want %s", i, got[i], want[i])
		}
	}
	if _, reordered := compareTracks([]Track{a("FRE", "AC3 2.0", ""), a("ENG", "AC3 2.0", "")},
		[]Track{a("ENG", "AC3 2.0", ""), a("FRE", "AC3 2.0", "")}); !reordered {
		t.Error("a new order went unnoticed")
	}
}

// The page behind Log, for jobs that have everything, nothing, or are running.
func TestJobPage(t *testing.T) {
	r := newRig(t, nil)
	now := time.Now()
	old := Media{Size: 100 << 20, Video: "H264 720p", Audio: []string{"ENG AC3 5.1"}, Subtitles: 2}
	new_ := Media{Size: 40 << 20, Video: "HEVC 720p", Audio: []string{"ENG AAC 2.0"}}
	page := func(j Job) string {
		t.Helper()
		r.q.mu.Lock()
		r.q.list = []*Job{&j}
		r.q.mu.Unlock()
		code, body := r.s.file(context.Background(), "job-"+strconv.Itoa(j.ID)+".html")
		if code != 200 {
			t.Fatal(code)
		}
		return string(body)
	}
	has := func(body string, wants ...string) {
		t.Helper()
		for _, w := range wants {
			if !strings.Contains(body, w) {
				t.Errorf("lacks %q", w)
			}
		}
	}
	// Recorded before tracks were kept.
	has(page(Job{ID: 1, Title: "Film", State: stateDone, Started: now.Add(-90 * time.Second), Finished: now,
		Profile: &Profile{Name: "Default"}, Results: []FileResult{{Name: "Film.mkv", Out: "Film.mkv", Before: old, After: new_, SubsRemoved: 2}}, Log: []string{"a line"}}),
		"100.0 MiB → 40.0 MiB", "60% smaller", "1m 30s", "Default", "H264 720p → HEVC 720p", "Audio before", "2 subtitle", `<details class="card joblog">`)
	has(page(Job{ID: 2, Title: "Broken", State: stateFailed, Message: "ffmpeg said no", Log: []string{"why"}}),
		"Broken", "ffmpeg said no", `<details class="card joblog" open>`)
	has(page(Job{ID: 3, Title: "Stopped", State: stateCancelled}), "Stopped", stateCancelled)
	running := page(Job{ID: 4, Title: "Busy", State: stateRunning, Message: "encoding", Progress: 0.5, Started: now, Log: []string{"x"}})
	has(running, `value="50"`, "location.reload", "<h2>Log</h2>")
}

// HolyArrs names no folders to a plugin, so a file's title, and its picture,
// are found from the files each title lists.
func TestTitleFoundByItsFiles(t *testing.T) {
	library := t.TempDir()
	arr := &showArr{library: library}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/titles" {
			_, _ = w.Write([]byte(`{"titles":[{"id":7,"name":"Series"}]}`))
			return
		}
		arr.ServeHTTP(w, r)
	}))
	defer server.Close()
	h := &hub{c: &client{target: server.URL, http: server.Client()}, art: filepath.Join(t.TempDir(), "art")}
	if got := h.file(context.Background(), filepath.Join(library, "Series", "Season 01", "Series S01E02.mkv")); got == nil || got.TitleID != 7 {
		t.Errorf("%+v", got)
	}
	if got := h.file(context.Background(), filepath.Join(library, "Series", "extra.mkv")); got != nil {
		t.Errorf("a file the title does not list: %+v", got)
	}
}

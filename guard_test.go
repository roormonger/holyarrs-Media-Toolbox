package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// guardArr answers for one Library folder with a film in it.
type guardArr struct {
	library             string
	protected, lookOnly bool
	broken              bool
}

func (a *guardArr) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	answer := func(v any) { _ = json.NewEncoder(w).Encode(v) }
	if a.broken {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	switch r.URL.Path {
	case "/api/v1/library-folders":
		answer(map[string]any{"library_folders": []map[string]any{{"id": 1, "kind": "movie", "path": a.library}}})
	case "/api/v1/titles":
		at := filepath.Join(a.library, "Film (2001)")
		answer(map[string]any{"titles": []map[string]any{{"id": 4, "name": "Film", "folder_path": at,
			"versions": []map[string]any{{"folder_path": at, "library_folder_id": 1}}}}})
	case "/api/v1/titles/4/copies":
		answer(map[string]any{"versions": []map[string]any{{"id": 2, "library_folder_id": 1, "look_only": a.lookOnly}},
			"files": []map[string]any{{"ID": 1, "VersionID": 2, "RelativePath": "Film (2001)/Film.mkv", "Protected": a.protected}}})
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func guarded(t *testing.T) (*rig, *guardArr, string) {
	t.Helper()
	r := newRig(t, nil)
	film := filepath.Join(r.folders["folder 1"], "Film (2001)", "Film.mkv")
	sample(t, film, "libx264")
	arr := &guardArr{library: r.folders["folder 1"]}
	server := httptest.NewServer(arr)
	t.Cleanup(server.Close)
	r.q.hub = &hub{c: &client{target: server.URL, http: server.Client()}, art: filepath.Join(t.TempDir(), "art")}
	return r, arr, film
}

func bytesOf(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestProtectedAndLookOnlyFilesAreLeftAlone(t *testing.T) {
	for name, set := range map[string]func(*guardArr){
		"protected": func(a *guardArr) { a.protected = true },
		"look-only": func(a *guardArr) { a.lookOnly = true },
	} {
		r, arr, film := guarded(t)
		before := bytesOf(t, film)
		set(arr)
		ctx := context.Background()
		// Run a file now: the choice to replace is not offered, and a forced one is refused.
		if _, page := r.s.pick(ctx, film, quick()); strings.Contains(string(page), "Replace the original") || !strings.Contains(string(page), name) {
			t.Errorf("%s: the pick page offers to replace", name)
		}
		r.s.start(film, quick(), true, "")
		// A folder job passes it by, and lists it once however often it runs.
		rule := Rule{ID: 9, Name: "Folder", Type: ruleManual, Enabled: true, Profile: 1, Replace: true, Sources: []string{r.folders["folder 1"]}}
		r.q.runRule(rule, false)
		r.q.runRule(rule, false)
		r.work(t)
		jobs := r.q.snapshot()
		if len(jobs) != 1 || jobs[0].State != stateSkipped || !strings.Contains(jobs[0].Message, name) || bytesOf(t, film) != before {
			t.Errorf("%s: %+v", name, jobs)
		}
	}
	// Protected after it was queued: the swap still does not happen.
	r, arr, film := guarded(t)
	before := bytesOf(t, film)
	r.s.start(film, quick(), true, "")
	arr.protected = true
	r.work(t)
	if j := r.q.snapshot()[0]; j.State != stateSkipped || bytesOf(t, film) != before {
		t.Errorf("%+v", j)
	}
	// HolyArrs not answering is not a yes.
	r, arr, film = guarded(t)
	before = bytesOf(t, film)
	r.s.start(film, quick(), true, "")
	arr.broken = true
	r.work(t)
	if j := r.q.snapshot()[0]; j.State != stateFailed || bytesOf(t, film) != before {
		t.Errorf("%+v", j)
	}
}

func TestTrashOutlivesItsJob(t *testing.T) {
	r, arr, film := guarded(t)
	before := bytesOf(t, film)
	r.s.start(film, quick(), true, "")
	r.work(t)
	made := filepath.Join(filepath.Dir(film), "Film.mkv")
	if j := r.q.snapshot()[0]; j.State != stateDone || bytesOf(t, made) == before {
		t.Fatalf("%+v", j)
	}
	r.q.forget(0)
	list := r.q.trashList()
	if len(list) != 1 || list[0].Original != film {
		t.Fatalf("%+v", list)
	}
	ctx := context.Background()
	id := fmt.Sprint(r.s.id(list[0].Kept))
	_, page := r.s.untrashPage(ctx, id, 0, "")
	if !strings.Contains(string(page), "There now:") || bytesOf(t, film) == before {
		t.Fatal("putting back should ask first: " + string(page))
	}
	// A protected file is not swapped back either.
	arr.protected = true
	if err := r.s.untrash(ctx, list[0], sight(list[0].inTheWay())); err == nil || bytesOf(t, film) == before {
		t.Fatal("restored over a protected file", err)
	}
	arr.protected = false
	// What changed since the question is not overwritten.
	seen := sight(list[0].inTheWay())
	write(t, film, "someone else's")
	if err := r.s.untrash(ctx, list[0], seen); err == nil {
		t.Fatal("overwrote a file that changed")
	}
	if err := r.s.untrash(ctx, list[0], sight(list[0].inTheWay())); err != nil {
		t.Fatal(err)
	}
	if bytesOf(t, film) != before {
		t.Fatal("not put back")
	}
	now := r.q.trashList()
	if len(now) != 1 || bytesOf(t, now[0].Kept) != "someone else's" {
		t.Fatalf("what was there is not in the trash: %+v", now)
	}
}

// A file whose kind the transcode changed goes back under its own name, and
// the replacement leaves.
func TestTrashPutsBackARenamedFile(t *testing.T) {
	r := newRig(t, nil)
	film := filepath.Join(r.folders["folder 1"], "Film.mp4")
	sample(t, film, "libx264")
	before := bytesOf(t, film)
	r.s.start(film, quick(), true, "")
	r.work(t)
	made := filepath.Join(r.folders["folder 1"], "Film.mkv")
	list := r.q.trashList()
	if len(list) != 1 || list[0].Replacement != made || !exists(made) {
		t.Fatalf("%+v %+v", list, r.q.snapshot())
	}
	if err := r.s.untrash(context.Background(), list[0], sight(list[0].inTheWay())); err != nil {
		t.Fatal(err)
	}
	if exists(made) || bytesOf(t, film) != before {
		t.Error("the replacement stayed, or the original is wrong")
	}
}

func TestDownloadsAreNotReplaced(t *testing.T) {
	r := newRig(t, nil)
	film := filepath.Join(r.folders["downloads"], "Film", "Film.mkv")
	sample(t, film, "libx264")
	before := bytesOf(t, film)
	_, page := r.s.pick(context.Background(), film, quick())
	if strings.Contains(string(page), "Replace the original") || !strings.Contains(string(page), "Save to a folder") || !strings.Contains(string(page), "seeding") {
		t.Errorf("pick page: %s", page)
	}
	r.s.start(film, quick(), true, "")
	rule := Rule{ID: 9, Name: "Folder", Type: ruleManual, Enabled: true, Profile: 1, Replace: true, Sources: []string{r.folders["downloads"]}}
	r.q.runRule(rule, false)
	// A job queued before this rule existed is stopped at the swap.
	r.q.addManual(filepath.Join(r.folders["downloads"], "Film", "Film.mkv"), quick(), true, "")
	r.work(t)
	for _, j := range r.q.snapshot() {
		if j.State != stateSkipped || !strings.Contains(j.Message, "seeding") {
			t.Errorf("%+v", j)
		}
	}
	if bytesOf(t, film) != before {
		t.Error("the download was changed")
	}
	if got := r.s.checkFolderJob(context.Background(), &rule, true, 1); !strings.Contains(strings.Join(got, " "), "seeding") {
		t.Errorf("the job form takes it: %v", got)
	}
}

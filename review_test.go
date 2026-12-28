package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

// Two titles under one top folder, as in a folder per collection. The shorter
// name is in the longer one's path, and its file is listed first.
func TestSharedTopFolderStillAsksTheOwner(t *testing.T) {
	r, _, _ := guarded(t)
	library := r.folders["folder 1"]
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		answer := func(v any) { _ = json.NewEncoder(w).Encode(v) }
		copies := func(path string, protected bool) {
			answer(map[string]any{"versions": []map[string]any{{"id": 1, "library_folder_id": 1}},
				"files": []map[string]any{{"VersionID": 1, "RelativePath": path, "Protected": protected}}})
		}
		switch req.URL.Path {
		case "/api/v1/library-folders":
			answer(map[string]any{"library_folders": []map[string]any{{"id": 1, "kind": "movie", "path": library}}})
		case "/api/v1/titles":
			answer(map[string]any{"titles": []map[string]any{{"id": 1, "name": "Alien"}, {"id": 2, "name": "Aliens"}}})
		case "/api/v1/titles/1/copies":
			copies("Alien Collection/Alien/Alien.mkv", false)
		case "/api/v1/titles/2/copies":
			copies("Alien Collection/Aliens/Aliens.mkv", true)
		}
	}))
	t.Cleanup(server.Close)
	r.q.hub = &hub{c: &client{target: server.URL, http: server.Client()}}
	path := filepath.Join(library, "Alien Collection", "Aliens", "Aliens.mkv")
	if err := r.q.shelf().mayChange(context.Background(), path); !errors.Is(err, protectedWhy) {
		t.Errorf("%v", err)
	}
}

// Another title's protected film can sit in the folder of the title named in
// the path.
func TestAnotherTitlesFilmInTheSameFolderStaysProtected(t *testing.T) {
	r, _, _ := guarded(t)
	library := r.folders["folder 1"]
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		answer := func(v any) { _ = json.NewEncoder(w).Encode(v) }
		copies := func(path string, protected bool) {
			answer(map[string]any{"versions": []map[string]any{{"id": 1, "library_folder_id": 1}},
				"files": []map[string]any{{"VersionID": 1, "RelativePath": path, "Protected": protected}}})
		}
		switch req.URL.Path {
		case "/api/v1/library-folders":
			answer(map[string]any{"library_folders": []map[string]any{{"id": 1, "kind": "movie", "path": library}}})
		case "/api/v1/titles":
			answer(map[string]any{"titles": []map[string]any{{"id": 1, "name": "Big Buck Bunny"}, {"id": 2, "name": "The Empire Strikes Back"}}})
		case "/api/v1/titles/1/copies":
			copies("Big Buck Bunny/Big Buck Bunny.mkv", false)
		case "/api/v1/titles/2/copies":
			copies("Big Buck Bunny/Episode V.mkv", true)
		}
	}))
	t.Cleanup(server.Close)
	r.q.hub = &hub{c: &client{target: server.URL, http: server.Client()}}
	path := filepath.Join(library, "Big Buck Bunny", "Episode V.mkv")
	if err := r.q.shelf().mayChange(context.Background(), path); !errors.Is(err, protectedWhy) {
		t.Errorf("%v", err)
	}
}

func TestSwapLeavesAChangedOrCancelledFileAlone(t *testing.T) {
	for name, try := range map[string]func(ctx context.Context, cancel func(), made, src, was string) error{
		"changed": func(ctx context.Context, _ func(), made, src, was string) error {
			if err := os.WriteFile(src, []byte("a better file"), 0o666); err != nil {
				return err
			}
			return swapFile(ctx, made, src, src, was)
		},
		"cancelled": func(ctx context.Context, cancel func(), made, src, was string) error {
			cancel()
			return swapFile(ctx, made, src, src, was)
		},
	} {
		dir := t.TempDir()
		src, made := filepath.Join(dir, "film.mkv"), filepath.Join(dir, "made.mkv")
		for _, p := range []string{src, made} {
			if err := os.WriteFile(p, []byte(filepath.Base(p)), 0o666); err != nil {
				t.Fatal(err)
			}
		}
		ctx, cancel := context.WithCancel(context.Background())
		err := try(ctx, cancel, made, src, signature(src))
		cancel()
		if err == nil || bytesOf(t, src) == "made.mkv" {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// An episode the show does not list is not imported, but must be handed back.
func TestSeasonPackHandsBackEveryVideo(t *testing.T) {
	r := newRig(t, nil)
	pack := filepath.Join(r.folders["downloads"], "Show.S01.x264-GRP")
	names := []string{"Show.S01E01.x264-GRP.mkv", "Show.S01E02.x264-GRP.mkv", "Show.S01E99.x264-GRP.mkv"}
	for _, n := range names {
		sample(t, filepath.Join(pack, n), "libx264")
	}
	for name, listed := range map[string][]string{"one video": names[:1], "a pack": names[:2]} {
		var paths []string
		for _, n := range listed {
			paths = append(paths, "Show.S01.x264-GRP/"+n)
		}
		in := ask(int64(len(listed)), "downloads", paths...)
		for _, n := range names {
			in.Files = append(in.Files, fileRef{"downloads", "Show.S01.x264-GRP/" + n})
		}
		r.q.check(context.Background(), in)
		r.work(t)
		a := r.q.check(context.Background(), in)
		if a.Answer != "replace" {
			t.Fatalf("%s: %+v: %+v", name, a, r.q.snapshot()[0])
		}
		extra := filepath.Join(r.folders["downloads"], a.Path, "Show.S01.x264-GRP", names[2])
		if bytesOf(t, extra) != bytesOf(t, filepath.Join(pack, names[2])) {
			t.Errorf("%s: the unlisted episode was changed", name)
		}
	}
}

package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
)

// fakeArr is the parts of HolyArrs a fix of a blocked import talks to.
type fakeArr struct {
	reason   string
	save     string // the download's folder, as the Downloader sees it
	file     string
	size     int64
	library  string
	existing bool // the title already has a file
	atOnce   bool // replaced files are deleted at once
	imported []map[string]any

	mu     sync.Mutex
	titles []string // of the pages, as last declared
}

func (f *fakeArr) declared() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.titles
}

func (f *fakeArr) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	answer := func(v any) { _ = json.NewEncoder(w).Encode(v) }
	switch r.URL.Path {
	case "/api/v1/plugin-hooks/pages":
		var pages []struct {
			Title string `json:"title"`
		}
		_ = json.NewDecoder(r.Body).Decode(&pages)
		f.mu.Lock()
		f.titles = nil
		for _, p := range pages {
			f.titles = append(f.titles, p.Title)
		}
		f.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	case "/api/v1/needs-decision":
		answer(map[string]any{"items": []map[string]any{{"slot_id": 5, "title_id": 2, "title": "Film", "year": 2020, "version": "HD", "kind": "movie",
			"reason": f.reason, "download_id": 9, "has_copy": f.existing}}})
	case "/api/v1/downloads/view":
		answer(map[string]any{"downloads": []any{}})
	case "/api/v1/downloads":
		answer(map[string]any{"downloads": []map[string]any{{"ID": 9, "SavePath": f.save, "FilesSeen": []map[string]any{{"name": f.file, "size": f.size}}}}})
	case "/api/v1/titles/2":
		answer(map[string]any{"name": "Film", "year": 2020, "original_language": "en", "slots": []map[string]any{{"id": 5, "version_id": 1}}})
	case "/api/v1/titles/2/copies":
		files := []map[string]any{}
		if f.existing {
			files = append(files, map[string]any{"ID": 40, "SlotIDs": []int{5}, "RelativePath": "Film (2020)/Film.mkv", "Size": 10, "State": "present"})
		}
		if len(f.imported) > 0 {
			files = []map[string]any{{"ID": 41, "SlotIDs": []int{5}, "RelativePath": "Film (2020)/Film.mkv", "Size": 10, "State": "present"}}
		}
		answer(map[string]any{"files": files, "versions": []map[string]any{{"id": 1, "label": "HD", "library_folder_id": 3, "audio_languages": []string{"en"}}}})
	case "/api/v1/titles":
		answer(map[string]any{"titles": []any{}})
	case "/api/v1/library-folders":
		answer(map[string]any{"library_folders": []map[string]any{{"id": 3, "kind": "movie", "path": f.library}}})
	case "/api/v1/manual-import/scan":
		answer(map[string]any{"delete_at_once": f.atOnce})
	case "/api/v1/manual-import":
		var in struct {
			Items []map[string]any `json:"items"`
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		item := in.Items[0]
		// HolyArrs moves the file into the Library.
		at := filepath.Join(f.library, "imported"+filepath.Ext(item["path"].(string)))
		if err := os.Rename(item["path"].(string), at); err != nil {
			answer(map[string]any{"results": []map[string]any{{"outcome": "failed", "error": err.Error()}}})
			return
		}
		item["at"] = at
		f.imported = append(f.imported, item)
		answer(map[string]any{"results": []map[string]any{{"outcome": "placed"}}})
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

// foreign makes a download whose two audio tracks are tagged French and not
// at all, with two subtitles.
func foreign(t *testing.T, path string) {
	t.Helper()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("no ffmpeg on this machine")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	subs := filepath.Join(t.TempDir(), "s.srt")
	write(t, subs, "1\n00:00:00,000 --> 00:00:01,000\nhello\n")
	out, err := exec.Command("ffmpeg", "-y", "-v", "error",
		"-f", "lavfi", "-i", "testsrc2=size=320x240:rate=24:duration=2",
		"-f", "lavfi", "-i", "sine=frequency=300:duration=2",
		"-f", "lavfi", "-i", "sine=frequency=600:duration=2",
		"-i", subs, "-i", subs,
		"-map", "0", "-map", "1", "-map", "2", "-map", "3", "-map", "4",
		"-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p", "-c:a", "aac", "-c:s", "srt",
		"-metadata:s:a:0", "language=fre", "-metadata:s:a:0", "title=Francais",
		"-metadata:s:a:1", "language=und", "-metadata:s:a:1", "title=English 2.0",
		"-metadata:s:s:0", "language=fre", "-metadata:s:s:1", "language=eng",
		"-disposition:a:0", "default", "-disposition:s:0", "default", path).CombinedOutput()
	if err != nil {
		t.Fatalf("cannot make the clip: %s", out)
	}
}

type blockedRig struct {
	*rig
	arr *fakeArr
	src string
}

func newBlocked(t *testing.T) *blockedRig {
	t.Helper()
	r := newRig(t, nil)
	src := filepath.Join(r.folders["downloads"], "Film.2020.1080p.x264-GRP", "Film.2020.1080p.x264-GRP.mkv")
	foreign(t, src)
	st, err := os.Stat(src)
	if err != nil {
		t.Fatal(err)
	}
	arr := &fakeArr{reason: "No English audio.", save: "/client/Film.2020.1080p.x264-GRP", file: filepath.Base(src), size: st.Size(), library: r.folders["folder 1"]}
	server := httptest.NewServer(arr)
	t.Cleanup(server.Close)
	r.q.hub = &hub{c: &client{target: server.URL, http: server.Client()}, art: filepath.Join(t.TempDir(), "art")}
	return &blockedRig{r, arr, src}
}

func (r *blockedRig) page(t *testing.T, name string) string {
	t.Helper()
	code, body := r.s.file(context.Background(), name)
	if code != http.StatusOK {
		t.Fatalf("%s: %d", name, code)
	}
	return string(body)
}

// English stereo first under a new name, French after it, English subtitle only.
var chosen = "a1d:eng~" + base64.RawURLEncoding.EncodeToString([]byte("Main mix")) + ".a0:fre.s1f"

func TestBlockedImportIsFixed(t *testing.T) {
	for _, profile := range []string{"0", "1"} { // no transcode, then with a profile
		r := newBlocked(t)
		page := r.page(t, "blocked.html")
		for _, want := range []string{"Film (2020)", "Pick a language", `data-sel="a1"`, `<option value="eng" selected>`, "No transcode", "Profile: "} {
			if !strings.Contains(page, want) {
				t.Errorf("the page lacks %q", want)
			}
		}
		if got := r.page(t, "fix/5/9/0/"+profile+"/a1d:eng.a0.js"); !strings.Contains(got, `"error":""`) {
			t.Fatal(got)
		}
		r.q.stop(r.q.snapshot()[0].ID)
		if got := r.page(t, "fix/5/9/0/"+profile+"/"+chosen+".js"); !strings.Contains(got, `"error":""`) {
			t.Fatal(got)
		}
		r.work(t)
		job := r.q.snapshot()[0]
		if job.State != stateDone || len(r.arr.imported) != 1 {
			t.Fatalf("%s: %+v", profile, job)
		}
		item := r.arr.imported[0]
		if item["replace"] != false || item["mode"] != "move" || item["slot_id"] != float64(5) {
			t.Errorf("import request %v", item)
		}
		out := item["at"].(string)
		info, err := r.q.tools.Probe(context.Background(), out)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, s := range append(info.Audio(), info.Subtitles()...) {
			got = append(got, fmt.Sprintf("%s %q %v %v", s.Lang, s.Title, s.Default, s.Forced))
		}
		want := []string{`eng "Main mix" true false`, `fre "Francais" false false`, `eng "" false true`}
		if !slices.Equal(got, want) {
			t.Errorf("%s: tracks %v, want %v", profile, got, want)
		}
		codec := map[string]string{"0": "h264", "1": "hevc"}[profile]
		if v := info.MainVideo(); v.Codec != codec {
			t.Errorf("%s: video is %s", profile, v.Codec)
		}
		name := map[string]string{"0": "Film.2020.1080p.x264-GRP.mkv", "1": "Film.2020.1080p.x265-GRP.mkv"}[profile]
		if filepath.Base(item["path"].(string)) != name {
			t.Errorf("%s: imported as %s", profile, item["path"])
		}
		if !exists(r.src) {
			t.Error("the download was changed")
		}
		if exists(filepath.Join(r.arr.library, workDir)) {
			t.Error("the working folder was left in the Library")
		}
	}
}

func TestBlockedImportRefusals(t *testing.T) {
	r := newBlocked(t)
	for request, want := range map[string]string{
		"5/9/0/0/a0.js":      "no audio track would be English",
		"5/9/0/0/s0.js":      "keep at least one audio track",
		"5/9/40/0/a1:eng.js": "changed",
		"5/9/0/99/a1:eng.js": "profile is gone",
		"6/9/0/0/a1:eng.js":  "no longer blocked",
	} {
		if got := r.page(t, "fix/"+request); !strings.Contains(got, want) {
			t.Errorf("%s: %s", request, got)
		}
	}
	if n := len(r.q.snapshot()); n != 0 {
		t.Fatalf("%d jobs were queued", n)
	}
	r.arr.reason = "The release is a sample."
	if page := r.page(t, "blocked.html"); strings.Contains(page, "Film (2020)") {
		t.Error("a reason no track can answer is listed")
	}
}

func TestBlockedImportKeepsTheOldFileSafe(t *testing.T) {
	r := newBlocked(t)
	r.arr.existing, r.arr.atOnce = true, true
	if got := r.page(t, "fix/5/9/40/0/a1d:eng.js"); !strings.Contains(got, `"error":""`) {
		t.Fatal(got)
	}
	r.work(t)
	if job := r.q.snapshot()[0]; job.State != stateFailed || !strings.Contains(job.Message, "delete replaced files at once") || len(r.arr.imported) != 0 {
		t.Fatalf("%+v", job)
	}
	r.arr.atOnce = false
	r.page(t, "fix/5/9/40/0/a1d:eng.js")
	r.work(t)
	if job := r.q.snapshot()[0]; job.State != stateDone || !strings.Contains(job.Message, "Recently deleted") || r.arr.imported[0]["replace"] != true {
		t.Fatalf("%+v", job)
	}
}

func TestBlockedImportsAreCounted(t *testing.T) {
	r := newBlocked(t)
	ctx := context.Background()
	titles := func(want ...string) {
		t.Helper()
		if got := r.arr.declared(); !slices.Equal(got, want) {
			t.Errorf("titles %q, want %q", got, want)
		}
	}
	r.s.count(ctx)
	titles("Media Transcoder (1)", "Fix blocked imports (1)")
	if !strings.Contains(r.page(t, "title-2.html"), `href="blocked-2.html"`) || !strings.Contains(r.page(t, "blocked-2.html"), "Film (2020)") || strings.Contains(r.page(t, "blocked-3.html"), "Film (2020)") {
		t.Error("the title's own blocked download is not linked or filtered")
	}
	if !strings.Contains(r.page(t, "jobs.html"), "Blocked imports (1)</a>") {
		t.Error("the tab has no count")
	}
	r.page(t, "fix/5/9/0/0/a1d:eng.js")
	r.work(t)
	r.s.count(ctx)
	titles("Media Transcoder", "Fix blocked imports")
	if !strings.Contains(r.page(t, "jobs.html"), "Blocked imports</a>") {
		t.Error("the tab still has a count")
	}
}

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/roormonger/holyarrs-Media-Transcoder/internal/ffmpeg"
)

// showArr answers for one show with two episodes.
type showArr struct {
	library string
	rescans atomic.Int32
}

func (a *showArr) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	answer := func(v any) { _ = json.NewEncoder(w).Encode(v) }
	switch r.URL.Path {
	case "/api/v1/titles":
		at := filepath.Join(a.library, "Series")
		answer(map[string]any{"titles": []map[string]any{{"id": 7, "name": "Series", "folder_path": at,
			"versions": []map[string]any{{"folder_path": at, "library_folder_id": 3}}}}})
	case "/api/v1/titles/7":
		answer(map[string]any{"kind": "show", "name": "Series", "year": 2001, "slots": []map[string]any{}})
	case "/api/v1/titles/7/copies":
		answer(map[string]any{"versions": []map[string]any{{"id": 1, "library_folder_id": 3}}, "files": []map[string]any{
			{"ID": 11, "VersionID": 1, "SlotIDs": []int{1}, "RelativePath": "Series/Season 01/Series S01E01.mkv", "Size": 100, "State": "present"},
			{"ID": 12, "VersionID": 1, "SlotIDs": []int{2}, "RelativePath": "Series/Season 01/Series S01E02.mkv", "Size": 100, "State": "present"},
		}})
	case "/api/v1/library-folders":
		answer(map[string]any{"library_folders": []map[string]any{{"id": 3, "kind": "show", "path": a.library}}})
	case "/api/v1/titles/7/rescan":
		a.rescans.Add(1)
		w.WriteHeader(http.StatusAccepted)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func TestEpisodeTracksAreRewrittenAndPutBack(t *testing.T) {
	r := newRig(t, nil)
	season := filepath.Join(r.folders["folder 1"], "Series", "Season 01")
	one, two := filepath.Join(season, "Series S01E01.mkv"), filepath.Join(season, "Series S01E02.mkv")
	foreign(t, one)
	foreign(t, two)
	original, err := os.ReadFile(two)
	if err != nil {
		t.Fatal(err)
	}
	arr := &showArr{library: r.folders["folder 1"]}
	server := httptest.NewServer(arr)
	t.Cleanup(server.Close)
	r.q.hub = &hub{c: &client{target: server.URL, http: server.Client()}, art: filepath.Join(t.TempDir(), "art")}
	page := func(name string) string {
		t.Helper()
		code, body := r.s.file(context.Background(), name)
		if code != http.StatusOK {
			t.Fatalf("%s: %d", name, code)
		}
		return string(body)
	}
	if got := page("title-7.html"); !strings.Contains(got, "Season 1<") || !strings.Contains(got, `value="12"`) || strings.Contains(got, "<tbody") {
		t.Errorf("the show does not offer its episodes to pick: %s", got)
	}
	got := page("tracks-7-12.html")
	for _, want := range []string{`data-key="12"`, `data-sel="a1"`, `data-sel="s1"`, "No transcode", "<h3>Transcode</h3>", `data-effects="{&#34;1&#34;:{`} {
		if !strings.Contains(got, want) {
			t.Errorf("the editor lacks %q", want)
		}
	}
	if !strings.Contains(got, `<a class="btn" href="title-7.html">Choose other files</a>`) {
		t.Error("no button back to the list of episodes")
	}
	// The second audio track only, tagged English; no subtitles.
	if got := page("tx/7/12/0/a1d:eng.js"); !strings.Contains(got, `"error":""`) {
		t.Fatal(got)
	}
	if got := page("tx/7/12/0/a1d:eng.js"); !strings.Contains(got, "already") {
		t.Error("a second job for the file was taken: " + got)
	}
	r.work(t)
	job := r.q.snapshot()[0]
	if job.State != stateDone || arr.rescans.Load() != 1 {
		t.Fatalf("%+v, %d rescans", job, arr.rescans.Load())
	}
	info, err := r.q.tools.Probe(context.Background(), two)
	if err != nil {
		t.Fatal(err)
	}
	var tracks []string
	for _, s := range append(info.Audio(), info.Subtitles()...) {
		tracks = append(tracks, s.Lang+" "+s.Title)
	}
	if !slices.Equal(tracks, []string{"eng English 2.0"}) {
		t.Errorf("tracks %v", tracks)
	}
	if kept, err := os.ReadFile(job.Edit.Kept); err != nil || string(kept) != string(original) {
		t.Fatal("the original is not in the trash", err)
	}
	if !strings.Contains(page("edits-7.js"), `"undo":true`) {
		t.Error("no way back is offered")
	}
	page(fmt.Sprintf("restore-%d.html", job.ID))
	if now, err := os.ReadFile(two); err != nil || string(now) != string(original) {
		t.Fatal("the original was not put back", err)
	}
	if arr.rescans.Load() != 2 || strings.Contains(page("edits-7.js"), `"undo":true`) {
		t.Error("after putting it back: no rescan, or still offered")
	}
	// A profile re-makes the picture as well.
	if got := page("tx/7/11/1/a1d:eng.a0.js"); !strings.Contains(got, `"error":""`) {
		t.Fatal(got)
	}
	r.work(t)
	if job = r.q.snapshot()[0]; job.State != stateDone {
		t.Fatalf("%+v", job)
	}
	if info, err = r.q.tools.Probe(context.Background(), one); err != nil || info.MainVideo().Codec != "hevc" || len(info.Audio()) != 2 {
		t.Fatal("not transcoded", err)
	}
	for request, want := range map[string]string{"7/99/0/a0.js": "no longer part", "7/11/99/a0.js": "profile is gone", "7/11/0/a5.js": "no audio track"} {
		if got := page("tx/" + request); !strings.Contains(got, want) {
			t.Errorf("%s: %s", request, got)
		}
	}
}

// The page is told where a profile and ticked tracks would disagree.
func TestProfileEffects(t *testing.T) {
	r := newRig(t, nil)
	info := &ffmpeg.Info{Container: "matroska", Streams: []ffmpeg.Stream{
		{Index: 0, Type: "video", Codec: "h264", Width: 1280, Height: 720},
		{Index: 1, Type: "audio", Codec: "truehd", Lang: "eng", Channels: 8},
		{Index: 2, Type: "audio", Codec: "aac", Lang: "spa", Channels: 2},
		{Index: 3, Type: "subtitle", Codec: "hdmv_pgs_subtitle", Lang: "eng"},
	}}
	p, _ := r.q.profiles.get(1)
	p.Container, p.Languages, p.OnlyMatching = "mp4", "eng", true
	if err := r.q.profiles.put(p); err != nil {
		t.Fatal(err)
	}
	var got map[string]effect
	if err := json.Unmarshal([]byte(r.s.effects("/x/film.mkv", info)), &got); err != nil {
		t.Fatal(err)
	}
	e := got["1"]
	if !slices.Equal(e.MP4, []string{"a0", "s0"}) || !e.Rules || slices.Contains(e.Keeps, "a1") || slices.Contains(e.Keeps, "s0") {
		t.Errorf("%+v", e)
	}
}

// Edits already saved are not left unread by HolyArrs when the last one of the
// title fails or is cancelled.
func TestTitleIsRescannedWhenTheLastEditDoesNotSave(t *testing.T) {
	for _, how := range []string{"fails", "is cancelled"} {
		r := newRig(t, nil)
		season := filepath.Join(r.folders["folder 1"], "Series", "Season 01")
		one, two := filepath.Join(season, "Series S01E01.mkv"), filepath.Join(season, "Series S01E02.mkv")
		foreign(t, one)
		foreign(t, two)
		arr := &showArr{library: r.folders["folder 1"]}
		server := httptest.NewServer(arr)
		t.Cleanup(server.Close)
		r.q.hub = &hub{c: &client{target: server.URL, http: server.Client()}, art: filepath.Join(t.TempDir(), "art")}
		for _, request := range []string{"tx/7/11/0/a1d:eng.js", "tx/7/12/0/a1d:eng.js"} {
			if _, got := r.s.file(context.Background(), request); !strings.Contains(string(got), `"error":""`) {
				t.Fatal(string(got))
			}
		}
		last := r.q.snapshot()[0] // newest first
		if how == "fails" {
			if err := os.Remove(last.Src); err != nil {
				t.Fatal(err)
			}
		}
		j, ctx := r.q.take(context.Background())
		r.q.process(ctx, j)
		if n := arr.rescans.Load(); n != 0 {
			t.Fatalf("%s: %d rescans with an edit still to come", how, n)
		}
		if how == "fails" {
			r.work(t)
		} else {
			r.q.stop(last.ID)
			for end := time.Now().Add(5 * time.Second); arr.rescans.Load() == 0 && time.Now().Before(end); {
				time.Sleep(10 * time.Millisecond)
			}
		}
		if n := arr.rescans.Load(); n != 1 {
			t.Errorf("%s: %d rescans", how, n)
		}
	}
}

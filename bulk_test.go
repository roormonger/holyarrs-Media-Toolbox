package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/roormonger/holyarrs-Media-Transcoder/internal/ffmpeg"
)

func TestBulkRule(t *testing.T) {
	info := &ffmpeg.Info{Streams: []ffmpeg.Stream{
		{Index: 0, Type: "video", Codec: "h264"},
		{Index: 1, Type: "audio", Codec: "ac3", Lang: "fre", Default: true},
		{Index: 2, Type: "audio", Codec: "aac", Lang: "eng"},
		{Index: 3, Type: "audio", Codec: "aac", Lang: "eng", Comment: true},
		{Index: 4, Type: "subtitle", Codec: "subrip", Lang: "eng", Forced: true},
		{Index: 5, Type: "subtitle", Codec: "subrip", Lang: "spa"},
	}}
	for _, c := range []struct{ audio, subs, flags, spec, fails string }{
		{"eng", "all", "u", "a1d.a2.s0f.s1", ""},
		{"eng", "eng", "uc", "a1d.s0f", ""},
		{"eng-fre", "none", "c", "a1d.a0", ""},
		{"jpn", "all", "u", "", "no Japanese audio"},
		{"all", "all", "0", "a0d.a1.a2.s0f.s1", ""},
	} {
		r, err := parseRule(c.audio, c.subs, c.flags)
		if err != nil {
			t.Fatal(err)
		}
		p, err := r.apply(info, true)
		if c.fails != "" {
			if err == nil || !strings.Contains(err.Error(), c.fails) {
				t.Errorf("%+v: %v", c, err)
			}
			continue
		}
		if err != nil || p.Spec != c.spec || p.Change != (c.audio != "all") {
			t.Errorf("%+v: %+v %v", c, p, err)
		}
	}
	for _, bad := range [][3]string{{"xx", "all", "u"}, {"all", "some", "u"}, {"all", "all", "z"}, {"", "all", "0"}} {
		if _, err := parseRule(bad[0], bad[1], bad[2]); err == nil {
			t.Errorf("%v was accepted", bad)
		}
	}
}

func TestShowIsListedBySeasonAndChangedAtOnce(t *testing.T) {
	r := newRig(t, nil)
	dir := filepath.Join(r.folders["folder 1"], "Series", "Season 01")
	one, two := filepath.Join(dir, "Series S01E01.mkv"), filepath.Join(dir, "Series S01E02.mkv")
	foreign(t, one)
	foreign(t, two)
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
	list := page("title-7.html")
	for _, want := range []string{`<strong>Season 1</strong>`, `data-id="11"`, `data-id="12"`, `data-jump="0"`, "Bulk Change"} {
		if !strings.Contains(list, want) {
			t.Errorf("the list lacks %q", want)
		}
	}
	if got := page("ep/7/12.js"); !strings.Contains(got, `window.episode(`) || !strings.Contains(got, `data-sel=\"a1\"`) && !strings.Contains(got, `data-sel=\"a1\"`) {
		t.Errorf("no editor: %s", got)
	}
	if got := page("peek/7/0/eng/eng/u/11.12.js"); strings.Count(got, `"change":true`) != 2 || !strings.Contains(got, "Removes French audio, French subtitle") {
		t.Error(got)
	}
	if got := page("bulk/7/0/eng/eng/u/11.12.99.js"); !strings.Contains(got, `"queued":2`) {
		t.Fatal(got)
	}
	r.work(t)
	for _, path := range []string{one, two} {
		info, err := r.q.tools.Probe(context.Background(), path)
		if err != nil {
			t.Fatal(err)
		}
		var tracks []string
		for _, s := range append(info.Audio(), info.Subtitles()...) {
			tracks = append(tracks, s.Title+"/"+s.Lang)
		}
		if len(info.Audio()) != 1 || len(info.Subtitles()) != 1 || !slices.Contains([]string{"eng"}, info.Subtitles()[0].Lang) {
			t.Errorf("%s: %v", path, tracks)
		}
	}
	// Asked again, nothing is left to do and nothing is rewritten.
	before, err := os.Stat(one)
	if err != nil {
		t.Fatal(err)
	}
	page("bulk/7/0/eng/eng/u/11.js")
	r.work(t)
	if job := r.q.snapshot()[0]; job.State != stateSkipped {
		t.Errorf("%+v", job)
	}
	if now, err := os.Stat(one); err != nil || !now.ModTime().Equal(before.ModTime()) {
		t.Error("the file was rewritten", err)
	}
	// Cancelling takes every waiting one with it.
	page("bulk/7/0/all/none/0/11.12.js")
	page("stopedits-7.js")
	for _, j := range r.q.snapshot() {
		if j.active() {
			t.Errorf("still %s", j.State)
		}
	}
}

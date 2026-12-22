package main

import (
	"context"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/roormonger/holyarrs-Media-Transcoder/internal/ffmpeg"
	"github.com/roormonger/holyarrs-Media-Transcoder/internal/pipeline"
)

// A profile that processes neither stream, with defaults of its own: the
// editor's picture stays and the person's default track wins.
func TestChosenTracksWithProcessingOff(t *testing.T) {
	r := newBlocked(t)
	off := quick()
	off.ID, off.Name, off.CopyVideo, off.CopyAudio, off.DefaultAudio, off.SubDefault = 2, "Tracks only", true, true, "fre", "off"
	if err := r.q.profiles.put(off); err != nil {
		t.Fatal(err)
	}
	if got := r.page(t, "fix/5/9/0/2/"+chosen+".js"); !strings.Contains(got, `"error":""`) {
		t.Fatal(got)
	}
	r.work(t)
	job := r.q.snapshot()[0]
	if job.State != stateDone || len(r.arr.imported) != 1 {
		t.Fatalf("%+v", job)
	}
	info, err := r.q.tools.Probe(context.Background(), r.arr.imported[0]["at"].(string))
	if err != nil {
		t.Fatal(err)
	}
	a, s := info.Audio(), info.Subtitles()
	if info.MainVideo().Codec != "h264" || len(a) != 2 || a[0].Lang != "eng" || !a[0].Default || a[1].Default || len(s) != 1 || !s[0].Forced {
		t.Errorf("video %s, audio %+v, subs %+v", info.MainVideo().Codec, a, s)
	}
}

// "Same as source" keeps an mp4 an mp4 for chosen tracks too.
func TestChosenTracksFollowTheSourceContainer(t *testing.T) {
	r := newRig(t, nil)
	src := filepath.Join(r.folders["downloads"], "Film.mp4")
	write(t, src, "")
	if out, err := exec.Command("ffmpeg", "-y", "-v", "error", "-nostdin", "-f", "lavfi", "-i", "testsrc2=size=320x240:rate=24:duration=2",
		"-f", "lavfi", "-i", "sine=duration=2", "-c:v", "libx264", "-c:a", "aac", "-metadata:s:a:0", "language=eng", src).CombinedOutput(); err != nil {
		t.Skip(string(out))
	}
	p := quick()
	p.Container = "source"
	info, err := r.q.tools.Probe(context.Background(), src)
	if err != nil {
		t.Fatal(err)
	}
	for _, use := range []*Profile{nil, &p} {
		plan, _, err := plannedFix(src, info, use, "a0d")
		if err != nil || plan.Video.Container != "mp4" {
			t.Fatal(plan.Video.Container, err)
		}
	}
}

// The container a profile names is the one written: an MP4 stays an MP4 when
// only its tracks are changed, and a profile can ask for MP4.
func TestTheChosenContainerIsWritten(t *testing.T) {
	r := newRig(t, nil)
	ctx := context.Background()
	mkv := filepath.Join(r.folders["downloads"], "Film.mkv")
	sample(t, mkv, "libx264")
	p := quick()
	p.Container = "mp4"
	config, err := p.config()
	if err != nil {
		t.Fatal(err)
	}
	res, err := pipeline.Process(ctx, r.q.tools, pipeline.Request{Src: mkv, JobDir: filepath.Join(t.TempDir(), "a"), Profile: config})
	if err != nil || filepath.Ext(res.OutName) != ".mp4" || !strings.Contains(res.OutInfo.Container, "mp4") {
		t.Fatal(res.OutName, res.SkipNote, err)
	}
	mp4 := res.TempPath
	info, err := r.q.tools.Probe(ctx, mp4)
	if err != nil {
		t.Fatal(err)
	}
	plan, use, err := plannedFix(mp4, info, nil, "a0d")
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := use.config()
	if err != nil {
		t.Fatal(err)
	}
	res, err = pipeline.Process(ctx, r.q.tools, pipeline.Request{Src: mp4, JobDir: filepath.Join(t.TempDir(), "b"), Profile: cfg,
		Plan: func(*ffmpeg.Info) (pipeline.Plan, error) { return plan, nil }})
	if err != nil || filepath.Ext(res.OutName) != ".mp4" || !strings.Contains(res.OutInfo.Container, "mp4") {
		t.Fatal(res.OutName, res.SkipNote, err)
	}
}

// Season-pack episodes, a title edit and a blocked import share the queue, two
// at a time.
func TestPackEditAndFixRunTogether(t *testing.T) {
	r := newBlocked(t)
	ctx := context.Background()
	episode := filepath.Join(r.folders["folder 1"], "Series", "Season 01", "Series S01E02.mkv")
	foreign(t, episode)
	show := httptest.NewServer(&showArr{library: r.folders["folder 1"]})
	t.Cleanup(show.Close)
	blockedHub := r.q.hub
	r.q.hub = &hub{c: &client{target: show.URL, http: show.Client()}, art: blockedHub.art}
	if got := r.page(t, "tx/7/12/0/a1d:eng.js"); !strings.Contains(got, `"error":""`) {
		t.Fatal(got)
	}
	r.q.hub = blockedHub
	dir := filepath.Join(r.folders["downloads"], "Show.S01.x264-GRP")
	sample(t, filepath.Join(dir, "Show.S01E01.x264-GRP.mkv"), "libx264")
	sample(t, filepath.Join(dir, "Show.S01E02.x264-GRP.mkv"), "libx264")
	pack := ask(9, "downloads", "Show.S01.x264-GRP/Show.S01E01.x264-GRP.mkv", "Show.S01.x264-GRP/Show.S01E02.x264-GRP.mkv")
	r.q.check(ctx, pack)
	if got := r.page(t, "fix/5/9/0/1/"+chosen+".js"); !strings.Contains(got, `"error":""`) {
		t.Fatal(got)
	}
	r.q.rules.setAtOnce(1, 2)
	r.q.set.AtOnce = 2
	running, stop := context.WithCancel(ctx)
	ended := make(chan struct{})
	go func() { r.q.run(running); close(ended) }()
	defer func() { stop(); <-ended }()
	for deadline := time.Now().Add(2 * time.Minute); ; time.Sleep(200 * time.Millisecond) {
		busy := false
		for _, j := range r.q.snapshot() {
			busy = busy || j.active()
		}
		if !busy {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("still busy: %+v", r.q.snapshot())
		}
	}
	for _, j := range r.q.snapshot() {
		if j.State != stateDone {
			t.Errorf("job %d %s: %s %s", j.ID, j.Title, j.State, j.Message)
		}
	}
	if a := r.q.check(ctx, pack); a.Answer != "replace" || len(r.arr.imported) != 1 || len(r.q.snapshot()) != 5 {
		t.Errorf("%+v, %d imports, %d jobs", a, len(r.arr.imported), len(r.q.snapshot()))
	}
}

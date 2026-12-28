package main

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/roormonger/holyarrs-Media-Toolbox/internal/ffmpeg"
	"github.com/roormonger/holyarrs-Media-Toolbox/internal/pipeline"
)

// unlabelled makes a clip with a French track, a track that names no language,
// a subtitle and a cover picture.
func unlabelled(t *testing.T, path string) {
	t.Helper()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("no ffmpeg on this machine")
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	work := t.TempDir()
	cover, subs := filepath.Join(work, "cover.jpg"), filepath.Join(work, "s.srt")
	write(t, subs, "1\n00:00:00,000 --> 00:00:01,000\nhello\n")
	run := func(args ...string) {
		if out, err := exec.Command("ffmpeg", append([]string{"-y", "-v", "error", "-nostdin"}, args...)...).CombinedOutput(); err != nil {
			t.Fatal(string(out))
		}
	}
	run("-f", "lavfi", "-i", "color=red:s=100x150", "-frames:v", "1", cover)
	run("-f", "lavfi", "-i", "testsrc2=size=640x480:rate=24:duration=4", "-f", "lavfi", "-i", "sine=duration=4", "-i", subs,
		"-map", "0", "-map", "1", "-map", "1", "-map", "2", "-c:v", "libx264", "-qp", "8", "-c:a", "aac", "-c:s", "srt",
		"-metadata:s:a:0", "language=fre", "-metadata:s:a:1", "language=zzz",
		"-attach", cover, "-metadata:s:t", "mimetype=image/jpeg", "-metadata:s:t", "filename=cover.jpg", path)
	// Blank out the made-up language, as a file from another tool would leave it.
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	element, void := []byte{0x22, 0xB5, 0x9C, 0x83, 'z', 'z', 'z'}, []byte{0xEC, 0x85, 0, 0, 0, 0, 0}
	if !bytes.Contains(raw, element) {
		t.Fatal("no language element to remove")
	}
	if err := os.WriteFile(path, bytes.ReplaceAll(raw, element, void), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestUnlabelledTracksAndCoversSurvive(t *testing.T) {
	r := newRig(t, nil)
	ctx := context.Background()
	// Only a name that says another language leaves a track with none unknown.
	plain := filepath.Join(r.folders["downloads"], "Film.mkv")
	unlabelled(t, plain)
	if info, err := r.q.tools.Probe(ctx, plain); err != nil || info.Audio()[1].Lang != "eng" || info.Audio()[1].Untagged {
		t.Fatalf("%v: %+v", err, info)
	}
	src := filepath.Join(r.folders["downloads"], "Film.2020.GERMAN.1080p.mkv")
	unlabelled(t, src)
	info, err := r.q.tools.Probe(ctx, src)
	if err != nil {
		t.Fatal(err)
	}
	if a := info.Audio(); a[0].Lang != "fre" || a[0].Untagged || a[1].Lang != "" || !a[1].Untagged {
		t.Fatalf("%+v", a)
	}
	check := func(name string, plan pipeline.Plan, p Profile, want ...string) {
		t.Helper()
		config, err := p.config()
		if err != nil {
			t.Fatal(err)
		}
		dir := t.TempDir()
		res, err := pipeline.Process(ctx, r.q.tools, pipeline.Request{Src: src, JobDir: dir, Profile: config,
			Plan: func(*ffmpeg.Info) (pipeline.Plan, error) { return plan, nil }})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if res.Skipped {
			t.Fatalf("%s: skipped, %s", name, res.SkipNote)
		}
		out, err := r.q.tools.Probe(ctx, res.TempPath)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, s := range out.Audio() {
			got = append(got, s.Lang)
		}
		if len(got) != len(want) {
			t.Fatalf("%s: audio %q", name, got)
		}
		for i := range want {
			if got[i] != want[i] && !(want[i] == "und" && got[i] == "") {
				t.Errorf("%s: audio %q, want %q", name, got, want)
			}
		}
		video, cover := 0, 0
		for _, s := range out.Streams {
			if s.Type == "video" && !s.CoverArt {
				video++
			}
			if s.CoverArt {
				cover++
			}
		}
		if video != 1 || cover != 1 {
			t.Errorf("%s: %d video streams and %d covers: %+v", name, video, cover, out.Streams)
		}
	}
	// Chosen tracks, picture copied: the unlabelled one stays unlabelled, and a
	// picked language is written.
	choose := func(p Profile, transcode bool, spec string) pipeline.Plan {
		t.Helper()
		config, err := p.config()
		if err != nil {
			t.Fatal(err)
		}
		choices, err := pipeline.ParseChoices(spec)
		if err != nil {
			t.Fatal(err)
		}
		plan, err := pipeline.ChosenPlan(info, config, transcode, choices)
		if err != nil {
			t.Fatal(err)
		}
		return plan
	}
	p := quick()
	check("copy", choose(p, false, "a1.a0.s0"), p, "und", "fre")
	check("copy, labelled", choose(p, false, "a1:eng.a0.s0"), p, "eng", "fre")
	check("transcode", choose(p, true, "a1.a0"), p, "und", "fre")
	// The profile's own rules.
	config, err := p.config()
	if err != nil {
		t.Fatal(err)
	}
	config.Audio.Languages.Keep, config.Audio.Languages.KeepAllIfNoMatch = []string{"fre", "und"}, false
	made := pipeline.MakePlan(info, config)
	var want []string
	for _, a := range made.Audio {
		want = append(want, a.Lang)
	}
	check("profile", made, p, want...)
	p.Container = "mp4"
	check("mp4", choose(p, true, "a1.a0"), p, "und", "fre")
}

// A title's edit keeps the original where the trash is listed and emptied, even
// when the Library folder is deeper than the folder given, and its choice of
// tracks is not applied to a file that has changed.
func TestEditUsesTheGrantedTrashAndTheFileItWasShown(t *testing.T) {
	r := newRig(t, nil)
	granted := r.folders["folder 1"]
	library := filepath.Join(granted, "movies")
	src := filepath.Join(library, "Film", "Film.mkv")
	foreign(t, src)
	if err := r.q.addEdit("Film", src, editJob{TitleID: 7, FileID: 1, Root: library, Spec: "a0d"}, nil, &info{TitleID: 7}); err != nil {
		t.Fatal(err)
	}
	r.work(t)
	list := r.q.trashList()
	if len(list) != 1 || list[0].Root != granted || list[0].Original != src {
		t.Fatalf("trash: %+v, job: %+v", list, r.q.snapshot()[0])
	}
	if err := r.q.addEdit("Film", src, editJob{TitleID: 7, FileID: 1, Root: library, Spec: "a0d"}, nil, &info{TitleID: 7}); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(src, time.Now(), time.Now().Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	r.work(t)
	if j := r.q.snapshot()[0]; j.State != stateFailed || !strings.Contains(j.Message, "has changed") {
		t.Errorf("%s: %s", j.State, j.Message)
	}
}

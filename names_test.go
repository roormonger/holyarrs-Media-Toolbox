package main

import (
	"context"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"

	config2 "github.com/roormonger/holyarrs-Media-Transcoder/internal/config"
	"github.com/roormonger/holyarrs-Media-Transcoder/internal/ffmpeg"
	"github.com/roormonger/holyarrs-Media-Transcoder/internal/pipeline"
)

func TestNamesAreTidiedWhenAsked(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("no ffmpeg on this machine")
	}
	r := newRig(t, nil)
	ctx := context.Background()
	work := t.TempDir()
	meta, src := filepath.Join(work, "chapters.txt"), filepath.Join(r.folders["downloads"], "Film.mkv")
	write(t, src, "")
	write(t, meta, ";FFMETADATA1\n[CHAPTER]\nTIMEBASE=1/1000\nSTART=0\nEND=1000\ntitle=Capítulo 01\n[CHAPTER]\nTIMEBASE=1/1000\nSTART=1000\nEND=2000\ntitle=The heist\n")
	if out, err := exec.Command("ffmpeg", "-y", "-v", "error", "-nostdin", "-f", "lavfi", "-i", "testsrc2=size=320x240:rate=24:duration=2",
		"-f", "lavfi", "-i", "sine=duration=2", "-i", meta, "-map", "0", "-map", "1", "-map_chapters", "2", "-c:v", "libx264", "-c:a", "ac3", "-ac", "2",
		"-metadata:s:a:0", "language=eng", "-metadata:s:a:0", "title=Inglés DD 2.0", src).CombinedOutput(); err != nil {
		t.Fatal(string(out))
	}
	ran := 0
	run := func(spec, wantName string, wantChapters ...string) {
		t.Helper()
		ran++
		info, err := r.q.tools.Probe(ctx, src)
		if err != nil {
			t.Fatal(err)
		}
		profile := quick()
		var plan pipeline.Plan
		if spec != "" {
			var use *Profile
			if plan, use, err = plannedFix(src, info, nil, spec); err != nil {
				t.Fatal(err)
			}
			profile = *use
		}
		config, err := profile.config()
		if err != nil {
			t.Fatal(err)
		}
		if spec == "" { // the profile's own rules
			config.Audio.Tracks = []config2.AudioTrack{{Layout: "stereo", Codec: "aac", UseExisting: true}}
			plan = pipeline.MakePlan(info, config)
		}
		res, err := pipeline.Process(ctx, r.q.tools, pipeline.Request{Src: src, JobDir: filepath.Join(work, strconv.Itoa(ran)), Profile: config,
			Plan: func(*ffmpeg.Info) (pipeline.Plan, error) { return plan, nil }})
		if err != nil || res.Skipped {
			t.Fatal(err, res.SkipNote)
		}
		got, err := r.q.tools.Probe(ctx, res.TempPath)
		if err != nil {
			t.Fatal(err)
		}
		if got.Audio()[0].Title != wantName || len(got.Chapters) != 2 || got.Chapters[0] != wantChapters[0] || got.Chapters[1] != wantChapters[1] {
			t.Errorf("name %q, chapters %q", got.Audio()[0].Title, got.Chapters)
		}
	}
	// Off: chapters and names are carried over as they are.
	run("a0", "Inglés DD 2.0", "Capítulo 01", "The heist")
	readSettings(func(k string) string {
		return map[string]string{"HOLYARRS_PLUGIN_SETTING_TRACK_NAMES": "Tidy up", "HOLYARRS_PLUGIN_SETTING_CHAPTER_NAMES": "Tidy up"}[k]
	}).use()
	t.Cleanup(func() { tidying.tracks, tidying.chapters = false, false })
	// A chosen plan keeps the name the editor sent; chapters follow the setting.
	run("a0~VGlkaWVk", "Tidied", "Chapter 1", "The heist")
	// Imports and profile jobs tidy by themselves.
	run("", "English DD 2.0", "Chapter 1", "The heist")
}

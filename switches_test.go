package main

import (
	"context"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// A profile from before subtitles had their own settings behaves as it did.
func TestOlderProfilesShareTheirLanguages(t *testing.T) {
	old := Profile{Encoder: "libx265", Languages: "jpn", OnlyMatching: true, Subtitles: "keep", Verify: "full", Container: "mkv"}
	cfg, err := old.config()
	if err != nil {
		t.Fatal(err)
	}
	s := cfg.Subtitles
	if cfg.Video.Copy || cfg.Audio.Copy || cfg.Audio.DefaultLang != "" || !slices.Equal(s.Languages.Keep, []string{"jpn"}) ||
		s.Languages.KeepAllIfNoMatch || s.Default != "forced" || s.DefaultLang != "eng" {
		t.Fatalf("%+v", cfg)
	}
}

func TestSwitchesAreSaved(t *testing.T) {
	r := newRig(t, nil)
	values := map[string]string{"id": "0", "name": "Clean", "folder": "downloads", "encoder": "libx265", "container": "mkv",
		"process_video": "false", "process_audio": "false", "languages": "eng,jpn", "default_audio": "jpn", "sub_languages": "eng",
		"sub_keep_all": "false", "sub_default": "full", "sub_default_language": "eng", "subtitles": "keep", "verify": "off"}
	r.s.file(context.Background(), pack(t, values))
	all, _ := r.q.profiles.all()
	if len(all) != 2 {
		t.Fatalf("%+v", all)
	}
	p := all[1]
	if !p.CopyVideo || !p.CopyAudio || p.DefaultAudio != "jpn" || p.SubLanguages != "eng" || !p.SubOnlyMatching || p.SubDefault != "full" {
		t.Fatalf("%+v", p)
	}
	_, body := r.s.file(context.Background(), "edit-2.html")
	for _, want := range []string{`name="process_video">`, `name="process_audio">`, `value="jpn"`, `value="full" selected`} {
		if !strings.Contains(string(body), want) {
			t.Errorf("the editor lost %s", want)
		}
	}
	values["id"], values["sub_languages"] = "2", " "
	if _, body = r.s.file(context.Background(), pack(t, values)); !strings.Contains(string(body), "at least one subtitle language") {
		t.Error("an empty subtitle list was saved")
	}
}

// Cleaning up runs through ffmpeg: the video is copied, the unwanted tracks go, and the
// wanted ones start.
func TestCleanupDownload(t *testing.T) {
	r := newRig(t, nil)
	p := quick()
	p.CopyVideo, p.CopyAudio, p.Verify = true, true, "full"
	p.Languages, p.SubLanguages, p.DefaultAudio, p.SubDefault = "eng,jpn", "eng", "jpn", "off"
	if err := r.q.profiles.put(p); err != nil {
		t.Fatal(err)
	}
	dir := r.folders["downloads"]
	tracks(t, filepath.Join(dir, "Film.x264.mkv"))
	in := ask(5, "downloads", "Film.x264.mkv")
	if a := r.q.check(context.Background(), in); a.Answer != "wait" {
		t.Fatalf("%+v %+v", a, r.q.snapshot())
	}
	r.work(t)
	a := r.q.check(context.Background(), in)
	if a.Answer != "replace" {
		t.Fatalf("%+v: %+v", a, r.q.snapshot()[0])
	}
	got, err := r.q.tools.Probe(context.Background(), filepath.Join(dir, a.Path, "Film.x264.mkv"))
	if err != nil {
		t.Fatal(err)
	}
	au, subs := got.Audio(), got.Subtitles()
	if got.MainVideo().Codec != "h264" || len(au) != 2 || au[0].Default || !au[1].Default || au[1].Lang != "jpn" ||
		len(subs) != 1 || subs[0].Default {
		t.Fatalf("%+v", got.Streams)
	}
}

// tracks makes a clip with English, Japanese and French audio and English and French
// subtitles, the English ones being what it starts with.
func tracks(t *testing.T, path string) {
	t.Helper()
	srt := filepath.Join(t.TempDir(), "a.srt")
	write(t, srt, "1\n00:00:00,000 --> 00:00:01,000\nhello\n")
	args := []string{"-y", "-v", "error", "-f", "lavfi", "-i", "testsrc2=size=320x240:rate=24:duration=3",
		"-f", "lavfi", "-i", "sine=duration=3", "-i", srt, "-map", "0:v", "-map", "1:a", "-map", "1:a", "-map", "1:a",
		"-map", "2:s", "-map", "2:s", "-c:v", "libx264", "-preset", "ultrafast", "-c:a", "aac", "-c:s", "srt",
		"-metadata:s:a:0", "language=eng", "-metadata:s:a:1", "language=jpn", "-metadata:s:a:2", "language=fre",
		"-metadata:s:s:0", "language=eng", "-metadata:s:s:1", "language=fre",
		"-disposition:a:0", "default", "-disposition:s:0", "default", path}
	if out, err := exec.Command("ffmpeg", args...).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
}

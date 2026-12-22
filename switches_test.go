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

const line = "1\n00:00:00,000 --> 00:00:01,000\nhello\n"

// cleanupWith is a cleaning profile that does this with the subtitle files.
func cleanupWith(t *testing.T, r *rig, external string) Profile {
	t.Helper()
	p := quick()
	p.CopyVideo, p.CopyAudio, p.Verify, p.Container = true, true, "full", "source"
	p.Languages, p.SubLanguages, p.ExternalSubs = "eng,jpn,fre", "eng", external
	if err := r.q.profiles.put(p); err != nil {
		t.Fatal(err)
	}
	return p
}

// film makes a video that needs nothing but has an English and a French subtitle file.
func film(t *testing.T, dir string) checkJob {
	t.Helper()
	sample(t, filepath.Join(dir, "Film.mkv"), "libx264")
	write(t, filepath.Join(dir, "Film.en.srt"), line)
	write(t, filepath.Join(dir, "Film.fr.srt"), line)
	return ask(6, "downloads", "Film.mkv", "Film.en.srt", "Film.fr.srt")
}

func TestExternalSubtitlesOfADownload(t *testing.T) {
	for _, mode := range []string{"languages", "embed", "none"} {
		r := newRig(t, nil)
		cleanupWith(t, r, mode)
		dir := r.folders["downloads"]
		in := film(t, dir)
		if a := r.q.check(context.Background(), in); a.Answer != "wait" {
			t.Fatalf("%s: %+v %+v", mode, a, r.q.snapshot())
		}
		r.work(t)
		a := r.q.check(context.Background(), in)
		if a.Answer != "replace" {
			t.Fatalf("%s: %+v: %+v", mode, a, r.q.snapshot()[0])
		}
		out := filepath.Join(dir, a.Path)
		if exists(filepath.Join(out, "Film.fr.srt")) || exists(filepath.Join(out, "Film.en.srt")) != (mode == "languages") {
			t.Errorf("%s: wrong files carried over", mode)
		}
		got, err := r.q.tools.Probe(context.Background(), filepath.Join(out, "Film.mkv"))
		if err != nil {
			t.Fatal(err)
		}
		if want := map[string]int{"languages": 0, "embed": 1}[mode]; len(got.Subtitles()) != want {
			t.Errorf("%s: %+v", mode, got.Subtitles())
		}
		if !exists(filepath.Join(dir, "Film.fr.srt")) {
			t.Error("the download was touched")
		}
	}
}

func TestExternalSubtitlesByHand(t *testing.T) {
	r := newRig(t, nil)
	p := cleanupWith(t, r, "languages")
	p.Languages = "eng,jpn"
	dir := r.folders["folder 1"]
	tracks(t, filepath.Join(dir, "Film.mkv"))
	write(t, filepath.Join(dir, "Film.srt"), line)
	write(t, filepath.Join(dir, "Film.en.srt"), line)
	write(t, filepath.Join(dir, "Film.fr.srt"), line)
	p.SubLanguages = "eng,und"

	r.q.addManual(filepath.Join(dir, "Film.mkv"), p, false, r.folders["folder 2"])
	r.work(t)
	out := r.folders["folder 2"]
	for name, want := range map[string]bool{"Film.mkv": true, "Film.srt": true, "Film.en.srt": true, "Film.fr.srt": false} {
		if exists(filepath.Join(out, name)) != want {
			t.Errorf("saved %s: %v, %+v", name, !want, r.q.snapshot()[0])
		}
	}

	r.q.addManual(filepath.Join(dir, "Film.mkv"), p, true, "")
	r.work(t)
	for _, name := range []string{"Film.mkv", "Film.srt", "Film.en.srt", "Film.fr.srt"} {
		if !exists(filepath.Join(dir, name)) {
			t.Errorf("replacing deleted %s", name)
		}
	}
}

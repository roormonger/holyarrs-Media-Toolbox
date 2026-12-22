package pipeline

import (
	"strings"
	"testing"
)

func TestContainerFollowsTheSource(t *testing.T) {
	p := profile()
	p.Video.Container = "source"
	for src, want := range map[string]string{"a.mkv": "mkv", "a.MP4": "mp4", "a.m4v": "mp4", "a.avi": "mkv", "a.ts": "mkv", "a.mov": "mkv"} {
		if got := ForSource(p, src).Video.Container; got != want {
			t.Errorf("%s: %s", src, got)
		}
	}
	p.Video.Container = "mkv"
	if ForSource(p, "a.mp4").Video.Container != "mkv" {
		t.Error("a chosen container is kept")
	}
}

func TestExternalFilesInThePlan(t *testing.T) {
	in := info(h264, audio("ac3", "eng", 6, "5.1"))
	in.Container = "matroska,webm"
	files := []ExternalSub{{Path: "f.en.srt", Ext: "srt", Lang: "eng"}, {Path: "f.fr.srt", Ext: "srt", Lang: "fre"}}
	p := cleanup()
	p.Subtitles.Languages.Keep = []string{"eng", "fre"}
	p.Subtitles.External, p.Subtitles.LeaveOutCounts = "keep", true
	if pl := MakePlanWith(in, p, files); !pl.Skip {
		t.Fatalf("every file is wanted, so nothing changes: %+v", pl)
	}
	p.Subtitles.Languages.Keep = []string{"eng"}
	pl := MakePlanWith(in, p, files)
	if pl.Skip || len(pl.ExtKeep) != 1 || len(pl.ExtDrop) != 1 || pl.ExtDrop[0].Lang != "fre" {
		t.Fatalf("%+v", pl)
	}
	p.Subtitles.External = "none"
	if pl = MakePlanWith(in, p, files); pl.Skip || len(pl.ExtKeep) != 0 || len(pl.ExtSubs) != 0 || len(pl.ExtDrop) != 2 {
		t.Fatalf("%+v", pl)
	}
	p.Subtitles.External = "keep"
	// where the source stays, a file left out changes nothing
	p.Subtitles.LeaveOutCounts = false
	if pl = MakePlanWith(in, p, files); !pl.Skip {
		t.Fatalf("%+v", pl)
	}
	// an embedded file can be the default
	p.Subtitles.External, p.Subtitles.Default, p.Subtitles.DefaultLang = "keep", "full", "eng"
	in.Streams = append(in.Streams, subtitle("fre", false, ""))
	p.Subtitles.External = "embed"
	files[0].Path = "external_test.go" // embedding reads the file to see that it is UTF-8
	pl = MakePlanWith(in, p, files[:1])
	if len(pl.ExtSubs) != 1 || !pl.ExtSubs[0].Default {
		t.Fatalf("%+v", pl)
	}
	args := strings.Join(BuildArgs("in.mkv", "out.mkv", pl, p, Options{Encoder: EncoderNVENC}), " ")
	if !strings.Contains(args, "-disposition:s:1 default") {
		t.Errorf("args: %s", args)
	}
}

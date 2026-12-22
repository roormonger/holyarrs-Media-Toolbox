package pipeline

import (
	"slices"
	"strings"
	"testing"

	"github.com/roormonger/holyarrs-Media-Transcoder/internal/config"
	"github.com/roormonger/holyarrs-Media-Transcoder/internal/ffmpeg"
)

func cleanup() config.Profile {
	p := profile()
	p.Video.Copy, p.Audio.Copy = true, true
	return p
}

func sourceDefault(s ffmpeg.Stream) ffmpeg.Stream { s.Default = true; return s }

func subtitle(lang string, forced bool, title string) ffmpeg.Stream {
	return ffmpeg.Stream{Type: "subtitle", Codec: "subrip", Lang: lang, Forced: forced, Title: title}
}

func startsWith(pl Plan) int {
	for _, a := range pl.Audio {
		if a.Default {
			return a.SrcIndex
		}
	}
	return -1
}

func subDefault(pl Plan) []int {
	var out []int
	for _, s := range pl.Subs {
		if s.Default {
			out = append(out, s.SrcIndex)
		}
	}
	return out
}

func TestCleanupOnly(t *testing.T) {
	dv := h264
	dv.DolbyVision = true
	in := info(dv, audio("truehd", "fre", 8, "7.1"), audio("ac3", "eng", 6, "5.1"), subtitle("fre", false, ""), subtitle("eng", false, ""))
	p := cleanup()
	pl := MakePlan(in, p)
	if pl.Skip || pl.Video.Encode || pl.Video.Codec != "h264" || len(pl.Audio) != 1 || pl.Audio[0].Mode != AudioCopy || len(pl.Subs) != 1 {
		t.Fatalf("%+v", pl)
	}
	args := strings.Join(BuildArgs("in.mkv", "out.mkv", pl, p, Options{Encoder: EncoderNVENC}), " ")
	if !strings.Contains(args, "-c:v copy") || !strings.Contains(args, "-c:a:0 copy") || strings.Contains(args, "cuda") {
		t.Errorf("args: %s", args)
	}
	if name := OutputName("/d/Film.x264-GRP.mkv", p.Video); name != "Film.x264-GRP.mkv" {
		t.Errorf("a copied video keeps its name: %s", name)
	}
	// an mp4 that cannot hold the only audio is left alone, not made silent
	p.Video.Container = "mp4"
	if pl = MakePlan(info(h264, audio("truehd", "eng", 8, "7.1")), p); !pl.Skip || pl.SkipReason != SkipMP4Audio {
		t.Errorf("%+v", pl)
	}
}

func TestDefaultAudioLanguage(t *testing.T) {
	commentary := audio("ac3", "jpn", 8, "7.1")
	commentary.Title = "Commentary"
	in := info(h264, sourceDefault(audio("ac3", "eng", 6, "5.1")), audio("aac", "jpn", 2, "stereo"), audio("flac", "jpn", 6, "5.1"), commentary)
	p := cleanup()
	p.Audio.Languages.Keep = []string{"eng", "jpn"}
	if pl := MakePlan(in, p); startsWith(pl) != 1 {
		t.Errorf("not chosen leaves the source's: %+v", pl.Audio)
	}
	p.Audio.DefaultLang = "jpn"
	if pl := MakePlan(in, p); startsWith(pl) != 3 {
		t.Errorf("the most channels, not the commentary: %+v", pl.Audio)
	}
	p.Audio.DefaultLang = "ger"
	if pl := MakePlan(in, p); startsWith(pl) != 1 {
		t.Errorf("a missing language falls back to the keep list: %+v", pl.Audio)
	}
	// with processing on, the marked track of the language starts
	p.Audio.Copy, p.Audio.KeepOthers, p.Audio.DefaultLang = false, false, "jpn"
	pl := MakePlan(in, p)
	for _, a := range pl.Audio {
		if a.Default && a.Lang != "jpn" {
			t.Errorf("%+v", pl.Audio)
		}
	}
}

func TestDefaultSubtitle(t *testing.T) {
	in := info(h264, audio("ac3", "eng", 6, "5.1"), subtitle("eng", false, "SDH"), subtitle("eng", false, ""), subtitle("eng", true, ""), subtitle("jpn", false, ""))
	p := cleanup()
	p.Subtitles.Languages.Keep = []string{"eng", "jpn"}
	for _, c := range []struct {
		def, lang string
		want      []int
	}{{"off", "eng", nil}, {"forced", "eng", []int{4}}, {"full", "eng", []int{3}}, {"full", "jpn", []int{5}}, {"full", "ger", nil}} {
		p.Subtitles.Default, p.Subtitles.DefaultLang = c.def, c.lang
		if got := subDefault(MakePlan(in, p)); !slices.Equal(got, c.want) {
			t.Errorf("%s %s: %v", c.def, c.lang, got)
		}
	}
}

// A file that only needs other tracks to start is not "nothing to do".
func TestDefaultOnlyChange(t *testing.T) {
	in := info(h264, sourceDefault(audio("ac3", "eng", 6, "5.1")), audio("ac3", "jpn", 6, "5.1"))
	in.Container = "matroska,webm"
	p := cleanup()
	p.Audio.Languages.Keep = []string{"eng", "jpn"}
	if pl := MakePlan(in, p); !pl.Skip {
		t.Fatalf("nothing to change: %+v", pl)
	}
	p.Audio.DefaultLang = "jpn"
	if pl := MakePlan(in, p); pl.Skip || startsWith(pl) != 2 {
		t.Fatalf("%+v", pl)
	}
	// a single track with no flag starts anyway
	one := info(h264, audio("ac3", "eng", 6, "5.1"))
	one.Container = "matroska,webm"
	if pl := MakePlan(one, p); !pl.Skip {
		t.Errorf("%+v", pl)
	}
}

func TestSeparateLanguageLists(t *testing.T) {
	in := info(h264, audio("ac3", "eng", 6, "5.1"), audio("ac3", "jpn", 6, "5.1"), subtitle("eng", false, ""), subtitle("jpn", false, ""))
	p := cleanup()
	p.Audio.Languages.Keep, p.Subtitles.Languages.Keep = []string{"jpn"}, []string{"eng"}
	pl := MakePlan(in, p)
	if len(pl.Audio) != 1 || pl.Audio[0].Lang != "jpn" || len(pl.Subs) != 1 || pl.Subs[0].Lang != "eng" {
		t.Fatalf("%+v", pl)
	}
}

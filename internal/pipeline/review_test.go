package pipeline

import (
	"testing"

	"github.com/roormonger/holyarrs-Media-Toolbox/internal/config"
	"github.com/roormonger/holyarrs-Media-Toolbox/internal/ffmpeg"
)

func TestAFilmKeepsItsOwnSound(t *testing.T) {
	commentary := func(lang string, ch int, layout string) ffmpeg.Stream {
		s := audio("ac3", lang, ch, layout)
		s.Title = "Commentary"
		return s
	}

	// A Japanese film with an English commentary.
	p := profile()
	p.Audio.Languages.Keep = []string{"eng"}
	p.Audio.Languages.KeepAllIfNoMatch = true
	pl := MakePlan(info(h264, audio("ac3", "jpn", 6, "5.1"), commentary("eng", 2, "stereo")), p)
	film := false
	for _, a := range pl.Audio {
		film = film || a.SrcIndex == 1
		if a.Default && a.SrcIndex != 1 {
			t.Errorf("the commentary is the default: %+v", pl.Audio)
		}
	}
	if !film {
		t.Errorf("the Japanese track is gone: %+v", pl.Audio)
	}

	// A Japanese film with an English audio description, marked either way.
	for _, mark := range []func(*ffmpeg.Stream){
		func(s *ffmpeg.Stream) { s.Flags = []string{"visual_impaired"} },
		func(s *ffmpeg.Stream) { s.Title = "English Audio Description" },
	} {
		described := audio("ac3", "eng", 2, "stereo")
		mark(&described)
		p = profile()
		p.Audio.Languages.Keep = []string{"eng"}
		p.Audio.Languages.KeepAllIfNoMatch = true
		pl = MakePlan(info(h264, audio("ac3", "jpn", 6, "5.1"), described), p)
		film = false
		for _, a := range pl.Audio {
			film = film || a.SrcIndex == 1
			if a.Default && a.SrcIndex != 1 {
				t.Errorf("the description is the default: %+v", pl.Audio)
			}
		}
		if !film {
			t.Errorf("the Japanese track is gone: %+v", pl.Audio)
		}
	}

	// A stereo film and a profile that only asks for 5.1.
	p = profile()
	p.Audio.KeepOthers = false
	p.Audio.Tracks = []config.AudioTrack{{Layout: "5.1", Codec: "ac3", UseExisting: true, Downmix: "plain"}}
	pl = MakePlan(info(h264, audio("aac", "eng", 2, "stereo")), p)
	if !pl.Skip || pl.SkipReason != SkipSilent {
		t.Errorf("came out without sound: %+v", pl)
	}

	// The list says fra, the file says fre.
	p = profile()
	p.Audio.Languages.Keep = []string{"fra", "eng"}
	pl = MakePlan(info(h264, audio("ac3", "fre", 6, "5.1"), audio("ac3", "eng", 6, "5.1")), p)
	kept := map[int]bool{}
	for _, a := range pl.Audio {
		kept[a.SrcIndex] = true
	}
	if !kept[1] || !kept[2] {
		t.Errorf("a language is gone: %+v", pl.Audio)
	}
}

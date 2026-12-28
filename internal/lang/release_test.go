package lang

import "testing"

func TestNamedForeign(t *testing.T) {
	for path, want := range map[string]bool{
		"/d/Goliath.S03.1080p.AMZN.WEB-DL.DDP5.1.H.264-NTb/Goliath.S03E01.The.Subsidence.Adventure.1080p.AMZN.WEB-DL.DDP5.1.H.264-NTb.mkv": false,
		"/d/The.French.Dispatch.2021.1080p.BluRay.x264-GRP.mkv":                                                                            false,
		"/d/The Italian Job (1969).mkv":                 false,
		"/d/Film.mkv":                                   false,
		"/d/Film.2020.GERMAN.DL.1080p.WEB.x264-GRP.mkv": true,
		"/d/Film.2020.1080p.MULTi.WEB.H265-GRP.mkv":     true,
		"/d/Film.2020.ITA.ENG.1080p.WEB.x264-GRP.mkv":   false,
		"/d/Show.S01.ITA.1080p.WEB-DL/Show.S01E01.mkv":  true,
		"/d/Film.1080p.FRENCH.mkv":                      true,
	} {
		if got := NamedForeign(path); got != want {
			t.Errorf("%s: %v", path, got)
		}
	}
}

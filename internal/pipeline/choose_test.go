package pipeline

import (
	"testing"

	"github.com/roormonger/holyarrs-Media-Transcoder/internal/config"
	"github.com/roormonger/holyarrs-Media-Transcoder/internal/ffmpeg"
)

func TestParseChoices(t *testing.T) {
	got, err := ParseChoices("a1d:eng.a0~.s2f")
	if err != nil || len(got) != 3 || !got[0].Default || got[0].Language != "eng" || got[1].Name == nil || *got[1].Name != "" || got[2].Audio || !got[2].Forced {
		t.Fatalf("%+v %v", got, err)
	}
	for _, bad := range []string{"", "v0", "a0.a0", "a0:english", "a0~!!", "a0~AAo"} {
		if _, err := ParseChoices(bad); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
}

func TestChosenPlanRefusesWhatMP4CannotHold(t *testing.T) {
	info := &ffmpeg.Info{Streams: []ffmpeg.Stream{
		{Index: 0, Type: "video", Codec: "h264"},
		{Index: 1, Type: "audio", Codec: "truehd"},
		{Index: 2, Type: "audio", Codec: "aac"},
		{Index: 3, Type: "subtitle", Codec: "hdmv_pgs_subtitle"},
	}}
	p := config.DefaultProfile()
	p.Video.Container = "mp4"
	for _, spec := range []string{"a0", "a1.s0", "a2", "s0"} {
		choices, _ := ParseChoices(spec)
		if _, err := ChosenPlan(info, p, false, choices); err == nil {
			t.Errorf("%q was accepted", spec)
		}
	}
	choices, _ := ParseChoices("a1d")
	plan, err := ChosenPlan(info, p, false, choices)
	if err != nil || plan.Video.Encode || plan.Video.Codec != "h264" || len(plan.Audio) != 1 || plan.Audio[0].SrcIndex != 2 {
		t.Fatalf("%+v %v", plan, err)
	}
}

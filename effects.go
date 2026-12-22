package main

// What a profile would mean for a file whose tracks a person ticks by hand, so
// the page can say where the two disagree before anything starts.

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/roormonger/holyarrs-Media-Transcoder/internal/ffmpeg"
	"github.com/roormonger/holyarrs-Media-Transcoder/internal/lang"
	"github.com/roormonger/holyarrs-Media-Transcoder/internal/pipeline"
)

// effect is one profile's say on one file. Tracks are named as the page names
// them: a0, s1.
type effect struct {
	Name string `json:"name"`
	// MP4 is the tracks the profile's kind of file cannot hold.
	MP4 []string `json:"mp4,omitempty"`
	// Rules says Keeps and Adds are known: what the profile's own track
	// choices would make of the file, which ticking by hand does not use.
	Rules bool     `json:"rules"`
	Keeps []string `json:"keeps"`
	Adds  []string `json:"adds,omitempty"`
	// Picture says the profile leaves the picture as it is.
	Picture string `json:"picture,omitempty"`
}

// effects is every profile's effect on the file at src, by profile id, as the
// page's script reads it.
func (s *site) effects(src string, info *ffmpeg.Info) string {
	out := map[int]effect{}
	list, _ := s.q.profiles.all()
	sel := map[int]string{} // the source's stream index to the page's name
	for i, a := range info.Audio() {
		sel[a.Index] = fmt.Sprintf("a%d", i)
	}
	for i, sub := range info.Subtitles() {
		sel[sub.Index] = fmt.Sprintf("s%d", i)
	}
	for _, p := range list {
		cfg, err := p.config()
		if err != nil {
			continue
		}
		cfg = pipeline.ForSource(cfg, src)
		e := effect{Name: p.Name, Keeps: []string{}}
		if cfg.Video.Container == "mp4" {
			for _, t := range slices.Concat(info.Audio(), info.Subtitles()) {
				if !pipeline.MP4Holds(t) {
					e.MP4 = append(e.MP4, sel[t.Index])
				}
			}
		}
		if plan := pipeline.MakePlan(info, cfg); plan.Skip && plan.SkipReason != pipeline.SkipNothingToDo {
			e.Picture = pipeline.SkipText(plan.SkipReason)
		}
		// The track choices alone, whatever happens to the picture.
		cfg.Video.Copy = true
		plan := pipeline.MakePlan(info, cfg)
		if !plan.Skip || plan.SkipReason == pipeline.SkipNothingToDo {
			e.Rules = true
			for _, a := range plan.Audio {
				if a.Mode == pipeline.AudioCopy {
					e.Keeps = append(e.Keeps, sel[a.SrcIndex])
					continue
				}
				name := "unlabelled"
				if a.Lang != "" && a.Lang != "und" {
					name = lang.LanguageName(a.Lang)
				}
				e.Adds = append(e.Adds, strings.Join([]string{name, a.OutLayout, strings.ToUpper(a.OutCodec)}, " "))
			}
			for _, sub := range plan.Subs {
				e.Keeps = append(e.Keeps, sel[sub.SrcIndex])
			}
		}
		out[p.ID] = e
	}
	b, err := json.Marshal(out)
	if err != nil {
		return "{}"
	}
	return string(b)
}

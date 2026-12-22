package pipeline

import (
	"github.com/roormonger/holyarrs-Media-Transcoder/internal/config"
	"github.com/roormonger/holyarrs-Media-Transcoder/internal/ffmpeg"
	names "github.com/roormonger/holyarrs-Media-Transcoder/internal/lang"
)

// Rename is a chapter's new name, by its place in the file.
type Rename struct {
	N    int    `json:"n"`
	Name string `json:"name"`
}

// NameOf is what a track's tidy name is built from.
func NameOf(s ffmpeg.Stream) names.Track {
	t := names.Track{Subtitle: s.Type == "subtitle", Name: s.Title, Codec: s.Codec, Profile: s.Profile,
		Channels: s.Channels, Forced: s.Forced, Commentary: s.Comment}
	for _, f := range s.Flags {
		t.HearingImpaired = t.HearingImpaired || f == "hearing_impaired"
	}
	return t
}

// tidyChapters are the chapters to rename.
func tidyChapters(info *ffmpeg.Info, p config.Profile) []Rename {
	if !p.Tidy.ChapterNames || p.Tidy.DropChapters {
		return nil
	}
	var out []Rename
	for i, name := range info.Chapters {
		if tidy, ok := names.TidyChapter(name); ok && tidy != name {
			out = append(out, Rename{i, tidy})
		}
	}
	return out
}

// tidyTracks names the copied tracks of a plan made by rules. It says whether
// any name changes.
func tidyTracks(info *ffmpeg.Info, p config.Profile, plan *Plan) bool {
	if !p.Tidy.TrackNames {
		return false
	}
	changed := false
	name := func(index int, language string) *string {
		for _, s := range info.Streams {
			if s.Index != index {
				continue
			}
			if tidy, ok := names.TidyName(NameOf(s), language, true); ok && tidy != s.Title {
				changed = true
				return &tidy
			}
		}
		return nil
	}
	for i := range plan.Audio {
		if a := &plan.Audio[i]; a.Mode == AudioCopy {
			a.SetTitle = name(a.SrcIndex, a.Lang)
		}
	}
	for i := range plan.Subs {
		plan.Subs[i].SetTitle = name(plan.Subs[i].SrcIndex, plan.Subs[i].Lang)
	}
	return changed
}

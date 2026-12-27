package pipeline

import (
	"encoding/base64"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/roormonger/holyarrs-Media-Toolbox/internal/config"
	"github.com/roormonger/holyarrs-Media-Toolbox/internal/ffmpeg"
)

// Choice is one audio or subtitle track a person keeps.
type Choice struct {
	Audio    bool
	N        int // position among the source's tracks of its type, from 0
	Default  bool
	Forced   bool
	Language string  // three-letter code to write, "" keeps what there is
	Name     *string // nil keeps the name, "" removes it
}

var choiceItem = regexp.MustCompile(`^([as])(\d{1,3})([df]*)(?::([a-z]{3}))?(~[A-Za-z0-9_-]{0,400})?$`)

// ParseChoices reads the page's compact form, such as "a1d:eng.a0.s2f": the
// tracks to keep, in order, by type and position, each with d (default) and f
// (forced), then an optional new language and an optional new name after ~, in
// URL-safe base64. Adapted from Media Tidy's rules.Explicit.
func ParseChoices(spec string) ([]Choice, error) {
	var out []Choice
	seen := map[string]bool{}
	for _, item := range strings.Split(spec, ".") {
		m := choiceItem.FindStringSubmatch(item)
		if m == nil {
			return nil, fmt.Errorf("bad track %q", item)
		}
		n, _ := strconv.Atoi(m[2])
		if key := m[1] + strconv.Itoa(n); seen[key] {
			return nil, fmt.Errorf("track %s is named twice", key)
		} else {
			seen[key] = true
		}
		c := Choice{Audio: m[1] == "a", N: n, Default: strings.Contains(m[3], "d"), Forced: strings.Contains(m[3], "f"), Language: m[4]}
		if m[5] != "" {
			b, err := base64.RawURLEncoding.DecodeString(m[5][1:])
			name := strings.TrimSpace(string(b))
			if err != nil || !utf8.ValidString(name) || utf8.RuneCountInString(name) > 120 || strings.ContainsFunc(name, unicode.IsControl) {
				return nil, errors.New("a track name is too long or has odd characters")
			}
			c.Name = &name
		}
		out = append(out, c)
	}
	return out, nil
}

// ChosenPlan is the plan for tracks a person picked. With transcode the picture
// follows profile p; without it the picture is copied and the file keeps its
// kind (container "mkv" or "mp4"). Audio and subtitles are always copied as
// they are, in the order chosen: the profile's track rules are not used.
func ChosenPlan(info *ffmpeg.Info, p config.Profile, transcode bool, choices []Choice) (Plan, error) {
	v := info.MainVideo()
	if v == nil {
		return Plan{}, errors.New("the file has no video")
	}
	plan := Plan{Video: VideoPlan{SrcIndex: v.Index, Untagged: v.Untagged, Codec: v.Codec, Container: p.Video.Container}}
	if transcode {
		rules := p
		rules.Audio.Copy = false // or an mp4 profile could skip the file for tracks not kept here
		rules.Audio.KeepOthers, rules.Audio.Languages.KeepAllIfNoMatch = true, true
		made := MakePlan(info, rules)
		if made.Skip {
			plan.Notes = append(plan.Notes, "the profile leaves this picture as it is: "+SkipText(made.SkipReason))
		} else {
			plan.Video, plan.Notes = made.Video, made.Notes
			if !plan.Video.Encode {
				plan.Video.Codec = v.Codec
			}
		}
	}
	plan.Explicit = true
	// Track names are the person's to choose here; chapters follow the setting.
	plan.Chapters = tidyChapters(info, p)
	mp4 := plan.Video.Container == "mp4"
	audio, subs := info.Audio(), info.Subtitles()
	// The dropped-track notes of the profile's rules do not apply here.
	plan.Notes = slices.DeleteFunc(plan.Notes, func(n string) bool { return strings.Contains(n, "track") })
	for _, c := range choices {
		list, kind := subs, "subtitle"
		if c.Audio {
			list, kind = audio, "audio"
		}
		if c.N >= len(list) {
			return Plan{}, fmt.Errorf("the file has no %s track %d", kind, c.N+1)
		}
		s := list[c.N]
		language := c.Language
		if language == "" {
			language = s.Lang
		}
		if s.Untagged && c.Language == "" {
			language = "und" // or ffmpeg would write its own guess, English
		}
		if c.Audio {
			if mp4 && !mp4Audio(s.Codec) {
				return Plan{}, fmt.Errorf("MP4 cannot hold the %s audio track; remove it, or choose a profile that makes MKV", s.Codec)
			}
			plan.Audio = append(plan.Audio, AudioOut{SrcIndex: s.Index, Mode: AudioCopy, Lang: language, Title: s.Title, SetTitle: c.Name, Default: c.Default,
				Flags: s.Flags, Channels: s.Channels, Layout: s.Layout, Codec: s.Codec})
			continue
		}
		out := SubOut{SrcIndex: s.Index, Lang: language, SetTitle: c.Name, Default: c.Default, Forced: c.Forced, Flags: s.Flags}
		switch {
		case mp4 && imageSub(s.Codec):
			return Plan{}, fmt.Errorf("MP4 cannot hold the picture subtitle (%s); remove it, or choose a profile that makes MKV", s.Codec)
		case mp4 && s.Codec != "mov_text":
			out.Convert = "mov_text"
		case !mp4 && s.Codec == "mov_text":
			out.Convert = "srt"
		}
		plan.Subs = append(plan.Subs, out)
	}
	if len(plan.Audio) == 0 {
		return Plan{}, errors.New("keep at least one audio track")
	}
	if !mp4 { // fonts and cover pictures stay with their subtitles
		for _, s := range info.Streams {
			if s.Type == "attachment" {
				plan.Attach = append(plan.Attach, s.Index)
			}
		}
	}
	plan.Covers, _ = covers(info, mp4)
	return plan, nil
}

// MP4Holds says whether an MP4 file can take this audio or subtitle track.
// Text subtitles are converted; picture ones have nowhere to go.
func MP4Holds(s ffmpeg.Stream) bool {
	if s.Type == "audio" {
		return mp4Audio(s.Codec)
	}
	return !imageSub(s.Codec)
}

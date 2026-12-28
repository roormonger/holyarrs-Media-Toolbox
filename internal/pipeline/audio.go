package pipeline

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/roormonger/holyarrs-Media-Toolbox/internal/config"
	"github.com/roormonger/holyarrs-Media-Toolbox/internal/ffmpeg"
	names "github.com/roormonger/holyarrs-Media-Toolbox/internal/lang"
)

// Audio modes of an output track.
const (
	AudioCopy   = "copy"
	AudioEncode = "encode"
)

var languageNames = map[string]string{
	"eng": "English", "fre": "French", "fra": "French", "ger": "German", "deu": "German", "spa": "Spanish",
	"ita": "Italian", "por": "Portuguese", "rus": "Russian", "jpn": "Japanese", "kor": "Korean",
	"chi": "Chinese", "zho": "Chinese", "dut": "Dutch", "nld": "Dutch", "swe": "Swedish", "nor": "Norwegian",
	"dan": "Danish", "fin": "Finnish", "pol": "Polish", "tur": "Turkish", "ara": "Arabic", "hin": "Hindi",
	"heb": "Hebrew", "cze": "Czech", "ces": "Czech", "hun": "Hungarian", "gre": "Greek", "ell": "Greek",
	"tha": "Thai", "vie": "Vietnamese", "und": "Unknown",
}

// languageName is the English name of an ISO 639-2 code, or the code in capitals.
func languageName(code string) string {
	if n, ok := languageNames[code]; ok {
		return n
	}
	return strings.ToUpper(code)
}

// outCodecName is how the layouts and codecs of the profile appear in the output file.
func outCodecLabel(codec string) string {
	switch codec {
	case "ac3":
		return "AC3"
	case "eac3":
		return "E-AC3"
	case "opus":
		return "Opus"
	}
	return "AAC"
}

// defaultBitrate is the bitrate (kbps) used when a track says "automatic".
func defaultBitrate(codec, layout string) int {
	switch codec {
	case "ac3":
		return map[string]int{"mono": 96, "stereo": 192, "5.1": 448}[layout]
	case "eac3":
		return map[string]int{"mono": 96, "stereo": 192, "5.1": 640}[layout]
	case "opus":
		return map[string]int{"mono": 64, "stereo": 128, "5.1": 384, "7.1": 512}[layout]
	}
	return map[string]int{"mono": 96, "stereo": 192, "5.1": 384, "7.1": 512}[layout]
}

// bestTrack picks the best of several candidates: lossless first, then the higher
// bitrate, then the default track, then the earlier one.
func bestTrack(c []ffmpeg.Stream) ffmpeg.Stream {
	sort.SliceStable(c, func(i, j int) bool {
		a, b := c[i], c[j]
		switch {
		case lossless(a) != lossless(b):
			return lossless(a)
		case a.BitRate != b.BitRate:
			return a.BitRate > b.BitRate
		case a.Default != b.Default:
			return a.Default
		}
		return a.Index < b.Index
	})
	return c[0]
}

// pickSource finds the source track for a wanted channel count: one with exactly that
// many channels, else the nearest one with more (to be downmixed). ok is false when the
// source has nothing at or above it.
func pickSource(tracks []ffmpeg.Stream, want int) (src ffmpeg.Stream, exact, ok bool) {
	if main := slices.DeleteFunc(slices.Clone(tracks), func(s ffmpeg.Stream) bool {
		return isAside(s)
	}); len(main) > 0 {
		tracks = main
	}
	var same []ffmpeg.Stream
	nearest := 0
	for _, s := range tracks {
		switch {
		case s.Channels == want:
			same = append(same, s)
		case s.Channels > want && (nearest == 0 || s.Channels < nearest):
			nearest = s.Channels
		}
	}
	if len(same) > 0 {
		return bestTrack(same), true, true
	}
	if nearest == 0 {
		return ffmpeg.Stream{}, false, false
	}
	var up []ffmpeg.Stream
	for _, s := range tracks {
		if s.Channels == nearest {
			up = append(up, s)
		}
	}
	return bestTrack(up), false, true
}

// mp4Audio reports whether an audio codec can be copied into an mp4 file.
func mp4Audio(codec string) bool {
	switch codec {
	case "aac", "ac3", "eac3", "mp3", "opus", "flac", "alac":
		return true
	}
	return false
}

// languageGroups splits the kept tracks by language, in the order the profile lists the
// languages. Untagged ("und") tracks form a group only when nothing tagged is left, so a
// stray untagged track does not get a full set of outputs of its own.
func languageGroups(kept []ffmpeg.Stream, order []string) [][]ffmpeg.Stream {
	byLang := map[string][]ffmpeg.Stream{}
	var seen []string
	for _, s := range kept {
		l := lang(s)
		if _, ok := byLang[l]; !ok {
			seen = append(seen, l)
		}
		byLang[l] = append(byLang[l], s)
	}
	var langs []string
	done := map[string]bool{}
	for _, l := range order {
		for _, have := range seen {
			if have != "und" && !done[have] && names.SameLanguage(have, l) {
				langs = append(langs, have)
				done[have] = true
			}
		}
	}
	for _, l := range seen { // languages kept only because nothing matched the list
		if l != "und" && !done[l] {
			langs = append(langs, l)
			done[l] = true
		}
	}
	if len(langs) == 0 {
		if _, ok := byLang["und"]; ok {
			langs = []string{"und"}
		}
	}
	extra := func(l string) int { // 1 for a language that only has a commentary: it comes last
		if slices.ContainsFunc(byLang[l], func(s ffmpeg.Stream) bool { return !isAside(s) }) {
			return 0
		}
		return 1
	}
	slices.SortStableFunc(langs, func(a, b string) int { return extra(a) - extra(b) })
	out := make([][]ffmpeg.Stream, 0, len(langs))
	for _, l := range langs {
		out = append(out, byLang[l])
	}
	return out
}

func expandTitle(tpl, language, layout, codec string) string {
	if tpl == "" {
		label := layout
		if layout == "stereo" || layout == "mono" {
			label = strings.ToUpper(layout[:1]) + layout[1:]
		}
		tpl = "{language} " + label + " (" + outCodecLabel(codec) + ")"
	}
	return strings.ReplaceAll(tpl, "{language}", language)
}

// planAudio builds the output audio tracks: for each kept language, each wanted track of
// the profile in list order, then (optionally) the source tracks no entry replaced.
func planAudio(kept []ffmpeg.Stream, p config.Profile, notes *[]string) []AudioOut {
	var out []AudioOut
	var wantDefault []bool
	consumed := map[int]bool{}
	copied := map[int]bool{}
	mp4 := p.Video.Container == "mp4"

	groups := languageGroups(kept, p.Audio.Languages.Keep)
	if p.Audio.Copy {
		groups = nil // nothing is converted or added
	}
	// An unlabelled track with no group of its own may be the main audio, so it
	// is never dropped: it is copied, or converted where MP4 cannot hold it.
	loose := map[int]bool{}
	if len(groups) > 0 && lang(groups[0][0]) != "und" {
		var und []ffmpeg.Stream
		convert := false
		for _, s := range kept {
			if lang(s) == "und" {
				und = append(und, s)
				loose[s.Index] = true
				convert = convert || mp4 && !mp4Audio(s.Codec)
			}
		}
		if convert {
			groups = append(groups, und)
		}
	}
	for _, group := range groups {
		for _, t := range p.Audio.Tracks {
			want := config.Channels(t.Layout)
			src, exact, ok := pickSource(group, want)
			l := lang(src)
			if !ok {
				*notes = append(*notes, fmt.Sprintf("no %s %s track: the source has nothing with that many channels or more", languageName(l), t.Layout))
				continue
			}
			au := AudioOut{SrcIndex: src.Index, Lang: l, Layout: src.Layout, Channels: src.Channels, Codec: src.Codec}
			if exact {
				consumed[src.Index] = true
			}
			if exact && t.UseExisting && (!mp4 || mp4Audio(src.Codec)) {
				if copied[src.Index] {
					continue
				}
				copied[src.Index] = true
				au.Mode = AudioCopy
			} else {
				au.Mode = AudioEncode
				au.OutLayout, au.OutChannels, au.OutCodec = t.Layout, want, t.Codec
				au.BitrateK = t.BitrateK
				if au.BitrateK == 0 {
					au.BitrateK = defaultBitrate(t.Codec, t.Layout)
				}
				au.Downmix, au.Normalize = t.Downmix, t.Normalize
				au.Title = expandTitle(t.Title, languageName(l), t.Layout, t.Codec)
			}
			out = append(out, au)
			wantDefault = append(wantDefault, t.Default)
		}
	}
	if p.Audio.KeepOthers || p.Audio.Copy || len(loose) > 0 {
		for _, s := range kept {
			if consumed[s.Index] || !(p.Audio.KeepOthers || p.Audio.Copy || loose[s.Index]) {
				continue
			}
			if mp4 && !mp4Audio(s.Codec) {
				*notes = append(*notes, fmt.Sprintf("%s %s track %d cannot go into an mp4 file and was dropped", languageName(lang(s)), s.Codec, s.Index))
				continue
			}
			out = append(out, AudioOut{SrcIndex: s.Index, Mode: AudioCopy, Lang: lang(s), Layout: s.Layout, Channels: s.Channels, Codec: s.Codec})
			wantDefault = append(wantDefault, false)
		}
	}
	if len(out) > 0 {
		out[defaultAudio(out, wantDefault, kept, p.Audio)].Default = true
	}
	return out
}

// defaultAudio picks the track players start with. The default language says which language;
// within it, the track list's mark decides, or for copied audio the source's own default and
// then the track with the most channels.
func defaultAudio(out []AudioOut, wantDefault []bool, src []ffmpeg.Stream, p config.Audio) int {
	in := func(l string) []int {
		var at []int
		for i, a := range out {
			if l == "" || names.SameLanguage(a.Lang, l) {
				at = append(at, i)
			}
		}
		return at
	}
	choices := in(p.DefaultLang)
	// A language the file lacks falls back to the first one of the keep list that it has.
	for i := 0; len(choices) == 0 && i < len(p.Languages.Keep); i++ {
		choices = in(p.Languages.Keep[i])
	}
	if len(choices) == 0 {
		choices = in("")
	}
	if !p.Copy {
		// A commentary is not what players should start with while a track that
		// is not one is there.
		original := map[int]ffmpeg.Stream{}
		for _, s := range src {
			original[s.Index] = s
		}
		commentary := func(i int) bool { return isAside(original[out[i].SrcIndex]) }
		for _, among := range [][]int{choices, in("und"), in("")} {
			if film := slices.DeleteFunc(slices.Clone(among), commentary); len(film) > 0 {
				choices = film
				break
			}
		}
		for _, i := range choices {
			if wantDefault[i] {
				return i
			}
		}
		return choices[0]
	}
	source := map[int]ffmpeg.Stream{}
	for _, s := range src {
		source[s.Index] = s
	}
	for _, i := range choices {
		if s := source[out[i].SrcIndex]; s.Default && (p.DefaultLang == "" || !isCommentary(s)) {
			return i
		}
	}
	best := -1
	for _, i := range choices {
		if p.DefaultLang != "" && !isCommentary(source[out[i].SrcIndex]) && (best < 0 || out[i].Channels > out[best].Channels) {
			best = i
		}
	}
	if best < 0 {
		return choices[0]
	}
	return best
}

// audioUnchanged reports whether the output audio is exactly the source audio.
func audioUnchanged(out []AudioOut, all []ffmpeg.Stream) bool {
	if len(out) != len(all) {
		return false
	}
	for i, a := range out {
		if a.Mode != AudioCopy || a.SrcIndex != all[i].Index {
			return false
		}
	}
	return true
}

// describeAudio is one line of the plan for an output audio track.
func describeAudio(a AudioOut) string {
	if a.Mode == AudioCopy {
		return fmt.Sprintf("audio: keep %s %d-channel %s", a.Lang, a.Channels, a.Codec)
	}
	how := "from the"
	if a.Channels == a.OutChannels {
		how = "re-encoded from the"
	}
	return fmt.Sprintf("audio: %s %s %s %d kbps, %s %d-channel %s track", a.Lang, a.OutLayout, outCodecLabel(a.OutCodec), a.BitrateK, how, a.Channels, a.Codec)
}

// isAside says whether a track is not the film's own sound: a commentary or an
// audio description, which some files mark only in the title.
func isAside(s ffmpeg.Stream) bool {
	title := strings.ToLower(s.Title)
	return isCommentary(s) || slices.Contains(s.Flags, "visual_impaired") ||
		strings.Contains(title, "audio description") || strings.Contains(title, "descriptive")
}

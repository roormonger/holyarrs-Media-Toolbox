// Package pipeline turns a media file and a profile into a verified transcoded file:
// probe, plan, one ffmpeg run, verify. Publishing the result (moving it to its final
// place) is left to the caller, because that differs between job kinds.
package pipeline

import (
	"fmt"
	"slices"
	"strings"

	"github.com/roormonger/holyarrs-Media-Toolbox/internal/config"
	"github.com/roormonger/holyarrs-Media-Toolbox/internal/ffmpeg"
	names "github.com/roormonger/holyarrs-Media-Toolbox/internal/lang"
)

// Skip reasons.
const (
	SkipDolbyVision = "dolby_vision"
	SkipNoVideo     = "no_video"
	SkipHEVCSource  = "hevc_source"
	SkipNothingToDo = "nothing_to_do"
	SkipLarger      = "larger"
	SkipMP4Audio    = "mp4_audio"
	SkipSilent      = "silent"
)

// Plan says what the output file will contain.
type Plan struct {
	Skip       bool       `json:"skip"`
	SkipReason string     `json:"skipReason,omitempty"`
	Video      VideoPlan  `json:"video"`
	Audio      []AudioOut `json:"audio"`
	Subs       []SubOut   `json:"subs"`
	// External subtitle files: ExtSubs are embedded in the result (after Subs), ExtKeep are copied
	// beside it.
	ExtSubs []ExtSubOut   `json:"extSubs,omitempty"`
	ExtKeep []ExternalSub `json:"extKeep,omitempty"`
	ExtDrop []ExternalSub `json:"extDrop,omitempty"` // neither embedded nor kept
	Attach  []int         `json:"attach"`            // source stream indexes of fonts and picture attachments to keep
	Covers  []Cover       `json:"covers,omitempty"`
	// Chapters are the chapter names that change.
	Chapters []Rename `json:"chapters,omitempty"`
	// Explicit marks a plan whose tracks a person chose (see ChooseTracks): their
	// order, names, languages and flags are written exactly as given.
	Explicit bool     `json:"explicit,omitempty"`
	Notes    []string `json:"notes,omitempty"`
}

// VideoPlan is what happens to the video stream.
type VideoPlan struct {
	Untagged bool `json:"untagged,omitempty"` // the source names no language for it
	SrcIndex int  `json:"srcIndex"`
	Encode   bool `json:"encode"` // false means copy
	// Untouched says the profile does not process video at all.
	Untouched bool   `json:"untouched,omitempty"`
	HDR       bool   `json:"hdr"`
	Profile   string `json:"profile"` // main | main10 | high (empty for AV1)
	PixFmt    string `json:"pixFmt"`  // yuv420p | p010le (10-bit, whichever encoder)
	// Codec is what the output video is: hevc | h264 | av1. Container is mkv | mp4.
	Codec     string `json:"codec"`
	Container string `json:"container"`
	// Rate is a short text of the encoder settings, for the plan lines.
	Rate string `json:"rate,omitempty"`
	// Filters on the picture (only when Encode is true).
	Deinterlace bool   `json:"deinterlace,omitempty"`
	Crop        string `json:"crop,omitempty"` // a crop filter, set after black bars are detected
	MaxHeight   int    `json:"maxHeight,omitempty"`
	// ToneMap converts HDR to SDR; SrcTransfer/SrcPrimaries/SrcMatrix describe the source.
	ToneMap      bool   `json:"toneMap,omitempty"`
	Tonemapper   string `json:"tonemapper,omitempty"`
	SrcTransfer  string `json:"srcTransfer,omitempty"`
	SrcPrimaries string `json:"srcPrimaries,omitempty"`
	SrcMatrix    string `json:"srcMatrix,omitempty"`
	// Colour tags carried over for HDR.
	ColorPrimaries string `json:"colorPrimaries,omitempty"`
	ColorTransfer  string `json:"colorTransfer,omitempty"`
	ColorSpace     string `json:"colorSpace,omitempty"`
}

// AudioOut is one audio stream of the output, in output order.
type AudioOut struct {
	SrcIndex int    `json:"srcIndex"`
	Mode     string `json:"mode"` // copy | encode
	Title    string `json:"title,omitempty"`
	Lang     string `json:"lang,omitempty"`
	Default  bool   `json:"default"`
	// Source details, for the downmix filter and the description.
	Layout   string `json:"layout,omitempty"`
	Channels int    `json:"channels"`
	Codec    string `json:"codec"`
	// Set by a person in an explicit plan: the name to write (nil keeps it, ""
	// removes it) and the disposition flags to keep besides default.
	SetTitle *string  `json:"setTitle,omitempty"`
	Flags    []string `json:"flags,omitempty"`
	// What an encoded track becomes.
	OutLayout   string `json:"outLayout,omitempty"` // 7.1 | 5.1 | stereo | mono
	OutChannels int    `json:"outChannels,omitempty"`
	OutCodec    string `json:"outCodec,omitempty"` // aac | ac3 | eac3 | opus
	BitrateK    int    `json:"bitrateK,omitempty"`
	Downmix     string `json:"downmix,omitempty"`
	Normalize   bool   `json:"normalize,omitempty"`
}

// SubOut is one subtitle stream of the output.
type SubOut struct {
	SrcIndex int    `json:"srcIndex"`
	Convert  string `json:"convert,omitempty"` // "srt" when the source codec cannot go into mkv as is
	Default  bool   `json:"default"`
	Forced   bool   `json:"forced"`
	Lang     string `json:"lang,omitempty"`
	// Set by a person in an explicit plan, as in AudioOut.
	SetTitle *string  `json:"setTitle,omitempty"`
	Flags    []string `json:"flags,omitempty"`
	SDH      bool     `json:"sdh,omitempty"`
}

func lang(s ffmpeg.Stream) string {
	if s.Lang == "" {
		return "und"
	}
	return s.Lang
}

func inList(l string, keep []string) bool {
	for _, k := range keep {
		if names.SameLanguage(k, l) {
			return true
		}
	}
	return false
}

// keepTracks selects the tracks whose language is wanted; when none match and the
// profile says so, every track is kept (so a foreign film is not left silent).
func keepTracks(all []ffmpeg.Stream, keep []string, keepAll bool) []ffmpeg.Stream {
	var out []ffmpeg.Stream
	for _, s := range all {
		if inList(lang(s), keep) {
			out = append(out, s)
		}
	}
	if len(out) == 0 && keepAll {
		return all
	}
	return out
}

func isCommentary(s ffmpeg.Stream) bool {
	return s.Comment || strings.Contains(strings.ToLower(s.Title), "commentary")
}

// imageSub reports whether a subtitle codec is made of pictures rather than text.
func imageSub(codec string) bool {
	switch codec {
	case "hdmv_pgs_subtitle", "dvd_subtitle", "dvb_subtitle", "xsub":
		return true
	}
	return false
}

func lossless(s ffmpeg.Stream) bool {
	switch s.Codec {
	case "truehd", "flac", "alac", "mlp":
		return true
	}
	if strings.HasPrefix(s.Codec, "pcm_") {
		return true
	}
	return s.Codec == "dts" && strings.Contains(strings.ToLower(s.Profile), "ma")
}

// MakePlan decides what to do with a file. It never touches the disk.
func MakePlan(info *ffmpeg.Info, p config.Profile) Plan { return MakePlanWith(info, p, nil) }

// MakePlanWith is MakePlan for a file that has these external subtitle files.
func MakePlanWith(info *ffmpeg.Info, p config.Profile, ext []ExternalSub) Plan {
	var plan Plan
	skip := func(reason string) Plan {
		plan.Skip, plan.SkipReason = true, reason
		return plan
	}

	v := info.MainVideo()
	if v == nil {
		return skip(SkipNoVideo)
	}
	mp4 := p.Video.Container == "mp4"
	if p.Video.Copy {
		plan.Video = VideoPlan{SrcIndex: v.Index, Untagged: v.Untagged, Codec: v.Codec, Container: p.Video.Container, Untouched: true}
	} else if reason := planVideo(&plan, info, p); reason != "" {
		return skip(reason)
	}

	// Audio.
	allAudio := info.Audio()
	keptAudio := keepTracks(allAudio, p.Audio.Languages.Keep, p.Audio.Languages.KeepAllIfNoMatch)
	// A Matroska track with no language was read as English before it was told
	// apart, so a list that keeps English still keeps it.
	if inList("eng", p.Audio.Languages.Keep) && !inList("und", p.Audio.Languages.Keep) {
		keptAudio = nil
		for _, a := range allAudio {
			if a.Untagged || inList(lang(a), p.Audio.Languages.Keep) {
				keptAudio = append(keptAudio, a)
			}
		}
		if len(keptAudio) == 0 && p.Audio.Languages.KeepAllIfNoMatch {
			keptAudio = allAudio
		}
	}
	// A commentary in a wanted language does not make up for the film's own sound.
	film := func(s ffmpeg.Stream) bool { return !isCommentary(s) }
	if len(keptAudio) > 0 && !slices.ContainsFunc(keptAudio, film) && slices.ContainsFunc(allAudio, film) {
		keptAudio = nil
		if p.Audio.Languages.KeepAllIfNoMatch {
			keptAudio = allAudio
		}
	}
	if p.Audio.DropCommentary {
		var main []ffmpeg.Stream
		for _, a := range keptAudio {
			if !isCommentary(a) {
				main = append(main, a)
			}
		}
		if len(main) > 0 && len(main) < len(keptAudio) {
			plan.Notes = append(plan.Notes, fmt.Sprintf("%d commentary track(s) dropped", len(keptAudio)-len(main)))
			keptAudio = main
		}
	}
	plan.Audio = planAudio(keptAudio, p, &plan.Notes)
	if len(plan.Audio) == 0 && len(allAudio) > 0 { // better left alone than made silent
		if p.Audio.Copy && len(keptAudio) > 0 {
			return skip(SkipMP4Audio)
		}
		return skip(SkipSilent)
	}

	// Subtitles.
	allSubs := info.Subtitles()
	var subs []SubOut
	keptSubs := keepTracks(allSubs, p.Subtitles.Languages.Keep, p.Subtitles.Languages.KeepAllIfNoMatch)
	if p.Subtitles.Mode == "none" {
		keptSubs = nil
	}
	for _, s := range keptSubs {
		if (p.Subtitles.Mode == "text_only" || mp4) && imageSub(s.Codec) {
			plan.Notes = append(plan.Notes, fmt.Sprintf("picture subtitle track %d (%s) dropped%s", s.Index, s.Codec, map[bool]string{true: " (mp4 holds text subtitles only)", false: ""}[mp4]))
			continue
		}
		switch s.Codec {
		case "eia_608", "cc_dec", "dvb_teletext", "bin_data":
			plan.Notes = append(plan.Notes, fmt.Sprintf("subtitle track %d (%s) cannot go into %s and was dropped", s.Index, s.Codec, p.Video.Container))
			continue
		}
		so := SubOut{SrcIndex: s.Index, Forced: s.Forced, Lang: lang(s), SDH: strings.Contains(strings.ToLower(s.Title), "sdh")}
		switch {
		case mp4 && s.Codec != "mov_text":
			so.Convert = "mov_text"
		case !mp4 && s.Codec == "mov_text":
			so.Convert = "srt"
		}
		subs = append(subs, so)
	}
	plan.Subs = subs
	plan.ExtSubs, plan.ExtKeep = pickExternal(ext, p, mp4, subs, &plan.Notes)
	plan.ExtDrop = leftOut(ext, p, plan.ExtSubs, plan.ExtKeep)
	defaultSubtitle(plan.Subs, plan.ExtSubs, allSubs, p.Subtitles)

	// Attachments: keep fonts (ASS subtitles need them) and cover pictures.
	droppedAttach := 0
	for _, s := range info.Streams {
		if s.Type != "attachment" {
			continue
		}
		if mp4 {
			droppedAttach++
			continue
		}
		if strings.Contains(s.MimeType, "font") || strings.HasPrefix(s.MimeType, "image/") || s.Codec == "ttf" || s.Codec == "otf" {
			plan.Attach = append(plan.Attach, s.Index)
		} else {
			droppedAttach++
		}
	}

	var lost int
	plan.Covers, lost = covers(info, mp4)
	droppedAttach += lost

	renamed := tidyTracks(info, p, &plan)
	plan.Chapters = tidyChapters(info, p)

	// A copy that would change nothing is not worth doing.
	if !plan.Video.Encode && audioUnchanged(plan.Audio, allAudio) && containerIs(info.Container, p.Video.Container) && len(plan.Subs) == len(allSubs) && !subsConverted(plan.Subs) && droppedAttach == 0 && len(plan.ExtSubs) == 0 && (len(plan.ExtDrop) == 0 || !p.Subtitles.LeaveOutCounts) &&
		!renamed && len(plan.Chapters) == 0 && !defaultsChanged(plan, allAudio, allSubs) {
		return skip(SkipNothingToDo)
	}
	return plan
}

// planVideo fills in what happens to the video when the profile processes it, and returns
// a skip reason when the file is to be left alone.
func planVideo(plan *Plan, info *ffmpeg.Info, p config.Profile) string {
	v := info.MainVideo()
	if v.DolbyVision && p.Video.DolbyVision == "skip" {
		return SkipDolbyVision
	}

	// Video.
	enc, _ := config.EncoderByID(p.Video.Encoder)
	plan.Video = VideoPlan{SrcIndex: v.Index, Untagged: v.Untagged, Encode: true, Codec: enc.Codec, Container: p.Video.Container, Rate: rateText(p.Video, enc)}
	if v.Codec == enc.Codec {
		if p.Video.HEVCSource == "skip" {
			return SkipHEVCSource
		}
		plan.Video.Encode = false
		if limit := p.Video.HEVCReencodeAboveMbps; limit > 0 {
			rate := v.BitRate
			if rate == 0 {
				rate = info.BitRate
			}
			if float64(rate) > float64(limit)*1e6 {
				plan.Video.Encode = true
				plan.Notes = append(plan.Notes, fmt.Sprintf("%s source above %d Mbps is re-encoded", codecLabel(enc.Codec), limit))
			}
		}
	}
	if p.Video.MaxHeight > 0 && v.Height > p.Video.MaxHeight {
		plan.Video.MaxHeight = p.Video.MaxHeight
		if !plan.Video.Encode {
			plan.Video.Encode = true
			plan.Notes = append(plan.Notes, fmt.Sprintf("%s source taller than %dp is re-encoded to shrink it", codecLabel(enc.Codec), p.Video.MaxHeight))
		}
	}
	isHDR := v.HDR10() || v.ColorTransfer == "arib-std-b67"
	if isHDR && p.Video.HDRMode != "tonemap" && !enc.TenBit {
		plan.Notes = append(plan.Notes, fmt.Sprintf("%s output is 8-bit, so the HDR picture is tone-mapped to SDR", codecLabel(enc.Codec)))
	}
	if isHDR && (p.Video.HDRMode == "tonemap" || !enc.TenBit) {
		plan.Video.ToneMap, plan.Video.Tonemapper = true, p.Video.Tonemapper
		plan.Video.SrcTransfer = v.ColorTransfer
		plan.Video.SrcPrimaries = firstNonEmpty(v.ColorPrimaries, "bt2020")
		plan.Video.SrcMatrix = firstNonEmpty(v.ColorSpace, "bt2020nc")
		if !plan.Video.Encode {
			plan.Video.Encode = true
			plan.Notes = append(plan.Notes, "HDR source is re-encoded to be tone-mapped to SDR")
		}
	}
	if plan.Video.Encode && p.Video.Deinterlace && v.Interlaced {
		plan.Video.Deinterlace = true
	}
	if isHDR && !plan.Video.ToneMap {
		plan.Video.HDR = true
		plan.Video.Profile, plan.Video.PixFmt = profileFor(enc.Codec, true), "p010le"
		plan.Video.ColorPrimaries = firstNonEmpty(v.ColorPrimaries, "bt2020")
		plan.Video.ColorTransfer = firstNonEmpty(v.ColorTransfer, "smpte2084")
		plan.Video.ColorSpace = firstNonEmpty(v.ColorSpace, "bt2020nc")
	} else {
		plan.Video.Profile, plan.Video.PixFmt = profileFor(enc.Codec, false), "yuv420p"
		if p.Video.TenBitSDR && enc.TenBit {
			plan.Video.Profile, plan.Video.PixFmt = profileFor(enc.Codec, true), "p010le"
		}
	}
	return ""
}

// defaultSubtitle marks the one subtitle the profile wants players to turn on, among the
// tracks of the source and then the embedded files, and clears the rest. A language that is
// not there gets no default: another one would be unwanted text.
func defaultSubtitle(subs []SubOut, ext []ExtSubOut, src []ffmpeg.Stream, p config.Subtitles) {
	for i := range subs {
		subs[i].Default = false
	}
	if p.Default == "off" {
		return
	}
	full := p.Default == "full"
	lang := p.DefaultLang
	if lang == "" {
		lang = "eng"
	}
	source := map[int]ffmpeg.Stream{}
	for _, s := range src {
		source[s.Index] = s
	}
	var plain, captions []*bool // captions are for the hard of hearing
	add := func(l string, forced, sdh, commentary bool, mark *bool) {
		switch {
		case !names.SameLanguage(l, lang) || forced == full || full && commentary:
		case full && sdh:
			captions = append(captions, mark)
		default:
			plain = append(plain, mark)
		}
	}
	for i := range subs {
		add(subs[i].Lang, subs[i].Forced, subs[i].SDH, isCommentary(source[subs[i].SrcIndex]), &subs[i].Default)
	}
	for i := range ext {
		add(ext[i].Lang, ext[i].Forced, ext[i].Title == "SDH", false, &ext[i].Default)
	}
	if found := append(plain, captions...); len(found) > 0 {
		*found[0] = true
	}
}

// defaultsChanged reports whether players would start with other tracks than in the source.
// It is asked only when the output has the source's audio and subtitle tracks, in order.
func defaultsChanged(plan Plan, audio, subs []ffmpeg.Stream) bool {
	was, is := 0, 0 // with no track flagged, players take the first
	for i := len(audio) - 1; i >= 0; i-- {
		if audio[i].Default {
			was = i
		}
	}
	for i, a := range plan.Audio {
		if a.Default {
			is = i
		}
	}
	if was != is {
		return true
	}
	for i, s := range plan.Subs {
		if s.Default != subs[i].Default {
			return true
		}
	}
	return false
}

// containerIs reports whether ffprobe's format name is the wanted container.
func containerIs(format, want string) bool {
	if want == "mp4" {
		return strings.Contains(format, "mp4")
	}
	return strings.Contains(format, "matroska")
}

func subsConverted(subs []SubOut) bool {
	for _, s := range subs {
		if s.Convert != "" {
			return true
		}
	}
	return false
}

// codecLabel is how a video codec is named in plan lines.
func codecLabel(codec string) string {
	switch codec {
	case config.CodecH264:
		return "H.264"
	case config.CodecAV1:
		return "AV1"
	case config.CodecHEVC, "":
		return "HEVC"
	}
	return strings.ToUpper(codec)
}

// profileFor is the -profile:v value for a codec: none for AV1 (the encoder works it out).
func profileFor(codec string, tenBit bool) string {
	switch codec {
	case config.CodecH264:
		return "high"
	case config.CodecAV1:
		return ""
	}
	if tenBit {
		return "main10"
	}
	return "main"
}

// rateText summarises the quality settings for the plan lines.
func rateText(v config.Video, enc config.Encoder) string {
	switch v.RateControl {
	case config.RateBitrate:
		return fmt.Sprintf("%d kbps, preset %s", v.BitrateK, v.Preset)
	case config.RateQP:
		return fmt.Sprintf("QP %d, preset %s", v.Quality, v.Preset)
	case config.RateCQ:
		return fmt.Sprintf("CQ %d, preset %s", v.Quality, v.Preset)
	}
	return fmt.Sprintf("CRF %d, preset %s", v.Quality, v.Preset)
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// Describe returns short human-readable lines about the plan, for the GUI.
func (p Plan) Describe() []string {
	if p.Skip {
		return []string{"skipped: " + SkipText(p.SkipReason)}
	}
	var out []string
	v := p.Video
	depth := map[bool]string{true: "10-bit", false: "8-bit"}[v.PixFmt == "p010le"]
	label := codecLabel(v.Codec)
	switch {
	case v.Untouched:
		out = append(out, "video: copied as it is")
	case !v.Encode:
		out = append(out, fmt.Sprintf("video: copied as it is (already %s)", label))
	case v.ToneMap:
		out = append(out, fmt.Sprintf("video: tone-map HDR to SDR (%s), encode to %s %s, %s", v.Tonemapper, label, depth, v.Rate))
	case v.HDR:
		out = append(out, fmt.Sprintf("video: encode to %s 10-bit HDR, %s", label, v.Rate))
	default:
		out = append(out, fmt.Sprintf("video: encode to %s %s SDR, %s", label, depth, v.Rate))
	}
	var fx []string
	if v.Encode {
		if v.Deinterlace {
			fx = append(fx, "deinterlace")
		}
		if v.Crop != "" {
			fx = append(fx, "crop black bars ("+v.Crop+")")
		}
		if v.MaxHeight > 0 {
			fx = append(fx, fmt.Sprintf("limit to %dp", v.MaxHeight))
		}
	}
	if len(fx) > 0 {
		out = append(out, "video filters: "+strings.Join(fx, ", "))
	}
	for _, a := range p.Audio {
		out = append(out, describeAudio(a))
	}
	if len(p.Subs) > 0 {
		langs := make([]string, len(p.Subs))
		for i, s := range p.Subs {
			langs[i] = s.Lang
		}
		out = append(out, fmt.Sprintf("subtitles: keep %d (%s)", len(p.Subs), strings.Join(langs, ", ")))
	}
	if n := len(p.ExtSubs); n > 0 {
		langs := make([]string, n)
		for i, s := range p.ExtSubs {
			langs[i] = s.Lang
		}
		out = append(out, fmt.Sprintf("external subtitles: embed %d (%s)", n, strings.Join(langs, ", ")))
	}
	if n := len(p.ExtKeep); n > 0 {
		out = append(out, fmt.Sprintf("external subtitles: keep %d as files beside the result", n))
	}
	if n := len(p.Chapters); n > 0 {
		out = append(out, fmt.Sprintf("chapters: put %d name(s) in English", n))
	}
	if n := len(p.ExtDrop); n > 0 {
		out = append(out, fmt.Sprintf("external subtitles: %d not carried over", n))
	}
	return append(out, p.Notes...)
}

// SkipText explains a skip reason in plain words.
func SkipText(reason string) string {
	switch reason {
	case SkipDolbyVision:
		return "Dolby Vision (left as it is)"
	case SkipNoVideo:
		return "no video stream"
	case SkipHEVCSource:
		return "already in the wanted video codec (the profile skips those)"
	case SkipLarger:
		return "the result was not smaller than the source, so the original is kept"
	case SkipNothingToDo:
		return "nothing to change (the video, container and tracks are already as wanted)"
	case SkipSilent:
		return "no audio track would be left with this profile"
	case SkipMP4Audio:
		return "an mp4 file cannot hold this file's audio, and the profile does not process audio"
	}
	return reason
}

// trackName is how a track is called in the log: its title, else its language.
func trackName(title, lang string) string {
	if strings.TrimSpace(title) != "" {
		return title
	}
	if lang == "" {
		return "und"
	}
	return lang
}

// Steps lists, in plain words and in the order ffmpeg does them, what is about to happen to each
// track: what is removed, what is encoded and what is copied. It is for the job log.
func (p Plan) Steps(info *ffmpeg.Info) []string {
	var out []string
	usedAudio, usedSub := map[int]bool{}, map[int]bool{}
	for _, a := range p.Audio {
		usedAudio[a.SrcIndex] = true
	}
	for _, s := range p.Subs {
		usedSub[s.SrcIndex] = true
	}

	var dropped []string
	for _, a := range info.Audio() {
		if !usedAudio[a.Index] {
			dropped = append(dropped, fmt.Sprintf("%s %d-channel %s", trackName(a.Title, a.Lang), a.Channels, a.Codec))
		}
	}
	if len(dropped) > 0 {
		out = append(out, fmt.Sprintf("removing %d audio track(s): %s", len(dropped), strings.Join(dropped, "; ")))
	}
	count, order := map[string]int{}, []string{}
	total := 0
	for _, s := range info.Subtitles() {
		if usedSub[s.Index] {
			continue
		}
		l := lang(s)
		if count[l] == 0 {
			order = append(order, l)
		}
		count[l]++
		total++
	}
	if total > 0 {
		parts := make([]string, len(order))
		for i, l := range order {
			parts[i] = fmt.Sprintf("%s ×%d", l, count[l])
		}
		out = append(out, fmt.Sprintf("removing %d subtitle track(s): %s", total, strings.Join(parts, ", ")))
	}

	v := p.Video
	if v.Encode {
		src := ""
		if mv := info.MainVideo(); mv != nil {
			src = fmt.Sprintf("%s %dx%d → ", mv.Codec, mv.Width, mv.Height)
		}
		out = append(out, "encoding video: "+src+codecLabel(v.Codec)+", "+v.Rate)
	} else {
		out = append(out, "copying video as it is")
	}
	for _, a := range p.Audio {
		name := trackName(a.Title, a.Lang)
		if a.Mode == AudioCopy {
			out = append(out, fmt.Sprintf("copying audio: %s, %d-channel %s", name, a.Channels, a.Codec))
		} else {
			out = append(out, fmt.Sprintf("encoding audio: %s, %s %s %d kbps (from %d-channel %s)", name, a.OutLayout, outCodecLabel(a.OutCodec), a.BitrateK, a.Channels, a.Codec))
		}
	}
	for _, s := range p.Subs {
		how := "copying"
		if s.Convert != "" {
			how = "converting to " + s.Convert + ":"
		}
		out = append(out, fmt.Sprintf("%s subtitles: %s", how, lang(ffmpeg.Stream{Lang: s.Lang})))
	}
	for _, s := range p.ExtSubs {
		out = append(out, fmt.Sprintf("embedding external subtitles: %s", s.Lang))
	}
	if n := len(p.ExtKeep); n > 0 {
		out = append(out, fmt.Sprintf("copying %d external subtitle file(s) beside the result", n))
	}
	if len(p.Attach) > 0 {
		out = append(out, fmt.Sprintf("copying %d font attachment(s)", len(p.Attach)))
	}
	return out
}

// Removed counts the audio and subtitle tracks of the source that the result leaves out.
func (p Plan) Removed(info *ffmpeg.Info) (audio, subs int) {
	used := map[int]bool{}
	for _, a := range p.Audio {
		used[a.SrcIndex] = true
	}
	audio = len(info.Audio()) - len(used)
	subs = len(info.Subtitles()) - len(p.Subs)
	if audio < 0 {
		audio = 0
	}
	if subs < 0 {
		subs = 0
	}
	return audio, subs
}

// Headline says in one line what the encode is doing, for under a job's progress bar. ffmpeg does
// the video, the audio and the subtitles in one pass, so this is what that pass is.
func (p Plan) Headline() string {
	var parts []string
	if p.Video.Encode {
		parts = append(parts, "Encoding video to "+codecLabel(p.Video.Codec))
	} else {
		parts = append(parts, "Copying video")
	}
	encodes := false
	for _, a := range p.Audio {
		if a.Mode == AudioEncode {
			encodes = true
		}
	}
	if encodes {
		parts = append(parts, "encoding audio")
	}
	return strings.Join(parts, ", ")
}

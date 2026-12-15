package config

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// Files says which files in a job are processed.
type Files struct {
	// Extensions are lowercase, without the dot.
	Extensions []string `json:"extensions"`
}

// Languages says which audio and subtitle tracks stay.
type Languages struct {
	// Keep lists ISO 639-2 codes (eng, und, ...) of audio/subtitle tracks to keep.
	Keep             []string `json:"keep"`
	KeepAllIfNoMatch bool     `json:"keepAllIfNoMatch"`
}

// Video is the video policy.
type Video struct {
	// Encoder is the ffmpeg video encoder (see Encoders). Empty means a profile saved
	// before encoders could be chosen: hevc_nvenc with the old QP setting.
	Encoder string `json:"encoder"`
	// RateControl is qp | cq | crf | bitrate, whatever the encoder offers.
	RateControl string `json:"rateControl"`
	// Quality is the QP, CQ or CRF value of the mode above (lower = better and bigger).
	Quality int `json:"quality"`
	// BitrateK is the target video bitrate in kbps (bitrate mode only).
	BitrateK int `json:"bitrateK"`
	// Preset trades speed for efficiency; its values depend on the encoder.
	Preset string `json:"preset"`
	// Tune is an encoder tuning for the kind of picture ("" for none).
	Tune string `json:"tune"`
	// AQ turns on adaptive quantisation (NVENC): better quality in flat areas.
	AQ bool `json:"aq"`
	// LegacyQP is read from profiles saved before Quality existed.
	LegacyQP              int    `json:"qp,omitempty"`
	Container             string `json:"container"` // mkv | mp4
	DolbyVision           string `json:"dolbyVision"`
	HEVCSource            string `json:"hevcSource"` // copy | skip
	HEVCReencodeAboveMbps int    `json:"hevcReencodeAboveMbps"`
	// MaxHeight shrinks anything taller (0 = leave the size alone). Sources taller than
	// this are always re-encoded, HEVC ones included.
	MaxHeight int `json:"maxHeight"`
	// CropBars removes black bars found by sampling the picture (encoded files only).
	CropBars bool `json:"cropBars"`
	// Deinterlace runs yadif on sources flagged as interlaced (encoded files only).
	Deinterlace bool `json:"deinterlace"`
	// HDRMode is what happens to HDR10 / HLG video: keep (stay HDR) or tonemap (convert
	// to SDR for screens and clients that cannot show HDR). Empty means keep.
	HDRMode string `json:"hdrMode"`
	// Tonemapper is the tone-mapping curve used when HDRMode is tonemap.
	Tonemapper string `json:"tonemapper"` // hable | mobius | reinhard
	// TenBitSDR encodes SDR as 10-bit too: less banding, slightly smaller files.
	TenBitSDR bool `json:"tenBitSdr"`
}

// AudioTrack is one wanted audio track of the output. For every language that is kept,
// the file gets this track if the source can supply it: a source track with exactly this
// many channels is used, otherwise the nearest track with more channels is downmixed.
// A layout the source cannot supply (nothing at or above it) is skipped, never made up.
type AudioTrack struct {
	Layout string `json:"layout"` // 7.1 | 5.1 | stereo | mono
	Codec  string `json:"codec"`  // aac | ac3 | eac3 | opus
	// BitrateK is the encoder bitrate; 0 picks a sensible one for the codec and layout.
	BitrateK int `json:"bitrateK"`
	// Title may contain {language}, replaced by the language's name (English, French, ...).
	Title string `json:"title"`
	// Default marks this as the track players start with (the first one so marked wins).
	Default bool `json:"default"`
	// UseExisting uses a source track that already has this layout untouched, instead of
	// encoding it again.
	UseExisting bool `json:"useExisting"`
	// Downmix and Normalize apply to a track that is built (not used as it is).
	Downmix   string `json:"downmix"`   // dialogue_boost | plain (stereo built from surround)
	Normalize bool   `json:"normalize"` // loudness to -16 LUFS (EBU R128)
}

// Audio is the policy for the audio tracks.
type Audio struct {
	// Tracks are the wanted output tracks, in output order. Nil means "not set up yet"
	// (a profile saved before this list existed); an empty list means none.
	Tracks []AudioTrack `json:"tracks"`
	// KeepOthers also keeps the source tracks (in the wanted languages) that no entry
	// replaced, after the listed tracks.
	KeepOthers bool `json:"keepOthers"`
	// DropCommentary removes director/cast commentary tracks (when another track remains).
	DropCommentary bool `json:"dropCommentary"`
}

// Channels returns how many channels a layout has.
func Channels(layout string) int {
	switch layout {
	case "7.1":
		return 8
	case "5.1":
		return 6
	case "stereo":
		return 2
	}
	return 1
}

// Subtitles says what happens to the subtitle tracks that match the languages.
type Subtitles struct {
	Mode string `json:"mode"` // keep | text_only | none
	// External is what happens to subtitle files that sit next to the video: ignore them, keep
	// them as files beside the result, or embed the text ones in the result (the rest are kept).
	External string `json:"external"` // ignore | keep | embed
}

// Tidy is housekeeping on the container.
type Tidy struct {
	FixTimestamps bool `json:"fixTimestamps"` // regenerate broken timestamps while reading
	DropChapters  bool `json:"dropChapters"`
}

// Stereo is the extra stereo track setting that profiles had before the audio track list
// existed. It is only read from old saves and turned into an AudioTrack.
type Stereo struct {
	Enabled            bool   `json:"enabled"`
	BitrateK           int    `json:"bitrateK"`
	Title              string `json:"title"`
	MakeDefault        bool   `json:"makeDefault"`
	PlaceFirst         bool   `json:"placeFirst"`
	SkipIfEnglishExist bool   `json:"skipIfEnglishExists"`
	Downmix            string `json:"downmix"` // dialogue_boost | plain
	// Normalize evens out the loudness of the stereo track (EBU R128, -16 LUFS).
	Normalize bool `json:"normalize"`
}

// Verify is how a finished file is checked.
type Verify struct {
	FullDecode string `json:"fullDecode"` // full | sample | off
	// IfLarger is what happens when the result is not smaller than the source: fail the job (the
	// original is imported when failures are let through), use the original (the job is skipped), or
	// keep the result, up to LargerLimit percent larger than the source (0 is no limit); beyond that
	// the original is used.
	IfLarger    string `json:"ifLarger"` // fail | original | keep
	LargerLimit int    `json:"largerLimit"`
}

// Profile is one transcode policy, linked to one download category. A job gets the
// policy of the profile whose category it was downloaded with (see SPEC.md section 3).
type Profile struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Category is the real qBittorrent category this profile applies to, and SabCategory
	// the real SABnzbd one. Each is chosen from the client's own list in the GUI, never
	// typed, and may be empty, but not both. Two profiles that are on cannot share a category.
	Category    string `json:"category"`
	SabCategory string `json:"sabCategory"`
	// Mode is "auto" (the profile watches its categories and transcodes downloads as they finish; it
	// needs at least one category) or "manual" (only jobs started by hand use it; categories are not
	// used). A new profile is manual, so it can be tried before it is let loose.
	Mode string `json:"mode"`
	// OnFailure is what happens to a download whose transcode fails: "fail_open" imports the original
	// file anyway, "fail_closed" holds it and shows the error.
	OnFailure string `json:"onFailure"`
	// Disabled turns the profile off: it watches nothing. (Off is the saved value, so profiles saved
	// before the switch existed are on.) A profile can only be on when it is complete and shares no
	// category with another that is on.
	Disabled bool `json:"disabled"`

	Paths struct {
		// OutputDir holds this profile's finished transcodes (mounted into Sonarr or Radarr as well).
		OutputDir string `json:"outputDir"`
		// ReportedOutputDir is the output folder as the connected app sees it. Empty means the app
		// mounts it at the same path as this app.
		ReportedOutputDir string `json:"reportedOutputDir"`
	} `json:"paths"`

	Files     Files     `json:"files"`
	Languages Languages `json:"languages"`
	Video     Video     `json:"video"`
	Audio     Audio     `json:"audio"`
	Subtitles Subtitles `json:"subtitles"`
	Tidy      Tidy      `json:"tidy"`
	Verify    Verify    `json:"verify"`

	// LegacyStereo is read from profiles saved before the audio track list; upgrade turns
	// it into Audio.Tracks and clears it.
	LegacyStereo *Stereo `json:"stereo,omitempty"`
}

// Queue limits how much work runs at once: one limit for every kind of job (encodes and
// remuxes alike), shared by all profiles because there is one GPU.
type Queue struct {
	Concurrency int `json:"concurrency"`
	// FailurePolicy is how the failure policy was saved before it belonged to each profile; it is
	// only read, to give profiles saved then their policy.
	FailurePolicy string `json:"failurePolicy,omitempty"`
}

// Engine is the part of the policy shared by every profile.
type Engine struct {
	// WorkDir is scratch space while ffmpeg runs. It can be on a separate drive. It comes from the
	// WORK_DIR environment variable (when set), not from the GUI.
	WorkDir  string `json:"workDir"`
	Progress struct {
		// DownloadShare is the part of the progress bar (0..1) the real download fills;
		// the encode fills the rest.
		DownloadShare float64 `json:"downloadShare"`
	} `json:"progress"`
	Queue Queue `json:"queue"`
	// OnlyArrDownloads makes the watcher process only downloads that a connected app (HolyArrs,
	// Sonarr or Radarr) sent. Anything else that finishes in a watched category is left alone.
	OnlyArrDownloads bool `json:"onlyArrDownloads"`
	// RemoveImported deletes a transcoded file from the output folder once the app that sent the
	// download says it imported it.
	RemoveImported bool `json:"removeImported"`
	// AutoProcess is how automatic processing was switched on for every profile before each profile
	// had its own type; it is only read, to give profiles saved then their type.
	AutoProcess bool `json:"autoProcess,omitempty"`
}

// DefaultProfile returns the defaults decided in the design discussion. Name and
// Category are left empty for the user to fill in.
func DefaultProfile() Profile {
	var p Profile
	p.OnFailure = "fail_open"
	p.Paths.OutputDir = "/transcoded"
	p.Files.Extensions = []string{"mkv", "mp4", "m4v", "avi", "ts"}
	p.Languages.Keep = []string{"eng", "und"}
	p.Languages.KeepAllIfNoMatch = true
	p.Video = DefaultVideoFor(Video{Container: "mkv", DolbyVision: "skip", HEVCSource: "copy"}, "hevc_nvenc")
	p.Subtitles.Mode, p.Subtitles.External = "keep", "keep"
	p.Video.HDRMode, p.Video.Tonemapper = "keep", "hable"
	p.Audio.KeepOthers = true
	p.Audio.Tracks = []AudioTrack{{
		Layout: "stereo", Codec: "aac", BitrateK: 192, Title: "{language} Stereo (AAC)",
		Default: true, UseExisting: true, Downmix: "dialogue_boost",
	}}
	p.Verify.FullDecode, p.Verify.IfLarger = "full", "fail"
	return p
}

// DefaultEngine returns the shared defaults.
func DefaultEngine() Engine {
	var e Engine
	e.WorkDir = "/transcoded/.work"
	e.Progress.DownloadShare = 0.90
	e.Queue = Queue{Concurrency: 2}
	return e
}

var (
	extRe  = regexp.MustCompile(`^[a-z0-9]{1,8}$`)
	langRe = regexp.MustCompile(`^[a-z]{2,3}$`)
)

func oneOf(v string, allowed ...string) bool {
	for _, a := range allowed {
		if v == a {
			return true
		}
	}
	return false
}

// cleanList lowercases, trims, drops empty entries and duplicates (keeping order).
func cleanList(in []string, strip string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, s := range in {
		s = strings.ToLower(strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(s), strip)))
		if s != "" && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

func trimSep(p string) string { return strings.TrimRight(p, `/\`) }

func (v *Video) validateEncoder() error {
	enc, ok := EncoderByID(v.Encoder)
	if !ok {
		return errors.New("choose a video encoder from the list")
	}
	switch {
	case !enc.HasMode(v.RateControl):
		return fmt.Errorf("%s does not offer the “%s” rate control", enc.Label, v.RateControl)
	case v.RateControl != RateBitrate && (v.Quality < 10 || v.Quality > enc.MaxQuality):
		return fmt.Errorf("quality must be between 10 and %d (lower is better quality and a bigger file)", enc.MaxQuality)
	case v.RateControl == RateBitrate && (v.BitrateK < 200 || v.BitrateK > 200000):
		return errors.New("the video bitrate must be between 200 and 200000 kbps")
	case !oneOf(v.Preset, enc.Presets...):
		return fmt.Errorf("“%s” is not a preset of %s", v.Preset, enc.Label)
	case v.Tune != "" && !oneOf(v.Tune, enc.Tunes...):
		return fmt.Errorf("“%s” is not a tuning of %s", v.Tune, enc.Label)
	}
	return nil
}

// upgrade fills in what profiles saved before the encoder choice lack.
func (v *Video) upgrade() {
	if v.Encoder == "" {
		def := DefaultVideoFor(*v, "hevc_nvenc")
		v.Encoder, v.RateControl = def.Encoder, RateQP
		v.Preset = firstOr(v.Preset, def.Preset)
		v.Quality = def.Quality
	}
	if v.LegacyQP != 0 { // an old policy saved on top of the defaults
		v.Quality = v.LegacyQP
	}
	v.LegacyQP = 0
	if v.Container == "" {
		v.Container = "mkv"
	}
}

func firstOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func (t *AudioTrack) validate(n int) error {
	t.Title = strings.TrimSpace(t.Title)
	if t.Downmix == "" {
		t.Downmix = "dialogue_boost"
	}
	switch {
	case !oneOf(t.Layout, "7.1", "5.1", "stereo", "mono"):
		return fmt.Errorf("audio track %d: choose 7.1, 5.1, stereo or mono", n)
	case !oneOf(t.Codec, "aac", "ac3", "eac3", "opus"):
		return fmt.Errorf("audio track %d: choose AAC, AC3, E-AC3 or Opus", n)
	case t.Layout == "7.1" && (t.Codec == "ac3" || t.Codec == "eac3"):
		return fmt.Errorf("audio track %d: AC3 and E-AC3 cannot hold 7.1 (use AAC or Opus)", n)
	case t.BitrateK != 0 && (t.BitrateK < 32 || t.BitrateK > 1536):
		return fmt.Errorf("audio track %d: the bitrate must be between 32 and 1536 kbps (or 0 for automatic)", n)
	case t.Codec == "ac3" && t.BitrateK > 640:
		return fmt.Errorf("audio track %d: AC3 tops out at 640 kbps", n)
	case len([]rune(t.Title)) > 80:
		return fmt.Errorf("audio track %d: the title is too long (80 characters at most)", n)
	case !oneOf(t.Downmix, "dialogue_boost", "plain"):
		return fmt.Errorf("audio track %d: downmix must be 'dialogue_boost' or 'plain'", n)
	}
	return nil
}

// Upgrade fills in settings that profiles saved by older versions lack.
func (p *Profile) Upgrade() { p.upgrade() }

// upgrade turns the old single stereo setting into an audio track list: the same behaviour
// as before (the original tracks stay, one stereo AAC track is added first).
func (p *Profile) upgrade() {
	p.Video.upgrade()
	if p.Audio.Tracks != nil {
		p.LegacyStereo = nil
		return
	}
	p.Audio.Tracks = []AudioTrack{}
	p.Audio.KeepOthers = true
	if st := p.LegacyStereo; st != nil && st.Enabled {
		t := AudioTrack{
			Layout: "stereo", Codec: "aac", BitrateK: st.BitrateK, Title: st.Title, Default: st.MakeDefault,
			UseExisting: st.SkipIfEnglishExist, Downmix: st.Downmix, Normalize: st.Normalize,
		}
		if t.BitrateK < 32 || t.BitrateK > 640 {
			t.BitrateK = 192
		}
		p.Audio.Tracks = append(p.Audio.Tracks, t)
	}
	p.LegacyStereo = nil
}

package main

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"
	"sync"

	"github.com/roormonger/holyarrs-Media-Toolbox/internal/config"
)

// Profile is one set of encoding choices, as the profile page edits it.
type Profile struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
	// Folder names the granted folder the working files go in.
	Folder  string `json:"folder"`
	Encoder string `json:"encoder"`
	// Empty or 0 in the video choices means the encoder's own.
	RateControl   string `json:"rate_control,omitempty"`
	Quality       int    `json:"quality,omitempty"`
	BitrateK      int    `json:"bitrate_k,omitempty"`
	Preset        string `json:"preset,omitempty"`
	Tune          string `json:"tune,omitempty"`
	AQ            bool   `json:"aq,omitempty"`
	Existing      string `json:"existing,omitempty"` // copy or skip video already in the codec
	Tonemapper    string `json:"tonemapper,omitempty"`
	CropBars      bool   `json:"crop_bars,omitempty"`
	Deinterlace   bool   `json:"deinterlace,omitempty"`
	TenBitSDR     bool   `json:"ten_bit_sdr,omitempty"`
	ReencodeAbove int    `json:"reencode_above,omitempty"`
	MaxHeight     int    `json:"max_height,omitempty"`
	HDR           string `json:"hdr"`
	Container     string `json:"container"`
	// CopyVideo and CopyAudio switch processing of that stream off. Off is what is saved,
	// so profiles from before the switches process both.
	CopyVideo    bool   `json:"copy_video,omitempty"`
	CopyAudio    bool   `json:"copy_audio,omitempty"`
	DefaultAudio string `json:"default_audio,omitempty"` // empty is not chosen
	// Empty subtitle languages are a profile from before subtitles had their own, which
	// used the audio ones. The default subtitle was the English forced one.
	SubLanguages    string `json:"sub_languages,omitempty"`
	SubOnlyMatching bool   `json:"sub_only_matching,omitempty"`
	SubDefault      string `json:"sub_default,omitempty"`
	SubDefaultLang  string `json:"sub_default_language,omitempty"`
	ExternalSubs    string `json:"external_subtitles,omitempty"` // empty copies them all; languages, embed or none
	FileTypes       string `json:"file_types,omitempty"`         // empty is the usual ones
	Languages       string `json:"languages"`
	// OnlyMatching leaves a file without a wanted language with no tracks
	// of that kind, where otherwise all of them stay.
	OnlyMatching bool `json:"only_matching,omitempty"`
	// Tracks are the wanted audio tracks. Nil is a profile saved before the
	// list, which had AddStereo.
	Tracks         []config.AudioTrack `json:"tracks"`
	AddStereo      bool                `json:"add_stereo,omitempty"`
	KeepOtherAudio bool                `json:"keep_other_audio"`
	DropCommentary bool                `json:"drop_commentary"`
	Subtitles      string              `json:"subtitles"`
	Verify         string              `json:"verify"`
	IfLarger       string              `json:"if_larger,omitempty"`
	LargerLimit    int                 `json:"larger_limit,omitempty"`
	FixTimestamps  bool                `json:"fix_timestamps,omitempty"`
	DropChapters   bool                `json:"drop_chapters,omitempty"`
}

// usualTypes are the file types a profile processes unless told otherwise.
const usualTypes = "mkv,mp4,m4v,avi,ts,m2ts,mov,wmv"

// list splits what was typed with commas or spaces.
func list(text string) []string {
	return strings.FieldsFunc(strings.ToLower(text), func(r rune) bool { return r == ',' || r == ' ' || r == '.' })
}

func (f Profile) types() []string { return list(cmp.Or(f.FileTypes, usualTypes)) }

func (f Profile) tracks() []config.AudioTrack {
	switch {
	case f.Tracks != nil:
		return slices.Clone(f.Tracks)
	case f.AddStereo:
		return config.DefaultProfile().Audio.Tracks
	}
	return []config.AudioTrack{}
}

// subtitleChoices are the subtitle languages, whether only matching ones stay, and the
// default subtitle with its language.
func (f Profile) subtitleChoices() (keep string, onlyMatching bool, def, defLang string) {
	keep, onlyMatching = f.SubLanguages, f.SubOnlyMatching
	if keep == "" {
		keep, onlyMatching = f.Languages, f.OnlyMatching
	}
	return keep, onlyMatching, cmp.Or(f.SubDefault, "forced"), cmp.Or(f.SubDefaultLang, "eng")
}

// defaultBitrateK is used when a bitrate is asked for and none given.
const defaultBitrateK = 4000

func defaultProfile() Profile {
	return Profile{Name: "Default", Folder: downloadsFolder, Encoder: "hevc_nvenc", HDR: "keep", Container: "mkv",
		Languages: "eng,und", KeepOtherAudio: true, Tracks: config.DefaultProfile().Audio.Tracks, Subtitles: "keep", Verify: "full"}
}

// config turns the choices into what the encoder pipeline works from.
func (f Profile) config() (config.Profile, error) {
	p := config.DefaultProfile()
	enc, ok := config.EncoderByID(f.Encoder)
	if !ok {
		return p, fmt.Errorf("unknown encoder %q", f.Encoder)
	}
	v := config.DefaultVideoFor(p.Video, f.Encoder)
	v.RateControl = cmp.Or(f.RateControl, v.RateControl)
	v.Quality = cmp.Or(f.Quality, v.Quality)
	v.Preset = cmp.Or(f.Preset, v.Preset)
	v.Tune = f.Tune
	v.AQ = f.AQ && enc.Hardware
	if v.RateControl == config.RateBitrate {
		v.BitrateK = cmp.Or(f.BitrateK, defaultBitrateK)
	}
	v.HEVCSource = cmp.Or(f.Existing, "copy")
	v.HEVCReencodeAboveMbps = f.ReencodeAbove
	v.MaxHeight = f.MaxHeight
	v.HDRMode = cmp.Or(f.HDR, "keep")
	if !enc.TenBit { // an 8-bit codec cannot stay HDR
		v.HDRMode = "tonemap"
	}
	v.Tonemapper = cmp.Or(f.Tonemapper, "hable")
	v.CropBars, v.Deinterlace = f.CropBars, f.Deinterlace
	v.TenBitSDR = f.TenBitSDR && enc.TenBit
	v.Copy = f.CopyVideo
	v.Container = cmp.Or(f.Container, "mkv")
	p.Video = v
	switch {
	case !slices.Contains([]string{"copy", "skip"}, v.HEVCSource):
		return p, errors.New("choose what happens to video already in the codec")
	case !slices.Contains([]int{0, 480, 576, 720, 1080, 1440, 2160}, v.MaxHeight):
		return p, errors.New("choose a picture height from the list")
	case !slices.Contains([]string{"keep", "tonemap"}, v.HDRMode):
		return p, errors.New("choose what happens to HDR video")
	case !slices.Contains([]string{"hable", "mobius", "reinhard"}, v.Tonemapper):
		return p, errors.New("choose a tone-mapping curve from the list")
	case !slices.Contains([]string{"keep", "text_only", "none"}, f.Subtitles):
		return p, errors.New("choose what happens to subtitles")
	case !slices.Contains([]string{"full", "sample", "off"}, f.Verify):
		return p, errors.New("choose how finished files are checked")
	}
	p.Files.Extensions = f.types()
	p.Audio.Languages = config.Languages{Keep: list(f.Languages), KeepAllIfNoMatch: !f.OnlyMatching}
	p.Audio.DefaultLang = f.DefaultAudio
	p.Audio.Copy = f.CopyAudio
	keep, onlyMatching, def, defLang := f.subtitleChoices()
	p.Subtitles.Languages = config.Languages{Keep: list(keep), KeepAllIfNoMatch: !onlyMatching}
	p.Subtitles.Default, p.Subtitles.DefaultLang = def, defLang
	p.Audio.Tracks = f.tracks()
	p.Audio.KeepOthers = f.KeepOtherAudio
	p.Audio.DropCommentary = f.DropCommentary
	p.Subtitles.Mode = f.Subtitles
	switch f.ExternalSubs {
	case "": // copied along with the other files, as they are
		p.Subtitles.External = "ignore"
	case "languages":
		p.Subtitles.External = "keep"
	case "embed":
		p.Subtitles.External = "embed"
	case "none":
		p.Subtitles.External = "none"
	default:
		return p, errors.New("choose what happens to external subtitle files")
	}
	p.Tidy.FixTimestamps, p.Tidy.DropChapters = f.FixTimestamps, f.DropChapters
	p.Tidy.TrackNames, p.Tidy.ChapterNames = tidying.tracks.Load(), tidying.chapters.Load()
	p.Verify.FullDecode = f.Verify
	p.Verify.IfLarger = cmp.Or(f.IfLarger, "original")
	p.Verify.LargerLimit = f.LargerLimit
	return p, p.Validate()
}

// profiles are the saved profiles, kept in one file.
type profiles struct {
	path string

	mu   sync.Mutex
	list []Profile
	auto int // the one new downloads use
	next int
}

type profileFile struct {
	Auto     int       `json:"auto"`
	Next     int       `json:"next"`
	Profiles []Profile `json:"profiles"`
}

// openProfiles reads the file, starting with one profile when there is none.
func openProfiles(path string) (*profiles, error) {
	s := &profiles{path: path}
	raw, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	if err == nil {
		var f profileFile
		if err := json.Unmarshal(raw, &f); err != nil {
			return nil, fmt.Errorf("read the profiles: %w", err)
		}
		s.list, s.auto, s.next = f.Profiles, f.Auto, f.Next
	}
	if len(s.list) == 0 {
		p := defaultProfile()
		p.ID, s.auto, s.next = 1, 1, 2
		s.list = []Profile{p}
	}
	return s, nil
}

func (s *profiles) write() error {
	raw, err := json.MarshalIndent(profileFile{Auto: s.auto, Next: s.next, Profiles: s.list}, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(s.path+".new", raw, 0o600); err != nil {
		return err
	}
	return os.Rename(s.path+".new", s.path)
}

func (s *profiles) index(id int) int {
	return slices.IndexFunc(s.list, func(p Profile) bool { return p.ID == id })
}

// all lists the profiles and the one new downloads use.
func (s *profiles) all() ([]Profile, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.list), s.auto
}

func (s *profiles) get(id int) (Profile, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if i := s.index(id); i >= 0 {
		return s.list[i], true
	}
	return Profile{}, false
}

// automatic is the profile new downloads use.
func (s *profiles) automatic() Profile {
	s.mu.Lock()
	defer s.mu.Unlock()
	if i := s.index(s.auto); i >= 0 {
		return s.list[i]
	}
	return s.list[0]
}

// put saves a profile, as a new one when its ID is 0.
func (s *profiles) put(p Profile) error {
	p.Name = strings.TrimSpace(p.Name)
	if p.Name == "" || len([]rune(p.Name)) > 40 {
		return errors.New("give the profile a name of up to 40 characters")
	}
	if _, err := p.config(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if slices.ContainsFunc(s.list, func(o Profile) bool { return o.ID != p.ID && strings.EqualFold(o.Name, p.Name) }) {
		return fmt.Errorf("there is already a profile called %q", p.Name)
	}
	if i := s.index(p.ID); i >= 0 {
		s.list[i] = p
	} else {
		p.ID = s.next
		s.next++
		s.list = append(s.list, p)
	}
	return s.write()
}

func (s *profiles) use(id int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.index(id) < 0 {
		return errors.New("that profile is gone")
	}
	s.auto = id
	return s.write()
}

func (s *profiles) remove(id int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.index(id)
	if i < 0 {
		return nil
	}
	if len(s.list) == 1 {
		return errors.New("the last profile cannot be removed")
	}
	s.list = slices.Delete(s.list, i, i+1)
	if s.auto == id {
		s.auto = s.list[0].ID
	}
	return s.write()
}

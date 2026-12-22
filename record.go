package main

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/roormonger/holyarrs-Media-Transcoder/internal/ffmpeg"
	"github.com/roormonger/holyarrs-Media-Transcoder/internal/pipeline"
)

// Media is one file as the dashboard shows it, before or after.
type Media struct {
	Size      int64    `json:"size"`
	Container string   `json:"container"`
	Video     string   `json:"video"`
	BitRate   int64    `json:"bit_rate"`
	Subtitles int      `json:"subtitles"`
	Audio     []string `json:"audio"`
	// Tracks are the audio and subtitle tracks, for comparing before and after.
	Tracks []Track `json:"tracks,omitempty"`
}

// Track is one audio or subtitle track.
type Track struct {
	Kind   string `json:"kind"` // Audio or Subtitles
	Lang   string `json:"lang"`
	Format string `json:"format"` // codec, and channels for audio
	Name   string `json:"name,omitempty"`
}

func (t Track) String() string {
	s := t.Lang + " " + t.Format
	if t.Name != "" {
		s += " “" + t.Name + "”"
	}
	return s
}

// FileResult is what became of one re-made video.
type FileResult struct {
	Name         string `json:"name"`
	Out          string `json:"out"`
	Before       Media  `json:"before"`
	After        Media  `json:"after"`
	AudioRemoved int    `json:"audio_removed"`
	SubsRemoved  int    `json:"subs_removed"`
	Seconds      int    `json:"seconds"`
	Chapters     int    `json:"chapters,omitempty"` // chapter names changed
}

func describe(file string, size int64, in *ffmpeg.Info) Media {
	m := Media{Size: size, Container: strings.ToUpper(strings.TrimPrefix(filepath.Ext(file), "."))}
	if in == nil {
		return m
	}
	m.BitRate = in.BitRate
	for _, s := range in.Streams {
		switch {
		case s.Type == "video" && !s.CoverArt && m.Video == "":
			m.Video = strings.ToUpper(s.Codec) + " " + resolution(s.Width, s.Height)
		case s.Type == "subtitle":
			m.Subtitles++
			m.Tracks = append(m.Tracks, Track{Kind: "Subtitles", Lang: strings.ToUpper(cmp.Or(s.Lang, "und")),
				Format: strings.ToUpper(s.Codec), Name: s.Title})
		case s.Type == "audio":
			channels := map[int]string{1: "1.0", 2: "2.0", 6: "5.1", 8: "7.1"}[s.Channels]
			if channels == "" {
				channels = fmt.Sprintf("%d ch", s.Channels)
			}
			lang := s.Lang
			if lang == "" {
				lang = "und"
			}
			line := fmt.Sprintf("%s %s %s", strings.ToUpper(lang), strings.ToUpper(s.Codec), channels)
			if s.BitRate > 0 {
				line += fmt.Sprintf(" %d kb/s", s.BitRate/1000)
			}
			m.Audio = append(m.Audio, line)
			m.Tracks = append(m.Tracks, Track{Kind: "Audio", Lang: strings.ToUpper(lang),
				Format: strings.ToUpper(s.Codec) + " " + channels, Name: s.Title})
		}
	}
	return m
}

// resolution names a picture the way HolyArrs does: either side reaching a
// class is enough, so cropped bars do not lower it.
func resolution(w, h int) string {
	switch {
	case w >= 3200 || h >= 1800:
		return "2160p"
	case w >= 2400 || h >= 1300:
		return "1440p"
	case w >= 1800 || h >= 1000:
		return "1080p"
	case w >= 1200 || h >= 700:
		return "720p"
	}
	return strconv.Itoa(h) + "p"
}

func result(src string, res pipeline.Result) FileResult {
	return FileResult{Name: filepath.Base(src), Out: res.OutName,
		Before: describe(src, res.SrcSize, res.SrcInfo), After: describe(res.OutName, res.OutSize, res.OutInfo),
		AudioRemoved: res.AudioRemoved, SubsRemoved: res.SubsRemoved, Chapters: len(res.Plan.Chapters)}
}

// Recent is one transcode on the dashboard's front card.
type Recent struct {
	FileResult
	Title    string `json:"title"`
	Episode  string `json:"episode,omitempty"`
	Year     int    `json:"year,omitempty"`
	Overview string `json:"overview,omitempty"`
	Poster   string `json:"poster,omitempty"`
}

var episodeTag = regexp.MustCompile(`(?i)s(\d{1,3})e(\d{1,4})`)

func recentOf(j *Job, f FileResult) Recent {
	r := Recent{FileResult: f, Title: j.Title}
	if m := episodeTag.FindStringSubmatch(f.Name); m != nil {
		season, _ := strconv.Atoi(m[1])
		episode, _ := strconv.Atoi(m[2])
		r.Episode = fmt.Sprintf("S%02dE%02d", season, episode)
		if j.Info != nil {
			for _, e := range j.Info.Episodes {
				if e.Season == season && e.Episode == episode && e.Name != "" {
					r.Episode += " " + e.Name
				}
			}
		}
	}
	if i := j.Info; i != nil && i.Name != "" {
		r.Title, r.Year, r.Overview, r.Poster = i.Name, i.Year, i.Overview, i.Poster
	}
	return r
}

const recentKept = 10

// totals outlive the job list, so clearing it loses nothing.
type totals struct {
	Files   int       `json:"files"`
	Saved   int64     `json:"saved"`
	Movies  int       `json:"movies"`
	Shows   int       `json:"episodes"`
	Torrent int       `json:"torrent"`
	Usenet  int       `json:"usenet"`
	Audio   int       `json:"audio_removed"`
	Subs    int       `json:"subs_removed"`
	Recent  []Recent  `json:"recent"`
	Since   time.Time `json:"since"`
}

type stats struct {
	file string
	mu   sync.Mutex
	data totals
}

func openStats(file string) *stats {
	s := &stats{file: file}
	raw, err := os.ReadFile(file)
	if err == nil {
		err = json.Unmarshal(raw, &s.data)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		log.Printf("could not read the totals: %v", err)
	}
	return s
}

func (s *stats) snapshot() totals {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.data
	out.Recent = slices.Clone(out.Recent)
	return out
}

// add counts the files a finished job re-made.
func (s *stats) add(j *Job) {
	if len(j.Results) == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	d := &s.data
	if d.Since.IsZero() {
		d.Since = time.Now()
	}
	for _, f := range j.Results {
		d.Files++
		d.Saved += f.Before.Size - f.After.Size
		d.Audio += f.AudioRemoved
		d.Subs += f.SubsRemoved
		switch {
		case j.Kind == "show" || episodeTag.MatchString(f.Name):
			d.Shows++
		default:
			d.Movies++
		}
		switch j.Protocol {
		case "torrent":
			d.Torrent++
		case "usenet":
			d.Usenet++
		}
		d.Recent = append([]Recent{recentOf(j, f)}, d.Recent...)
	}
	d.Recent = d.Recent[:min(len(d.Recent), recentKept)]
	if err := writeJSON(s.file, d); err != nil {
		log.Printf("could not save the totals: %v", err)
	}
}

// bytesText writes a size the way Balun does.
func bytesText(n int64) string {
	sign := ""
	if n < 0 {
		sign, n = "-", -n
	}
	v, unit := float64(n), "B"
	for _, u := range []string{"KiB", "MiB", "GiB", "TiB"} {
		if v < 1024 {
			break
		}
		v, unit = v/1024, u
	}
	if unit == "B" {
		return fmt.Sprintf("%s%d B", sign, n)
	}
	return fmt.Sprintf("%s%.1f %s", sign, v, unit)
}

// change says how much smaller or larger after is than before.
func change(before, after int64) string {
	if before <= 0 {
		return ""
	}
	p := 100 * float64(before-after) / float64(before)
	if p < 0 {
		return fmt.Sprintf("%.0f%% larger", -p)
	}
	return fmt.Sprintf("%.0f%% smaller", p)
}

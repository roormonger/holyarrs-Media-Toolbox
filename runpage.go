package main

// The pages of "Run a file now" that show a chosen file: what it is, what the
// profile would do to each track, and what can be done with it.

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/roormonger/holyarrs-Media-Transcoder/internal/ffmpeg"
	"github.com/roormonger/holyarrs-Media-Transcoder/internal/lang"
	"github.com/roormonger/holyarrs-Media-Transcoder/internal/pipeline"
)

// runView is the card about the file or folder chosen.
type runView struct {
	Poster, Art       string // Art is set when a poster belongs here, found or not
	Name, Sub, Folder string
	Facts             []pair
	Message           string // why nothing would be done, or could not be read
	Changes           []trackLine
	Notes             []string
	Profiles          []profileChoice
	Warn              []string
	Actions           []link
}

type profileChoice struct {
	Name, Href string
	On         bool
}

// runFile describes src under the chosen profile. videos are the files a run
// would take.
func (s *site) runFile(ctx context.Context, src string, chosen Profile, videos []string) *runView {
	r := &runView{Name: filepath.Base(src), Folder: filepath.Dir(src)}
	if len(videos) != 1 || videos[0] != src {
		r.Folder = src
		if len(videos) > 0 {
			r.Sub = fmt.Sprintf("%d video files. Each is checked, and those needing nothing are left alone.", len(videos))
		}
		r.Facts = []pair{{"Profile", chosen.Name}}
		return r
	}
	r.Art = "yes"
	if s.q.hub != nil {
		short, stop := context.WithTimeout(ctx, 3*time.Second)
		if i := s.q.hub.file(short, src); i != nil && i.Name != "" {
			file := r.Name
			r.Name, r.Poster, r.Sub = i.Name, i.Poster, file
			if i.Year > 0 {
				r.Name = fmt.Sprintf("%s (%d)", i.Name, i.Year)
			}
		}
		stop()
	}
	probe, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	info, err := s.q.tools.Probe(probe, src)
	if err != nil {
		r.Message = "Could not read this file: " + err.Error()
		r.Facts = []pair{{"Profile", chosen.Name}}
		return r
	}
	size := info.Size
	if size > 0 {
		r.Facts = append(r.Facts, pair{"Size", bytesText(size)})
	}
	if v := info.MainVideo(); v != nil {
		r.Facts = append(r.Facts, pair{"Video", strings.ToUpper(v.Codec) + " " + resolution(v.Width, v.Height)})
	}
	if d := time.Duration(info.Duration) * time.Second; d > 0 {
		r.Facts = append(r.Facts, pair{"Length", took(d)})
	}
	r.Facts = append(r.Facts, pair{"Profile", chosen.Name})
	cfg, err := chosen.config()
	if err != nil {
		return r
	}
	var ext []pipeline.ExternalSub
	if cfg.Subtitles.External != "ignore" {
		ext = pipeline.FindExternalSubs(src)
	}
	plan := pipeline.MakePlanWith(info, pipeline.ForSource(cfg, src), ext)
	if plan.Skip {
		r.Message = "Nothing to do: " + pipeline.SkipText(plan.SkipReason)
		return r
	}
	r.Changes, r.Notes = planChanges(plan, info)
	return r
}

// trackWords names a track in plain words, such as "English AC3 5.1".
func trackWords(s ffmpeg.Stream) string {
	codec := strings.ToUpper(s.Codec)
	if w := (map[string]string{"subrip": "SRT", "hdmv_pgs_subtitle": "PGS", "dvd_subtitle": "VobSub", "mov_text": "MP4 text"})[s.Codec]; w != "" {
		codec = w
	}
	words := []string{langWords(s.Lang), codec}
	if s.Type == "audio" {
		words = append(words, channelWords(s.Channels))
	}
	if s.Title != "" {
		words = append(words, "“"+s.Title+"”")
	}
	return strings.Join(words, " ")
}

func langWords(code string) string {
	if code == "" || code == "und" {
		return "Unknown language"
	}
	return lang.LanguageName(code)
}

func channelWords(n int) string {
	if w := (map[int]string{1: "mono", 2: "stereo", 6: "5.1", 8: "7.1"})[n]; w != "" {
		return w
	}
	return fmt.Sprintf("%d channel", n)
}

// planChanges says what a plan does to the video and each track, and what else
// it does.
func planChanges(p pipeline.Plan, info *ffmpeg.Info) (out []trackLine, notes []string) {
	lines := p.Describe()
	for _, line := range lines {
		if v, ok := strings.CutPrefix(line, "video: "); ok {
			what := trackKept
			if p.Video.Encode {
				what = trackChanged
			}
			out = append(out, trackLine{what, "Video", upperFirst(v)})
		}
	}
	for _, s := range info.Audio() {
		kept := false
		for _, a := range p.Audio {
			if a.SrcIndex != s.Index {
				continue
			}
			if a.Mode == pipeline.AudioCopy {
				out = append(out, trackLine{trackKept, "Audio", trackWords(s)})
				kept = true
				continue
			}
			// An encoded track beside the copied original is an extra one.
			what := trackChanged
			if slices.ContainsFunc(p.Audio, func(o pipeline.AudioOut) bool { return o.SrcIndex == s.Index && o.Mode == pipeline.AudioCopy }) {
				what = trackAdded
			}
			out = append(out, trackLine{what, "Audio", fmt.Sprintf("%s → %s %s %d kbps", trackWords(s), strings.ToUpper(a.OutCodec), strings.ToLower(a.OutLayout), a.BitrateK)})
			kept = true
		}
		if !kept {
			out = append(out, trackLine{trackRemoved, "Audio", trackWords(s)})
		}
	}
	for _, s := range info.Subtitles() {
		line := trackLine{trackRemoved, "Subtitles", trackWords(s)}
		if i := slices.IndexFunc(p.Subs, func(o pipeline.SubOut) bool { return o.SrcIndex == s.Index }); i >= 0 {
			line.What = trackKept
			if c := p.Subs[i].Convert; c != "" {
				line.What, line.Text = trackChanged, line.Text+" → "+strings.ToUpper(c)
			}
		}
		out = append(out, line)
	}
	for _, e := range p.ExtSubs {
		out = append(out, trackLine{trackAdded, "Subtitles", langWords(e.Lang) + ", from a file beside the video"})
	}
	// What Describe says of the video and tracks is above; the rest stays.
	for _, line := range lines {
		if strings.HasPrefix(line, "video: ") || strings.HasPrefix(line, "audio: ") || strings.HasPrefix(line, "subtitles: ") ||
			strings.HasPrefix(line, "external subtitles: embed ") {
			continue
		}
		notes = append(notes, upperFirst(line))
	}
	return out, notes
}

func upperFirst(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// runTmpl draws runView.
const runTmpl = `{{define "run"}}
<div class="card jobhead">
{{if .Art}}{{if .Poster}}<img src="{{.Poster}}" alt="">{{else}}<div class="noart"></div>{{end}}{{end}}
<div class="what">
<h2>{{.Name}}</h2>{{with .Sub}}<p class="note">{{.}}</p>{{end}}
<p class="note path">{{.Folder}}</p>
<dl class="facts">{{range .Facts}}<div><dt>{{.Key}}</dt><dd>{{.Value}}</dd></div>{{end}}</dl>
{{with .Profiles}}<div class="filters run-profiles">{{range .}}{{if .On}}<span class="pill on">{{.Name}}</span>{{else}}<a class="pill" href="{{.Href}}">Use profile {{.Name}}</a>{{end}}{{end}}</div>{{end}}
</div></div>
{{if or .Message .Changes .Notes}}<div class="card">
<h2>What will happen</h2>
{{with .Message}}<p class="message">{{.}}</p>{{end}}
{{with .Changes}}<ul class="changes">{{range .}}<li class="{{.What}}"><span class="what-tag">{{.What}}</span><span class="note">{{.Kind}}</span><span>{{.Text}}</span></li>{{end}}</ul>{{end}}
{{range .Notes}}<p class="note">{{.}}</p>{{end}}
</div>{{end}}
{{range .Warn}}<p class="run-warn">{{.}}</p>{{end}}
{{with .Actions}}<div class="actions run-actions">{{range .}}<a class="btn {{.Kind}}" href="{{.Href}}">{{.Text}}</a>{{end}}</div>{{end}}
{{end}}`

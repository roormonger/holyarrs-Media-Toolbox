package main

// The page behind a job's Log button: what the job was, what it did to each
// file, and the log itself underneath.

import (
	"cmp"
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

type jobDetail struct {
	Poster, Name, Sub string
	State, Message    string
	Running           bool // queued or running: the page reloads itself
	Percent           int
	Stats             string
	Facts             []pair
	Files             []fileDetail
	Log               []string
	Open              bool // the log starts open, when it is what explains the job
}

type fileDetail struct {
	Name, Note    string // Note is why there is no result, or where it went
	State         string // set when the job's videos end differently
	Size, Change  string
	Took          string
	Rows          []property
	Tracks        []trackLine
	Before, After []string // audio, for a job recorded without the track list
}

// property is one property of a file, before and after.
type property struct{ Key, Before, After string }

func (c property) Same() bool { return c.Before == c.After }

// trackLine is what became of one audio or subtitle track.
type trackLine struct {
	What, Kind, Text string
}

// What a track line says.
const (
	trackKept    = "kept"
	trackRenamed = "renamed"
	trackChanged = "changed"
	trackRemoved = "removed"
	trackAdded   = "added"
)

// compareTracks pairs the tracks of a source with those of the result. Each
// pass is looser than the one before, so the closest tracks are paired first.
func compareTracks(before, after []Track) (out []trackLine, reordered bool) {
	to := make([]int, len(before))
	for i := range to {
		to[i] = -1
	}
	taken := make([]bool, len(after))
	for _, same := range []func(a, b Track) bool{
		func(a, b Track) bool { return a.Lang == b.Lang && a.Format == b.Format && a.Name == b.Name },
		func(a, b Track) bool { return a.Lang == b.Lang && a.Format == b.Format },
		func(a, b Track) bool { return a.Format == b.Format && a.Name == b.Name },
		func(a, b Track) bool { return a.Lang == b.Lang },
	} {
		for i, a := range before {
			if to[i] >= 0 {
				continue
			}
			for k, b := range after {
				if !taken[k] && a.Kind == b.Kind && same(a, b) {
					to[i], taken[k] = k, true
					break
				}
			}
		}
	}
	last := map[string]int{}
	for i, a := range before {
		k := to[i]
		if k < 0 {
			out = append(out, trackLine{trackRemoved, a.Kind, a.String()})
			continue
		}
		b := after[k]
		if at, seen := last[a.Kind]; seen && k < at {
			reordered = true
		}
		last[a.Kind] = k
		switch {
		case a.Lang != b.Lang || a.Format != b.Format:
			out = append(out, trackLine{trackChanged, a.Kind, a.String() + " → " + b.String()})
		case a.Name != b.Name:
			out = append(out, trackLine{trackRenamed, a.Kind, fmt.Sprintf("%s %s: “%s” → “%s”", a.Lang, a.Format, a.Name, b.Name)})
		default:
			out = append(out, trackLine{trackKept, a.Kind, b.String()})
		}
	}
	for k, b := range after {
		if !taken[k] {
			out = append(out, trackLine{trackAdded, b.Kind, b.String()})
		}
	}
	// Audio first, and what changed before what stayed.
	rank := map[string]int{trackRemoved: 0, trackChanged: 1, trackRenamed: 2, trackAdded: 3, trackKept: 4}
	slices.SortStableFunc(out, func(a, b trackLine) int {
		return cmp.Or(strings.Compare(a.Kind, b.Kind), rank[a.What]-rank[b.What])
	})
	return out, reordered
}

func detailOf(f FileResult) fileDetail {
	d := fileDetail{Name: f.Name, Change: change(f.Before.Size, f.After.Size),
		Size: bytesText(f.Before.Size) + " → " + bytesText(f.After.Size),
		Took: took(time.Duration(f.Seconds) * time.Second)}
	if f.Out != "" && f.Out != f.Name {
		d.Note = "Saved as " + f.Out
	}
	rate := func(n int64) string {
		if n <= 0 {
			return ""
		}
		return fmt.Sprintf("%.1f Mb/s", float64(n)/1e6)
	}
	for _, c := range []property{
		{"Video", f.Before.Video, f.After.Video},
		{"Container", f.Before.Container, f.After.Container},
		{"Bitrate", rate(f.Before.BitRate), rate(f.After.BitRate)},
	} {
		if c.Before != "" || c.After != "" {
			d.Rows = append(d.Rows, c)
		}
	}
	d.Rows = append(d.Rows, property{"Tracks removed", "", removed(f.AudioRemoved, f.SubsRemoved)})
	if f.Chapters > 0 {
		d.Rows = append(d.Rows, property{"Chapters renamed", "", fmt.Sprint(f.Chapters)})
	}
	if len(f.Before.Tracks) == 0 && len(f.After.Tracks) == 0 {
		d.Before, d.After = f.Before.Audio, f.After.Audio
		d.Rows = append(d.Rows, property{"Subtitles", fmt.Sprint(f.Before.Subtitles), fmt.Sprint(f.After.Subtitles)})
		return d
	}
	var reordered bool
	d.Tracks, reordered = compareTracks(f.Before.Tracks, f.After.Tracks)
	if reordered {
		d.Rows = append(d.Rows, property{"Track order", "", "changed"})
	}
	return d
}

// detail gathers a job's page. A pack's videos are jobs of their own, all
// shown on the pack's page.
func (s *site) detail(ctx context.Context, j Job, all []Job) *jobDetail {
	if j.Info == nil && j.Src != "" && s.q.hub != nil {
		// An older record: ask again, but don't keep the page waiting.
		short, stop := context.WithTimeout(ctx, 3*time.Second)
		j.Info = s.q.hub.file(short, j.Src)
		stop()
	}
	d := &jobDetail{Name: j.Title, State: j.State, Message: j.Message, Running: j.active(), Log: j.Log,
		Open: j.State == stateFailed}
	if i := j.Info; i != nil {
		d.Name, d.Poster = cmp.Or(i.Name, j.Title), i.Poster
		if i.Year > 0 {
			d.Sub = fmt.Sprint(i.Year)
		}
	}
	it := queueItemOf(j, time.Now())
	if it.Sub != "" {
		d.Sub = it.Sub
	}
	if j.State == stateRunning {
		d.Percent, d.Stats = it.Percent, it.Stats
	} else if j.State == stateQueued && !j.open(time.Now()) {
		d.Message = j.hoursNote()
	}

	results := slices.Clone(j.Results)
	for _, f := range j.Results {
		d.Files = append(d.Files, detailOf(f))
	}
	if j.Pack {
		for _, c := range all {
			if c.Parent != j.ID {
				continue
			}
			results = append(results, c.Results...)
			for _, f := range c.Results {
				d.Files = append(d.Files, detailOf(f))
			}
			if len(c.Results) == 0 {
				d.Files = append(d.Files, fileDetail{Name: filepath.Base(c.Part), State: c.State, Note: c.Message})
			}
			d.Log = append(d.Log, c.Log...)
		}
	}
	if len(d.Files) == 1 && d.Files[0].Name == "" {
		d.Files = nil
	}

	fact := func(key, value string) {
		if value != "" {
			d.Facts = append(d.Facts, pair{key, value})
		}
	}
	var before, after int64
	for _, f := range results {
		before, after = before+f.Before.Size, after+f.After.Size
	}
	if before > 0 {
		fact("Size", bytesText(before)+" → "+bytesText(after))
		saved := bytesText(before - after)
		if after > before {
			saved = bytesText(after-before) + " more"
		}
		fact("Saved", saved+" ("+change(before, after)+")")
	}
	if !j.Started.IsZero() && !j.Finished.IsZero() {
		fact("Took", cmp.Or(took(j.Finished.Sub(j.Started)), "under a second"))
	}
	when := func(t time.Time) string {
		if t.IsZero() {
			return ""
		}
		return t.Format("2 Jan, 3:04 PM")
	}
	fact("Finished", when(j.Finished))
	if j.Finished.IsZero() {
		fact("Added", when(j.Created))
	}
	if j.Profile != nil {
		fact("Profile", j.Profile.Name)
	}
	fact("Started by", rowsOf(j)[0].How)
	return d
}

// detailTmpl draws jobDetail.
const detailTmpl = `{{define "detail"}}
<div class="card jobhead">
{{if .Poster}}<img src="{{.Poster}}" alt="">{{else}}<div class="noart"></div>{{end}}
<div class="what">
<div class="card-head"><div><h2>{{.Name}}</h2>{{with .Sub}}<p class="note">{{.}}</p>{{end}}</div><span class="chip {{tone .State}}">{{.State}}</span></div>
{{with .Message}}<p class="message">{{.}}</p>{{end}}
{{if eq .State "running"}}<div class="progress"><progress max="100" value="{{.Percent}}"></progress><span class="note">{{.Percent}}%</span></div><p class="note">{{.Stats}}</p>{{end}}
<dl class="facts">{{range .Facts}}<div><dt>{{.Key}}</dt><dd>{{.Value}}</dd></div>{{end}}</dl>
</div></div>
{{range .Files}}<div class="card jobfile">
<div class="card-head"><strong>{{.Name}}</strong>{{if .State}}<span class="chip {{tone .State}}">{{.State}}</span>{{end}}</div>
{{with .Note}}<p class="note">{{.}}</p>{{end}}
{{if .Rows}}<p><b>{{.Size}}</b> <span class="note">{{.Change}}{{with .Took}} · took {{.}}{{end}}</span></p>
<dl>{{range .Rows}}<dt>{{.Key}}</dt><dd>{{if .Same}}{{.After}} <span class="note">(unchanged)</span>{{else if .Before}}{{.Before}} → {{.After}}{{else}}{{.After}}{{end}}</dd>{{end}}</dl>{{end}}
{{if .Tracks}}<ul class="changes">{{range .Tracks}}<li class="{{.What}}"><span class="what-tag">{{.What}}</span><span class="note">{{.Kind}}</span><span>{{.Text}}</span></li>{{end}}</ul>{{end}}
{{if or .Before .After}}<div class="ba"><div><h4>Audio before</h4>{{range .Before}}<p>{{.}}</p>{{end}}</div><div><h4>Audio after</h4>{{range .After}}<p>{{.}}</p>{{end}}</div></div>{{end}}
</div>{{end}}
{{if .Log}}{{if .Running}}<div class="card"><h2>Log</h2><pre>{{range .Log}}{{.}}
{{end}}</pre></div>{{else}}<details class="card joblog"{{if .Open}} open{{end}}><summary>Log ({{len .Log}} lines)</summary><pre>{{range .Log}}{{.}}
{{end}}</pre></details>{{end}}{{end}}
{{end}}`

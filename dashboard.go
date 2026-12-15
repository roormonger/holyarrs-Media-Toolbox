package main

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"time"
)

type dashboard struct {
	Recent         []slide
	Since          string
	AtOnce         int
	Fewer          int // 0 hides the button
	More           int
	SpaceSaved     string
	SpaceUnit      string
	Charts         []donut
	Queue          []queueItem
	InUse, Waiting int
	Filters        []link
	Rows           []row
	CanClear       bool
	Hidden         int
	Processing     string
}

type pair struct{ Key, Value string }

// donut is a two part ring with its key underneath. The ring is one whole
// circle with the first wedge's arc over it, parted by two straight cuts:
// dashed circles leave a ragged edge where the circle's path starts.
type donut struct {
	Title  string
	Wedges []wedge
	Total  int
	Whole  wedge   // the circle underneath; no colour when there is nothing
	Arc    string  // path of the first wedge when both have a share
	Turn   float64 // degrees round to where the arc ends
}

type wedge struct {
	Label, Colour string
	Value         int
}

// ring lays out two wedges. A small share is widened enough to still be seen.
func ring(title string, a, b wedge) donut {
	const least, r = 2.5, 49
	d := donut{Title: title, Wedges: []wedge{a, b}, Total: a.Value + b.Value, Whole: b}
	switch {
	case a.Value > 0 && b.Value > 0:
		share := min(max(100*float64(a.Value)/float64(d.Total), least), 100-least)
		d.Turn = share * 3.6
		sin, cos := math.Sincos(d.Turn * math.Pi / 180)
		large := 0
		if share > 50 {
			large = 1
		}
		d.Arc = fmt.Sprintf("M60 %d A%d %d 0 %d 1 %.3f %.3f", 60-r, r, r, large, 60+r*sin, 60-r*cos)
	case a.Value > 0:
		d.Whole = a
	case b.Value == 0:
		d.Whole = wedge{}
	}
	return d
}

type slide struct {
	Recent
	Sub, Saved    string
	Before, After []pair
	Sound, Result []string
}

// row is one line of the completed jobs table.
type row struct {
	ID                   int
	Poster, File, Sub    string
	Profile, How         string
	State                string
	Size, Change         string
	Removed, Took, Ended string
	Removable            bool
	protocol, kind       string
	before, after        int64
}

const rowsShown = 100

var filters = []struct {
	key, text string
	keep      func(row) bool
}{
	{"torrent", "Torrent", func(r row) bool { return r.protocol == "torrent" }},
	{"usenet", "Usenet", func(r row) bool { return r.protocol == "usenet" }},
	{"movie", "Movie", func(r row) bool { return r.kind == "movie" }},
	{"show", "Show", func(r row) bool { return r.kind == "show" }},
	{"smaller", "Smaller", func(r row) bool { return r.after > 0 && r.after < r.before }},
	{"larger", "Larger", func(r row) bool { return r.after > r.before }},
	{"failed", "Failed", func(r row) bool { return r.State == stateFailed }},
}

func mediaLines(m Media) []pair {
	return []pair{{"Size", bytesText(m.Size)}, {"Container", m.Container}, {"Video", m.Video},
		{"Bitrate", fmt.Sprintf("%.1f Mb/s overall", float64(m.BitRate)/1e6)}, {"Subtitles", fmt.Sprint(m.Subtitles)}}
}

func took(d time.Duration) string {
	s := int(d.Seconds())
	switch {
	case s <= 0:
		return ""
	case s < 60:
		return fmt.Sprintf("%ds", s)
	case s < 3600:
		return fmt.Sprintf("%dm %ds", s/60, s%60)
	}
	return fmt.Sprintf("%dh %dm", s/3600, s/60%60)
}

func removed(audio, subs int) string {
	var parts []string
	if audio > 0 {
		parts = append(parts, fmt.Sprintf("%d audio", audio))
	}
	if subs > 0 {
		parts = append(parts, fmt.Sprintf("%d subtitle", subs))
	}
	if len(parts) == 0 {
		return "none"
	}
	return strings.Join(parts, " · ")
}

// rowsOf is a finished job in the table: a line for each file it re-made, or
// one saying why it made none.
func rowsOf(j Job) []row {
	base := row{ID: j.ID, File: j.Title, Sub: j.Message, State: j.State, Removed: "",
		Removable: j.Ready == "", protocol: j.Protocol, kind: j.Kind}
	if j.Profile != nil {
		base.Profile = j.Profile.Name
	}
	switch {
	case j.download():
		base.How = "Automatic"
		if j.RuleName != "" {
			base.How += " · " + j.RuleName
		}
		base.How += " · from " + j.Title
	case j.RuleName != "":
		base.How = "Manual · " + j.RuleName
	default:
		base.How = "Manual"
	}
	if j.Info != nil {
		base.Poster = j.Info.Poster
	}
	if !j.Finished.IsZero() {
		base.Ended = j.Finished.Format("2 Jan, 3:04 PM")
	}
	if len(j.Results) == 0 {
		if !j.Started.IsZero() {
			base.Took = took(j.Finished.Sub(j.Started))
		}
		return []row{base}
	}
	var out []row
	for _, f := range j.Results {
		r := base
		r.File, r.Sub = f.Name, f.Out
		if j.State == stateFailed {
			r.Sub = j.Message
		}
		if base.kind == "" {
			r.kind = "movie"
			if episodeTag.MatchString(f.Name) {
				r.kind = "show"
			}
		}
		r.before, r.after = f.Before.Size, f.After.Size
		r.Size = bytesText(f.Before.Size) + " → " + bytesText(f.After.Size)
		r.Change = change(f.Before.Size, f.After.Size)
		r.Removed = removed(f.AudioRemoved, f.SubsRemoved)
		r.Took = took(time.Duration(f.Seconds) * time.Second)
		out = append(out, r)
	}
	return out
}

// dashboard draws the first tab, with the completed table held to one filter.
func (s *site) dashboard(filter string) (int, []byte) {
	sum := s.q.stats.snapshot()
	n := s.q.rules.atOnce(s.q.set.AtOnce)
	d := &dashboard{AtOnce: n, Processing: "New downloads are matched to your auto jobs."}
	if !s.q.rules.anyAuto() {
		d.Processing = "No auto job is on, so new downloads are left alone. Add one on the Jobs tab."
	}
	if n > 1 {
		d.Fewer = n - 1
	}
	if n < atOnceMax {
		d.More = n + 1
	}
	for _, r := range sum.Recent {
		var sub []string
		if r.Year > 0 {
			sub = append(sub, fmt.Sprint(r.Year))
		}
		if r.Episode != "" {
			sub = append(sub, r.Episode)
		}
		d.Recent = append(d.Recent, slide{Recent: r, Sub: strings.Join(sub, " · "),
			Saved:  bytesText(r.Before.Size-r.After.Size) + " (" + change(r.Before.Size, r.After.Size) + ")",
			Before: mediaLines(r.Before), After: mediaLines(r.After), Sound: r.Before.Audio, Result: r.After.Audio})
	}
	d.SpaceSaved, d.SpaceUnit, _ = strings.Cut(bytesText(sum.Saved), " ")
	d.Charts = []donut{
		ring("Processed", wedge{Label: "Movies", Colour: "c1", Value: sum.Movies}, wedge{Label: "Episodes", Colour: "c2", Value: sum.Shows}),
		ring("Tracks removed", wedge{Label: "Audio", Colour: "c3", Value: sum.Audio}, wedge{Label: "Subtitles", Colour: "c4", Value: sum.Subs}),
	}

	var keep func(row) bool
	for _, f := range filters {
		l := link{Text: f.text, Href: "show-" + f.key + ".html"}
		if f.key == filter {
			keep, l.Href, l.Kind = f.keep, "index.html", "on"
		}
		d.Filters = append(d.Filters, l)
	}
	jobs := s.q.snapshot()
	var running []Job
	for _, j := range jobs {
		if j.active() {
			// The one running comes first, then the queue in its order.
			if j.State == stateQueued && !inWindow(j.From, j.To, time.Now()) {
				j.Message = "waiting for " + j.From
			}
			running = append(running, j)
			continue
		}
		if j.Ready == "" {
			d.CanClear = true
		}
		for _, r := range rowsOf(j) {
			if keep == nil || keep(r) {
				d.Rows = append(d.Rows, r)
			}
		}
	}
	slices.Reverse(running)
	slices.SortStableFunc(running, func(a, b Job) int {
		return strings.Compare(b.State, a.State) // running before queued
	})
	for _, j := range running {
		it := queueItemOf(j, time.Now())
		if it.Running {
			d.InUse++
		} else {
			d.Waiting++
		}
		d.Queue = append(d.Queue, it)
	}
	if len(d.Rows) > rowsShown {
		d.Hidden = len(d.Rows) - rowsShown
		d.Rows = d.Rows[:rowsShown]
	}
	v := view{Tab: "dash", Title: "Dashboard", Dash: d, Refresh: 30}
	if len(d.Queue) > 0 {
		v.Refresh = 5
	}
	return s.render(v)
}

const dashTmpl = `{{define "dash"}}
<div class="dash">
<section class="card recent"><h2>Recent transcodes</h2>
{{range $i, $r := .Recent}}<article class="slide" data-slide{{if $i}} hidden{{end}}>
<figure>{{if $r.Poster}}<img src="{{$r.Poster}}" alt="">{{else}}<div class="noart"></div>{{end}}<figcaption><span class="note">Saved</span><b>{{$r.Saved}}</b></figcaption></figure>
<div><h3 title="{{$r.Title}}">{{$r.Title}}</h3><p class="note sub">{{$r.Sub}}</p><p class="overview">{{$r.Overview}}</p>
<div class="ba">
<div><h4>Before</h4><dl>{{range $r.Before}}<dt>{{.Key}}</dt><dd>{{.Value}}</dd>{{end}}<dt>Audio</dt>{{template "audio" $r.Sound}}</dl></div>
<div><h4>After</h4><dl>{{range $r.After}}<dt>{{.Key}}</dt><dd>{{.Value}}</dd>{{end}}<dt>Audio</dt>{{template "audio" $r.Result}}</dl></div>
</div></div></article>
{{else}}<p class="note empty">Nothing has been transcoded yet.</p>{{end}}
{{if gt (len .Recent) 1}}<div class="pager"><button type="button" data-go="-1" aria-label="Previous">&lsaquo;</button><span id="dots">{{range .Recent}}<i></i>{{end}}</span><button type="button" data-go="1" aria-label="Next">&rsaquo;</button></div>{{end}}
</section>
<div class="tiles">
<section class="card tile"><h2>Jobs at once</h2><p class="stepper">{{if .Fewer}}<a class="btn" href="atonce-{{.Fewer}}.html" aria-label="One fewer">&minus;</a>{{else}}<span class="btn"></span>{{end}}<b>{{.AtOnce}}</b>{{if .More}}<a class="btn" href="atonce-{{.More}}.html" aria-label="One more">+</a>{{else}}<span class="btn"></span>{{end}}</p></section>
<section class="card tile"><h2>Space saved</h2><p class="saved"><b>{{.SpaceSaved}}</b><span>{{.SpaceUnit}}</span></p></section>
{{range .Charts}}<section class="card tile chart"><h2>{{.Title}}</h2>
<div class="ring"><svg viewBox="0 0 120 120" role="img" aria-label="{{.Title}}">
{{with .Whole}}{{if .Colour}}<circle class="{{.Colour}}" cx="60" cy="60" r="49"><title>{{.Label}}: {{.Value}}</title></circle>{{else}}<circle class="none" cx="60" cy="60" r="49"/>{{end}}{{end}}
{{if .Arc}}{{$arc := .Arc}}{{with index .Wedges 0}}<path class="{{.Colour}}" d="{{$arc}}"><title>{{.Label}}: {{.Value}}</title></path>{{end}}<line class="cut" x1="60" y1="0" x2="60" y2="23"/><line class="cut" x1="60" y1="0" x2="60" y2="23" transform="rotate({{.Turn}} 60 60)"/>{{end}}
</svg></div>
<dl class="key">{{range .Wedges}}<dt><i class="{{.Colour}}"></i>{{.Label}}</dt><dd>{{.Value}}</dd>{{end}}<dt class="total"><i></i>Total</dt><dd class="total">{{.Total}}</dd></dl>
</section>
{{end}}</div>
</div>

<h2>Jobs</h2>
<p class="note">{{.Processing}}</p>
<p class="note">{{.InUse}} of {{.AtOnce}} slots in use · {{.Waiting}} waiting.</p>
<div class="queue">
{{range .Queue}}<article class="card job{{if .Running}} running{{end}}">
{{if .Poster}}<img src="{{.Poster}}" alt="">{{else}}<div class="noart"></div>{{end}}
<div class="what">
<div class="card-head"><strong>{{.Title}}</strong><span class="chip {{if .Running}}red{{else}}wait{{end}}">{{if .Running}}running{{else}}queued{{end}}</span></div>
{{with .Sub}}<p class="note">{{.}}</p>{{end}}
{{if .Running}}<div class="progress"><progress max="100" value="{{.Percent}}"></progress><span class="note">{{.Percent}}%</span></div>{{end}}
{{with .File}}<p class="name">{{.}}</p>{{end}}
<p class="note">{{.Stats}}</p>
<div class="actions"><a class="btn" href="job-{{.ID}}.html">Log</a><a class="btn destructive" href="cancel-{{.ID}}.html">Cancel</a></div>
</div>
</article>{{else}}<div class="card empty note">Nothing is being downloaded or processed, and the queue is empty.</div>{{end}}
</div>

<div class="head"><h2>Completed jobs</h2>{{if .CanClear}}<a class="btn" href="clear.html">Clear completed</a>{{end}}</div>
<div class="filters">{{range .Filters}}<a class="pill {{.Kind}}" href="{{.Href}}">{{.Text}}</a>{{end}}</div>
<div class="card table"><table>
<thead><tr><th>File</th><th>Profile</th><th>Status</th><th>Result</th><th>Tracks removed</th><th>Took</th><th>Finished</th><th></th></tr></thead>
<tbody>{{range .Rows}}<tr>
<td class="file">{{if .Poster}}<img src="{{.Poster}}" alt="" loading="lazy">{{end}}<div><b>{{.File}}</b><span class="note">{{.Sub}}</span></div></td>
<td>{{.Profile}}<span class="note">{{.How}}</span></td>
<td><span class="chip {{tone .State}}">{{.State}}</span></td>
<td>{{.Size}}{{if .Change}}<span class="note">{{.Change}}</span>{{end}}</td>
<td>{{.Removed}}</td><td>{{.Took}}</td><td>{{.Ended}}</td>
<td class="acts"><a class="btn" href="job-{{.ID}}.html">Log</a>{{if .Removable}}<a class="btn" href="drop-{{.ID}}.html">Remove</a>{{end}}</td>
</tr>{{else}}<tr><td colspan="8" class="note">Nothing here.</td></tr>{{end}}</tbody>
</table></div>
{{if .Hidden}}<p class="note">{{.Hidden}} older lines are not shown.</p>{{end}}
<script>
// The page reloads itself, so the card on show is kept in the address.
const slides = [...document.querySelectorAll('[data-slide]')], dots = [...document.querySelectorAll('#dots i')]
let at = Math.min(Number(location.hash.slice(1).split('.')[0]) || 0, Math.max(slides.length - 1, 0))
const show = () => {
	slides.forEach((s, i) => { s.hidden = i !== at })
	dots.forEach((d, i) => d.classList.toggle('on', i === at))
}
const shut = (keep) => { for (const d of document.querySelectorAll('details[open]')) if (!d.contains(keep)) d.open = false }
addEventListener('click', (e) => shut(e.target))
addEventListener('keydown', (e) => { if (e.key === 'Escape') shut() })
for (const b of document.querySelectorAll('[data-go]')) b.onclick = () => {
	shut()
	at = (at + Number(b.dataset.go) + slides.length) % slides.length
	window.slideAt = at
	location.replace('#' + at + '.' + Math.round(scrollY))
	show()
}
window.slideAt = at
show()
</script>
{{end}}
{{define "audio"}}<dd class="tracks">{{if gt (len .) 2}}<span>{{index . 0}}</span><details><summary>All {{len .}} tracks</summary><ul>{{range .}}<li>{{.}}</li>{{end}}</ul></details>{{else}}{{range .}}<span>{{.}}</span>{{end}}{{end}}</dd>{{end}}`

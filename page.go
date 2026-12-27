package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
)

// A plugin page cannot send forms or call the plugin from a script, so every
// choice is a link to a page name, and the page is made here. A form hands its
// values over the same way: a script puts them in the next page's name.

// root is a folder the plugin was given that manual jobs can use.
type root struct {
	Name  string
	Path  string
	Write bool
}

type site struct {
	q     *jobs
	roots []root

	mu    sync.Mutex
	paths []string // page names carry an index into this
	// probes are the files the blocked page has read.
	probes map[string]probed
	// drafts are job forms left to choose a folder, by number, oldest first.
	drafts map[int]map[string]string
	draftN int
	index  index // names for the search on "Run a file now"

	restoring sync.Mutex // one original put back at a time
	bulk      bulk       // a folder being put back, under mu
	bulkWait  sync.WaitGroup

	// blocked is how many imports wait for a fix, for the tab; titled is the
	// count in the titles HolyArrs has, under countMu.
	blocked atomic.Int32
	countMu sync.Mutex
	titled  int
}

// draftMax is how many forms waiting on a folder are kept.
const draftMax = 20

// keepDraft holds the values of a job form while a folder is chosen.
func (s *site) keepDraft(v map[string]string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.drafts == nil {
		s.drafts = map[int]map[string]string{}
	}
	s.draftN++
	s.drafts[s.draftN] = v
	delete(s.drafts, s.draftN-draftMax)
	return s.draftN
}

func (s *site) draft(id string) (map[string]string, int, bool) {
	n, err := strconv.Atoi(id)
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.drafts[n]
	return maps.Clone(v), n, err == nil && ok
}

// id is the short name a path has in page addresses.
func (s *site) id(path string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if i := slices.Index(s.paths, path); i >= 0 {
		return i
	}
	s.paths = append(s.paths, path)
	return len(s.paths) - 1
}

func (s *site) path(id string) (string, bool) {
	n, err := strconv.Atoi(id)
	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil || n < 0 || n >= len(s.paths) {
		return "", false
	}
	return s.paths[n], true
}

func (s *site) writable(path string) bool {
	for _, r := range s.roots {
		if rel, err := filepath.Rel(r.Path, path); r.Write && err == nil && filepath.IsLocal(rel) {
			return true
		}
	}
	return false
}

type link struct {
	Text, Href, Note string
	Button           bool   // an action, not a folder to open
	Kind             string // a button's look: primary, destructive or plain
	Icon             string // of a row: folder or video
}

type view struct {
	Tab     string // dash, jobs, trash, profiles or blocked
	Dash    *dashboard
	Editor  *editor
	Prefs   *prefsForm
	Blocked *blockedView
	Count   int // blocked imports, for the tab
	Edit    *tracksView
	Home    bool // the title page opened without a title
	Sizes   bool // the Largest files list
	Detail  *jobDetail
	Run     *runView
	Bin     *trashView
	Find    bool // the search box
	Error   string
	Cards   []card
	Form    *form
	Title   string
	Lines   []string
	Links   []link
	Jobs    []Job
	Log     []string
	Refresh int    // seconds; 0 is not at all
	Go      string // leave at once for this page
}

// Back, Actions and Rows split the links into the way back, the buttons and the
// list of places to open.
func (v view) Back() []link {
	return v.pick(isBack)
}
func (v view) Actions() []link {
	return v.pick(func(l link) bool { return l.Button })
}
func (v view) Rows() []link {
	return v.pick(func(l link) bool { return !l.Button && !isBack(l) })
}
func (v view) pick(want func(link) bool) []link {
	var out []link
	for _, l := range v.Links {
		if want(l) {
			out = append(out, l)
		}
	}
	return out
}

func isBack(l link) bool {
	return !l.Button && (l.Href == back.Href || l.Href == jobsBack.Href || l.Text == "Up" || strings.HasPrefix(l.Text, "Back to ") || l.Href == profilesBack.Href || strings.HasPrefix(l.Href, "srcback-"))
}

// tone is the colour of a job state's chip.
func tone(state string) string {
	switch state {
	case stateRunning:
		return "red"
	case stateQueued:
		return "wait"
	case stateDone:
		return "ok"
	case stateFailed:
		return "fail"
	}
	return ""
}

var pageTmpl = template.Must(template.New("p").Funcs(template.FuncMap{
	"style":   func() template.CSS { return pageStyle },
	"tone":    tone,
	"brand":   brand,
	"percent": func(f float64) int { return int(f * 100) },
	"life":    func() int { return pageLife },
	"fxrow":   fxrow,
	"fxcard":  fxcard,
	"kinds":   func() []string { return []string{"audio", "subs"} },
}).Parse(`<!doctype html>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
{{if .Go}}<meta http-equiv="refresh" content="0; url={{.Go}}">{{else if .Refresh}}<script>
// A reload starts at the top, so the place is kept in the address as card.scroll.
history.scrollRestoration = 'manual'
const top0 = Number(location.hash.slice(1).split('.')[1]) || 0
addEventListener('DOMContentLoaded', () => scrollTo(0, top0))
// An open dropdown holds the reload off, so it is not shut while being read.
// The trash's file lists don't: they must show how putting back is going.
const reload = () => {
	if (window.expired) return
	if (document.querySelector('details[open]:not(.bin-files)')) return setTimeout(reload, 1000)
	location.replace('#' + (window.slideAt || 0) + '.' + Math.round(scrollY))
	location.reload()
}
setTimeout(reload, {{.Refresh}} * 1000)
</script>{{end}}
<script>
// HolyArrs gives light or dark in the address and in a message. The frame's name keeps it between our pages,
// in the object HolyArrs puts its own theme in (which its script reads from here).
const named = () => { try { const o = JSON.parse(window.name); if (o && typeof o === 'object') return o } catch (e) {} return window.name ? { theme: window.name } : {} }
;(function () {
	const set = (t) => {
		if (t !== 'light' && t !== 'dark') return
		document.documentElement.dataset.theme = t
		const kept = named()
		if (!kept.holyarrsTheme) { kept.theme = t; window.name = JSON.stringify(kept) }
	}
	set(new URLSearchParams(location.search).get('theme') || named().theme)
	addEventListener('message', (e) => { if (e.source === parent) set(e.data?.theme) })
})()
{{template "expiry" life}}
</script>
<style>{{style}}</style>
{{if .Tab}}<nav class="seg"><a href="index.html"{{if eq .Tab "dash"}} class="on" aria-current="page"{{end}}>Dashboard</a><a href="jobs.html"{{if eq .Tab "jobs"}} class="on" aria-current="page"{{end}}>Jobs</a><a href="profiles.html"{{if eq .Tab "profiles"}} class="on" aria-current="page"{{end}}>Profiles</a><a href="blocked.html"{{if eq .Tab "blocked"}} class="on" aria-current="page"{{end}}>Blocked imports{{if .Count}} ({{.Count}}){{end}}</a><a href="sizes.html"{{if eq .Tab "sizes"}} class="on" aria-current="page"{{end}}>Largest files</a><a href="trash.html"{{if eq .Tab "trash"}} class="on" aria-current="page"{{end}}>Trash</a><a href="settings.html"{{if eq .Tab "settings"}} class="on" aria-current="page"{{end}}>Settings</a></nav>{{end}}
<main{{if .Dash}} class="broad"{{end}}>
{{range .Back}}<div><a class="back" href="{{.Href}}">{{.Text}}</a></div>{{end}}
<h1>{{.Title}}</h1>
{{if .Error}}<p class="error" role="alert">{{.Error}}</p>{{end}}
{{range .Lines}}<p>{{.}}</p>{{end}}
{{with .Actions}}<div class="actions">{{range .}}<a class="btn {{.Kind}}" href="{{.Href}}">{{.Text}}</a>{{if .Note}}<span class="note">{{.Note}}</span>{{end}}{{end}}</div>{{end}}
{{if .Find}}{{template "find"}}{{end}}
{{with .Rows}}<div class="card list">{{range .}}<a{{with .Icon}} class="{{.}}"{{end}} href="{{.Href}}">{{.Text}}<span class="note">{{.Note}}</span></a>{{end}}</div>{{end}}
{{range .Cards}}<div class="card">
<div class="card-head"><strong>{{.Title}}</strong>{{if .Tag}}<span class="chip ok">{{.Tag}}</span>{{end}}</div>
<p class="note">{{.Text}}</p>
<div class="actions">{{range .Links}}<a class="btn {{.Kind}}" href="{{.Href}}">{{.Text}}</a>{{end}}</div>
</div>{{end}}
{{with .Form}}{{template "form" .}}{{end}}
{{with .Prefs}}{{template "settings" .}}{{end}}
{{with .Editor}}{{template "rule" .}}{{end}}
{{with .Bin}}{{template "bin" .}}{{end}}{{with .Blocked}}{{template "blocked" .}}{{end}}{{with .Edit}}{{template "edit" .}}{{end}}{{if .Home}}{{template "titlehome"}}{{end}}{{if .Sizes}}{{template "sizes"}}{{end}}
{{with .Run}}{{template "run" .}}{{end}}{{with .Dash}}{{template "dash" .}}{{end}}{{with .Detail}}{{template "detail" .}}{{end}}
{{if .Log}}<div class="card"><pre>{{range .Log}}{{.}}
{{end}}</pre></div>{{end}}
</main>
<script>
// The search a file was opened from, for the way back to it.
if (location.hash.startsWith('#q=')) document.querySelectorAll('a.back[href="roots.html"]').forEach((a) => { a.hash = location.hash })
</script>
` + formTmpl + ruleTmpl + dashTmpl + blockedTmpl + fxShared + titleTmpl + showTmpl + findTmpl + detailTmpl + runTmpl + trashTmpl + sizesTmpl + settingsTmpl + expiryScript))

func (s *site) render(v view) (int, []byte) {
	if v.Tab == "" && v.Go == "" {
		v.Tab = "dash"
	}
	v.Count = int(s.blocked.Load())
	var b bytes.Buffer
	if err := pageTmpl.Execute(&b, v); err != nil {
		return http.StatusInternalServerError, nil
	}
	return http.StatusOK, b.Bytes()
}

var back = link{Text: "Back to dashboard", Href: "index.html"}

// file answers for one page name.
func (s *site) file(ctx context.Context, name string) (int, []byte) {
	if posterName.MatchString(name) {
		return s.poster(name)
	}
	if script, ok := strings.CutSuffix(name, ".js"); ok {
		if request, ok := strings.CutPrefix(script, "fix/"); ok {
			return s.fixRequest(ctx, request)
		}
		if request, ok := strings.CutPrefix(script, "tx/"); ok {
			return s.editRequest(ctx, request)
		}
		if request, ok := strings.CutPrefix(script, "ep/"); ok {
			return s.episodeRequest(ctx, request)
		}
		if request, ok := strings.CutPrefix(script, "peek/"); ok {
			return s.peekRequest(ctx, request)
		}
		if request, ok := strings.CutPrefix(script, "bulk/"); ok {
			return s.bulkRequest(ctx, request)
		}
		if id, ok := strings.CutPrefix(script, "stopedits-"); ok {
			n, err := strconv.ParseInt(id, 10, 64)
			if err != nil {
				return http.StatusNotFound, nil
			}
			return s.stopEdits(n)
		}
		if id, ok := strings.CutPrefix(script, "edits-"); ok {
			n, err := strconv.ParseInt(id, 10, 64)
			if err != nil {
				return http.StatusNotFound, nil
			}
			return editScript(s.editStates(n))
		}
		if from, ok := strings.CutPrefix(script, "sizes/"); ok {
			return s.sizesRequest(ctx, from)
		}
		if query, ok := strings.CutPrefix(script, "find/"); ok {
			return s.findRequest(query)
		}
		if script == "blocked" {
			return fixScript(s.fixStates())
		}
		if script == "live" {
			return s.live("")
		}
		if key, ok := strings.CutPrefix(script, "live-"); ok {
			return s.live(key)
		}
		return http.StatusNotFound, nil
	}
	name, ok := strings.CutSuffix(name, ".html")
	if !ok {
		return http.StatusNotFound, nil
	}
	if values, ok := strings.CutPrefix(name, "store."); ok {
		return s.store(values)
	}
	if values, ok := strings.CutPrefix(name, "settings."); ok {
		return s.storeSettings(values)
	}
	if values, ok := strings.CutPrefix(name, "rule."); ok {
		return s.storeRule(ctx, values)
	}
	// The job form's folders: the one it works on, or the one it saves to.
	for prefix, field := range map[string]string{"srcpick.": "sources", "destpick.": "dest"} {
		if values, ok := strings.CutPrefix(name, prefix); ok {
			v, ok := unpackValues(values)
			if !ok {
				return s.jobList(ctx, "That job could not be read; try again.", "")
			}
			v["pick"] = field
			return s.folderPage(s.keepDraft(v), field == "dest", "")
		}
	}
	parts := strings.Split(name, "-")
	arg := func(i int) (string, bool) {
		if i >= len(parts) {
			return "", false
		}
		return s.path(parts[i])
	}
	gone := view{Tab: "jobs", Title: "That page has ended", Links: []link{jobsBack}}

	// pick, confirm, replace, dest and save name the file and the profile.
	profile := func() (Profile, bool) {
		if len(parts) < 3 {
			return Profile{}, false
		}
		id, err := strconv.Atoi(parts[2])
		if err != nil {
			return Profile{}, false
		}
		return s.q.profiles.get(id)
	}

	switch parts[0] {
	case "sizes":
		return s.render(view{Title: "Largest files", Tab: "sizes", Sizes: true})
	case "profiles":
		return s.profileList("")
	case "blocked":
		// blocked-<title> shows that title's downloads alone.
		if len(parts) == 2 {
			id, err := strconv.ParseInt(parts[1], 10, 64)
			if err != nil {
				break
			}
			return s.blockedPage(ctx, id)
		}
		return s.blockedPage(ctx, 0)
	case "title":
		if len(parts) == 1 {
			return s.render(view{Title: "Media Toolbox", Tab: "jobs", Home: true})
		}
		if id, err := strconv.ParseInt(parts[1], 10, 64); err == nil && len(parts) == 2 {
			return s.titlePage(ctx, id, nil, "")
		}
	case "tracks": // tracks-<title>-<file>.<file>…
		if len(parts) != 3 {
			break
		}
		id, err := strconv.ParseInt(parts[1], 10, 64)
		var files []int64
		for _, f := range strings.Split(parts[2], ".") {
			n, e := strconv.ParseInt(f, 10, 64)
			files, err = append(files, n), errors.Join(err, e)
		}
		if err != nil || len(files) > editMax {
			break
		}
		return s.titlePage(ctx, id, files, "")
	case "trash":
		return s.trashPage("", "")
	case "trashdrop", "trashgroupdrop", "trashgroupback":
		if len(parts) == 2 {
			return s.trashAction(parts[0], parts[1], "")
		}
	case "trashdropyes", "trashgroupdropyes", "trashgroupbackyes":
		if len(parts) == 3 {
			return s.trashAction(strings.TrimSuffix(parts[0], "yes"), parts[1], parts[2])
		}
	case "untrash", "untrashyes": // untrash-<file>-<title>[-<what was seen>]
		if len(parts) != 3 && len(parts) != 4 || (parts[0] == "untrash") != (len(parts) == 3) {
			break
		}
		title, err := strconv.ParseInt(parts[2], 10, 64)
		if err != nil {
			break
		}
		yes := ""
		if len(parts) == 4 {
			yes = parts[3]
		}
		return s.untrashPage(ctx, parts[1], title, yes)
	case "restore":
		if len(parts) != 2 {
			break
		}
		id, err := strconv.Atoi(parts[1])
		if err != nil {
			break
		}
		title, err := s.restore(ctx, id)
		if title == 0 {
			break
		}
		if err != nil {
			return s.titlePage(ctx, title, nil, err.Error())
		}
		return s.render(view{Title: "Put back", Go: fmt.Sprintf("title-%d.html", title)})
	case "canceledit":
		if len(parts) != 3 {
			break
		}
		id, err := strconv.Atoi(parts[1])
		title, e := strconv.Atoi(parts[2])
		if err != nil || e != nil {
			break
		}
		s.q.stop(id)
		return s.render(view{Title: "Cancelled", Go: fmt.Sprintf("title-%d.html", title)})
	case "cancelfix":
		if len(parts) != 2 {
			break
		}
		id, err := strconv.Atoi(parts[1])
		if err != nil {
			break
		}
		s.q.stop(id)
		return s.render(view{Title: "Cancelled", Go: "blocked.html"})
	case "edit", "use", "remove", "removeyes":
		if len(parts) != 2 {
			break
		}
		id, err := strconv.Atoi(parts[1])
		if err != nil {
			break
		}
		return s.profilePage(parts[0], id)
	case "index":
		return s.dashboard("")
	case "show":
		if len(parts) != 2 {
			break
		}
		return s.dashboard(parts[1])
	case "settings":
		return s.settingsPage("Settings", "")
	case "jobs":
		return s.jobList(ctx, "", "")
	case "rule", "rulerun", "ruleup", "rulegone", "ruledrop":
		if len(parts) < 2 {
			break
		}
		return s.rulePage(ctx, parts)
	case "atonce", "drop":
		if len(parts) != 2 {
			break
		}
		n, err := strconv.Atoi(parts[1])
		if err != nil || n < 1 {
			break
		}
		if parts[0] == "drop" {
			s.q.forget(n)
		} else {
			if err := s.q.change(map[string]string{"at_once": strconv.Itoa(min(n, atOnceMax))}); err != nil {
				return s.settingsPage("Settings not saved", err.Error())
			}
		}
		return s.render(view{Title: "Done", Go: "index.html"})
	case "clear":
		s.q.forget(0)
		return s.render(view{Title: "Cleared", Go: "index.html"})
	case "started":
		if len(parts) != 3 {
			break
		}
		from, err := strconv.Atoi(parts[1])
		to, e := strconv.Atoi(parts[2])
		if err != nil || e != nil {
			break
		}
		return s.startedPage(from, to)
	case "job", "cancel":
		// job-N is from the Dashboard; job-N-from-to from a run's progress.
		if len(parts) != 2 && len(parts) != 4 {
			break
		}
		home, tab := back, ""
		if len(parts) == 4 {
			from, err := strconv.Atoi(parts[2])
			to, e := strconv.Atoi(parts[3])
			if err != nil || e != nil {
				break
			}
			home, tab = link{Text: "Back to the run", Href: fmt.Sprintf("started-%d-%d.html", from, to)}, "jobs"
		}
		id, err := strconv.Atoi(parts[1])
		if err != nil {
			break
		}
		if parts[0] == "cancel" {
			s.q.stop(id)
			return s.render(view{Title: "Cancelled", Go: home.Href})
		}
		for _, j := range s.q.snapshot() {
			if j.ID == id {
				v := view{Tab: tab, Title: "Job log", Links: []link{home}, Detail: s.detail(ctx, j, s.q.snapshot())}
				if j.active() {
					v.Refresh = 3
				}
				return s.render(v)
			}
		}
	case "srcdir", "srcuse", "srcback":
		if len(parts) < 2 {
			break
		}
		v, n, ok := s.draft(parts[1])
		if !ok {
			return s.jobList(ctx, "That page has ended; open the job again.", "")
		}
		if parts[0] == "srcback" {
			return s.render(s.editorView(ctx, ruleFrom(v), ""))
		}
		saving := v["pick"] == "dest"
		dir := ""
		if len(parts) > 2 {
			if dir, ok = arg(2); !ok || !s.mayPick(dir, saving) {
				return s.folderPage(n, saving, "")
			}
		}
		if parts[0] == "srcuse" && dir != "" {
			if saving {
				v["dest"] = dir
			} else {
				raw, _ := json.Marshal(append(sourceList(v["sources"]), dir))
				v["sources"] = string(raw)
			}
			s.mu.Lock()
			s.drafts[n] = v
			s.mu.Unlock()
			return s.render(s.editorView(ctx, ruleFrom(v), ""))
		}
		return s.folderPage(n, saving, dir)
	case "roots":
		v := view{Tab: "jobs", Title: "Run a file now", Find: true, Links: []link{jobsBack}}
		for _, r := range s.roots {
			v.Links = append(v.Links, link{Text: r.Path, Href: fmt.Sprintf("dir-%d.html", s.id(r.Path)), Note: r.Name, Icon: "folder"})
		}
		return s.render(v)
	case "dir":
		dir, ok := arg(1)
		if !ok {
			return s.render(gone)
		}
		return s.dir(dir)
	case "pick":
		src, ok := arg(1)
		if !ok {
			return s.render(gone)
		}
		chosen, ok := profile()
		if !ok {
			chosen = s.q.profiles.automatic()
		}
		return s.pick(ctx, src, chosen)
	case "confirm":
		src, ok := arg(1)
		chosen, ok2 := profile()
		if !ok || !ok2 || !s.writable(src) {
			return s.render(gone)
		}
		run := s.runFile(ctx, src, chosen, videosIn(src, chosen.types()))
		run.Warn = []string{"The original is " + s.q.originalsNote()}
		run.Actions = []link{{Text: "Start: replace the original", Href: fmt.Sprintf("replace-%s-%d.html", parts[1], chosen.ID), Kind: "destructive"}}
		return s.render(view{Tab: "jobs", Title: "Replace the original?", Run: run,
			Links: []link{{Text: "Back to the file", Href: fmt.Sprintf("pick-%s-%d.html", parts[1], chosen.ID)}}})
	case "replace":
		src, ok := arg(1)
		chosen, ok2 := profile()
		if !ok || !ok2 || !s.writable(src) {
			return s.render(gone)
		}
		return s.start(src, chosen, true, "")
	case "dest":
		src, ok := arg(1)
		chosen, ok2 := profile()
		if !ok || !ok2 {
			return s.render(gone)
		}
		at := fmt.Sprintf("%s-%d", parts[1], chosen.ID)
		v := view{Tab: "jobs", Title: "Save the result where?", Lines: []string{"A new copy of " + filepath.Base(src) + " is made with the profile " + chosen.Name + ". The original stays as it is."}}
		if len(parts) == 3 {
			for _, r := range s.roots {
				if r.Write {
					v.Links = append(v.Links, link{Text: r.Path, Href: fmt.Sprintf("dest-%s-%d.html", at, s.id(r.Path)), Note: r.Name, Icon: "folder"})
				}
			}
			if len(v.Links) == 0 {
				v.Lines = append(v.Lines, "There is no folder to save to. On the Plugins page, give Media Toolbox a folder.")
			}
		} else if dir, ok := arg(3); ok && s.writable(dir) {
			v.Lines = append(v.Lines, "In: "+dir)
			v.Links = append(v.Links, link{Text: "Start: save in this folder", Href: fmt.Sprintf("save-%s-%s.html", at, parts[3]), Button: true, Kind: "primary"})
			for _, e := range entries(dir) {
				if e.IsDir() {
					v.Links = append(v.Links, link{Text: e.Name() + "/", Href: fmt.Sprintf("dest-%s-%d.html", at, s.id(filepath.Join(dir, e.Name()))), Icon: "folder"})
				}
			}
		}
		v.Links = append(v.Links, link{Text: "Back to the file", Href: fmt.Sprintf("pick-%s.html", at)})
		return s.render(v)
	case "save":
		src, ok := arg(1)
		chosen, ok2 := profile()
		dir, ok3 := arg(3)
		if !ok || !ok2 || !ok3 || !s.writable(dir) {
			return s.render(gone)
		}
		return s.start(src, chosen, false, dir)
	}
	return http.StatusNotFound, nil
}

// mayPick says whether a job form may choose this folder. A folder to save to
// has to be one the plugin may write to.
func (s *site) mayPick(dir string, saving bool) bool {
	if saving {
		return s.writable(dir)
	}
	return s.granted(dir)
}

// folderPage is the folder explorer a job form's folders are chosen in: the
// folders the plugin was given, then the folders inside them. n is the form
// waiting, and dir the folder open, or empty for the ones given.
func (s *site) folderPage(n int, saving bool, dir string) (int, []byte) {
	cancel := link{Text: "Back to the job", Href: fmt.Sprintf("srcback-%d.html", n)}
	if dir == "" {
		title, which := "Choose a folder", "These are the folders the plugin was given."
		if saving {
			title, which = "Choose the output folder", "These are the folders the plugin may save to."
		}
		v := view{Tab: "jobs", Title: title, Lines: []string{which}, Links: []link{cancel}}
		for _, r := range s.roots {
			if saving && !r.Write {
				continue
			}
			v.Links = append(v.Links, link{Text: r.Path, Href: fmt.Sprintf("srcdir-%d-%d.html", n, s.id(r.Path)), Note: r.Name})
		}
		if len(v.Links) == 1 {
			v.Lines = []string{"There is no folder to choose. On the Plugins page, give Media Toolbox a folder."}
		}
		return s.render(v)
	}
	v := view{Tab: "jobs", Title: filepath.Base(dir), Lines: []string{dir}, Links: []link{cancel,
		{Text: "Use this folder", Href: fmt.Sprintf("srcuse-%d-%d.html", n, s.id(dir)), Button: true, Kind: "primary"}}}
	up := link{Text: "Up", Href: fmt.Sprintf("srcdir-%d.html", n)}
	if parent := filepath.Dir(dir); s.mayPick(parent, saving) {
		up.Href = fmt.Sprintf("srcdir-%d-%d.html", n, s.id(parent))
	}
	v.Links = append(v.Links, up)
	shown := 0
	for _, e := range entries(dir) {
		if !e.IsDir() {
			continue
		}
		v.Links = append(v.Links, link{Text: e.Name() + "/", Href: fmt.Sprintf("srcdir-%d-%d.html", n, s.id(filepath.Join(dir, e.Name())))})
		if shown++; shown == 500 {
			v.Lines = append(v.Lines, "Only the first 500 are shown.")
			break
		}
	}
	if shown == 0 {
		v.Lines = append(v.Lines, "There are no folders inside this one.")
	}
	return s.render(v)
}

var posterName = regexp.MustCompile(`^art-[0-9]+\.(jpg|png|webp)$`)

func (s *site) poster(name string) (int, []byte) {
	if s.q.hub == nil {
		return http.StatusNotFound, nil
	}
	raw, err := os.ReadFile(filepath.Join(s.q.hub.art, name))
	if err != nil {
		return http.StatusNotFound, nil
	}
	return http.StatusOK, raw
}

// entries lists a folder without its hidden names.
func entries(dir string) []os.DirEntry {
	all, _ := os.ReadDir(dir)
	return slices.DeleteFunc(all, func(e os.DirEntry) bool { return strings.HasPrefix(e.Name(), ".") })
}

func (s *site) dir(dir string) (int, []byte) {
	id := s.id(dir)
	up := link{Text: "Back to the folders", Href: "roots.html"}
	if parent := filepath.Dir(dir); s.granted(parent) {
		up = link{Text: "Up", Href: fmt.Sprintf("dir-%d.html", s.id(parent))}
	}
	v := view{Tab: "jobs", Title: filepath.Base(dir), Lines: []string{dir}, Links: []link{up,
		{Text: "Process this whole folder", Href: fmt.Sprintf("pick-%d.html", id), Button: true, Kind: "primary"}}}
	shown := 0
	for _, e := range entries(dir) {
		p := filepath.Join(dir, e.Name())
		switch {
		case e.IsDir():
			v.Links = append(v.Links, link{Text: e.Name() + "/", Href: fmt.Sprintf("dir-%d.html", s.id(p)), Icon: "folder"})
		case isVideo(p):
			v.Links = append(v.Links, link{Text: e.Name(), Href: fmt.Sprintf("pick-%d.html", s.id(p)), Note: sizeOf(p), Icon: "video"})
		default:
			continue
		}
		if shown++; shown == 500 {
			v.Lines = append(v.Lines, "Only the first 500 are shown.")
			break
		}
	}
	return s.render(v)
}

func sizeOf(path string) string {
	st, err := os.Stat(path)
	if err != nil {
		return ""
	}
	return bytesText(st.Size())
}

// folderMax is how many files one folder job takes.
const folderMax = 500

// videosIn lists the files of these types under path, or path itself: a file
// chosen by name is processed whatever its type.
func videosIn(path string, types []string) []string {
	return videosWhere(path, types, func(string) bool { return true })
}

// videosWhere is videosIn for the files keep says yes to.
func videosWhere(path string, types []string, keep func(string) bool) []string {
	st, err := os.Stat(path)
	if err != nil {
		return nil
	}
	if !st.IsDir() {
		if !keep(path) {
			return nil
		}
		return []string{path}
	}
	var out []string
	_ = filepath.WalkDir(path, func(p string, e os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if p != path && strings.HasPrefix(e.Name(), ".") {
			if e.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if e.Type().IsRegular() && wanted(p, types) && len(out) < folderMax && keep(p) {
			out = append(out, p)
		}
		return nil
	})
	return out
}

func (s *site) pick(ctx context.Context, src string, chosen Profile) (int, []byte) {
	id := s.id(src)
	videos := videosIn(src, chosen.types())
	v := view{Tab: "jobs", Title: "Run a file"}
	home := link{Text: "Back to Run a file", Href: "roots.html"}
	_, cfgErr := chosen.config()
	if cfgErr != nil {
		v.Error = "This profile cannot be used: " + cfgErr.Error()
	}
	if len(videos) == 0 {
		v.Title, v.Lines = filepath.Base(src), []string{src, "No files of the profile's types here."}
		v.Links = []link{home}
		return s.render(v)
	}
	v.Run = s.runFile(ctx, src, chosen, videos)
	if all, _ := s.q.profiles.all(); len(all) > 1 {
		for _, p := range all {
			v.Run.Profiles = append(v.Run.Profiles, profileChoice{Name: p.Name, Href: fmt.Sprintf("pick-%d-%d.html", id, p.ID), On: p.ID == chosen.ID})
		}
	}
	if cfgErr == nil {
		why, no := s.q.shelf().refusedNow(src)
		if no {
			v.Run.Warn = append(v.Run.Warn, string(why))
		}
		if s.writable(src) && !no {
			v.Run.Actions = append(v.Run.Actions, link{Text: "Replace the original", Href: fmt.Sprintf("confirm-%d-%d.html", id, chosen.ID), Kind: "destructive"})
		}
		v.Run.Actions = append(v.Run.Actions, link{Text: "Save to a folder", Href: fmt.Sprintf("dest-%d-%d.html", id, chosen.ID), Kind: "primary"})
	}
	v.Links = []link{home}
	return s.render(v)
}

// start queues the job and leaves the page, so a reload cannot queue it again.
func (s *site) start(src string, p Profile, replace bool, dest string) (int, []byte) {
	before := s.q.lastJob()
	shelf := s.q.shelf()
	for _, f := range videosIn(src, p.types()) {
		if replace {
			if why, no := shelf.refusedNow(f); no {
				s.q.addRefused(s.q.use(&Job{Title: filepath.Base(f), Src: f, Replace: true}, p), why)
				continue
			}
		}
		s.q.addManual(f, p, replace, dest)
	}
	return s.started(before)
}

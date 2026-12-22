package main

import (
	"bytes"
	"context"
	"encoding/json"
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
	"time"

	"github.com/roormonger/holyarrs-Media-Transcoder/internal/pipeline"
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
	// drafts are job forms left to choose a folder, by number, oldest first.
	drafts map[int]map[string]string
	draftN int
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
}

type view struct {
	Tab     string // dash, jobs or profiles
	Dash    *dashboard
	Editor  *editor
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
	return l.Href == back.Href || l.Href == jobsBack.Href || l.Href == profilesBack.Href || strings.HasPrefix(l.Href, "srcback-")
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
	"percent": func(f float64) int { return int(f * 100) },
}).Parse(`<!doctype html>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
{{if .Go}}<meta http-equiv="refresh" content="0; url={{.Go}}">{{else if .Refresh}}<script>
// A reload starts at the top, so the place is kept in the address as card.scroll.
history.scrollRestoration = 'manual'
const top0 = Number(location.hash.slice(1).split('.')[1]) || 0
addEventListener('DOMContentLoaded', () => scrollTo(0, top0))
// An open dropdown holds the reload off, so it is not shut while being read.
const reload = () => {
	if (document.querySelector('details[open]')) return setTimeout(reload, 1000)
	location.replace('#' + (window.slideAt || 0) + '.' + Math.round(scrollY))
	location.reload()
}
setTimeout(reload, {{.Refresh}} * 1000)
</script>{{end}}
<script>
// HolyArrs gives light or dark in the address and in a message. The frame's name keeps it between our pages.
(function () {
	const named = () => window.name[0] === '{' // HolyArrs' own theme, which its script reads from here
	const set = (t) => {
		if (t !== 'light' && t !== 'dark') return
		document.documentElement.dataset.theme = t
		if (!named()) window.name = t
	}
	set(new URLSearchParams(location.search).get('theme') || (named() ? '' : window.name))
	addEventListener('message', (e) => { if (e.source === parent) set(e.data?.theme) })
})()
</script>
<style>{{style}}</style>
<main{{if .Dash}} class="broad"{{end}}>
{{if .Tab}}<nav class="seg"><a href="index.html"{{if eq .Tab "dash"}} class="on" aria-current="page"{{end}}>Dashboard</a><a href="jobs.html"{{if eq .Tab "jobs"}} class="on" aria-current="page"{{end}}>Jobs</a><a href="profiles.html"{{if eq .Tab "profiles"}} class="on" aria-current="page"{{end}}>Profiles</a></nav>{{end}}
{{range .Back}}<div><a class="back" href="{{.Href}}">{{.Text}}</a></div>{{end}}
<h1>{{.Title}}</h1>
{{if .Error}}<p class="error" role="alert">{{.Error}}</p>{{end}}
{{range .Lines}}<p>{{.}}</p>{{end}}
{{with .Actions}}<div class="actions">{{range .}}<a class="btn {{.Kind}}" href="{{.Href}}">{{.Text}}</a>{{if .Note}}<span class="note">{{.Note}}</span>{{end}}{{end}}</div>{{end}}
{{with .Rows}}<div class="card list">{{range .}}<a href="{{.Href}}">{{.Text}}<span class="note">{{.Note}}</span></a>{{end}}</div>{{end}}
{{range .Cards}}<div class="card">
<div class="card-head"><strong>{{.Title}}</strong>{{if .Tag}}<span class="chip ok">{{.Tag}}</span>{{end}}</div>
<p class="note">{{.Text}}</p>
<div class="actions">{{range .Links}}<a class="btn {{.Kind}}" href="{{.Href}}">{{.Text}}</a>{{end}}</div>
</div>{{end}}
{{with .Form}}{{template "form" .}}{{end}}
{{with .Editor}}{{template "rule" .}}{{end}}
{{with .Dash}}{{template "dash" .}}{{end}}
{{if .Log}}<div class="card"><pre>{{range .Log}}{{.}}
{{end}}</pre></div>{{end}}
</main>
` + formTmpl + ruleTmpl + dashTmpl))

func (s *site) render(v view) (int, []byte) {
	if v.Tab == "" && v.Go == "" {
		v.Tab = "dash"
	}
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
	gone := view{Title: "That page has ended", Links: []link{back}}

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
	case "profiles":
		return s.profileList("")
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
			s.q.rules.setAtOnce(n, s.q.set.AtOnce)
		}
		return s.render(view{Title: "Done", Go: "index.html"})
	case "clear":
		s.q.forget(0)
		return s.render(view{Title: "Cleared", Go: "index.html"})
	case "job", "cancel":
		if len(parts) != 2 {
			break
		}
		id, err := strconv.Atoi(parts[1])
		if err != nil {
			break
		}
		if parts[0] == "cancel" {
			s.q.stop(id)
			return s.render(view{Title: "Cancelled", Go: "index.html"})
		}
		for _, j := range s.q.snapshot() {
			if j.ID == id {
				v := view{Title: j.Title, Lines: []string{j.State + ": " + j.Message}, Links: []link{back}, Log: j.Log}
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
		v := view{Title: "Choose what to process", Links: []link{back}}
		for _, r := range s.roots {
			v.Links = append(v.Links, link{Text: r.Path, Href: fmt.Sprintf("dir-%d.html", s.id(r.Path)), Note: r.Name})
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
		return s.render(view{
			Title: "Replace the original?",
			Lines: []string{src, "Profile: " + chosen.Name, "The original is deleted once the new file has passed its checks. This cannot be undone."},
			Links: []link{{Text: "Start: replace the original", Href: fmt.Sprintf("replace-%s-%d.html", parts[1], chosen.ID), Button: true, Kind: "destructive"}, back},
		})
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
		v := view{Title: "Save the result where?", Lines: []string{src, "Profile: " + chosen.Name}}
		if len(parts) == 3 {
			for _, r := range s.roots {
				if r.Write {
					v.Links = append(v.Links, link{Text: r.Path, Href: fmt.Sprintf("dest-%s-%d.html", at, s.id(r.Path)), Note: r.Name})
				}
			}
			if len(v.Links) == 0 {
				v.Lines = append(v.Lines, "There is no folder to save to. On the Plugins page, give Media Transcoder a folder.")
			}
		} else if dir, ok := arg(3); ok && s.writable(dir) {
			v.Lines = append(v.Lines, "In: "+dir)
			v.Links = append(v.Links, link{Text: "Start: save in this folder", Href: fmt.Sprintf("save-%s-%s.html", at, parts[3]), Button: true, Kind: "primary"})
			for _, e := range entries(dir) {
				if e.IsDir() {
					v.Links = append(v.Links, link{Text: e.Name() + "/", Href: fmt.Sprintf("dest-%s-%d.html", at, s.id(filepath.Join(dir, e.Name())))})
				}
			}
		}
		v.Links = append(v.Links, back)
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
			v.Lines = []string{"There is no folder to choose. On the Plugins page, give Media Transcoder a folder."}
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
	v := view{Title: filepath.Base(dir), Lines: []string{dir}, Links: []link{back,
		{Text: "Process this whole folder", Href: fmt.Sprintf("pick-%d.html", id), Button: true, Kind: "primary"}}}
	shown := 0
	for _, e := range entries(dir) {
		p := filepath.Join(dir, e.Name())
		switch {
		case e.IsDir():
			v.Links = append(v.Links, link{Text: e.Name() + "/", Href: fmt.Sprintf("dir-%d.html", s.id(p))})
		case isVideo(p):
			v.Links = append(v.Links, link{Text: e.Name(), Href: fmt.Sprintf("pick-%d.html", s.id(p)), Note: sizeOf(p)})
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
	return fmt.Sprintf("%.1f GB", float64(st.Size())/1e9)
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
	v := view{Title: filepath.Base(src), Lines: []string{src, "Profile: " + chosen.Name}}
	cfg, cfgErr := chosen.config()
	if cfgErr != nil {
		v.Error = "This profile cannot be used: " + cfgErr.Error()
	}
	switch {
	case len(videos) == 0:
		v.Lines = append(v.Lines, "No files of the profile's types here.")
		v.Links = []link{back}
		return s.render(v)
	case len(videos) == 1 && videos[0] == src:
		probe, cancel := context.WithTimeout(ctx, 8*time.Second)
		defer cancel()
		info, err := s.q.tools.Probe(probe, src)
		if err != nil {
			v.Lines = append(v.Lines, "Could not read this file: "+err.Error())
		} else if cfgErr == nil {
			var ext []pipeline.ExternalSub
			if cfg.Subtitles.External != "ignore" {
				ext = pipeline.FindExternalSubs(src)
			}
			if plan := pipeline.MakePlanWith(info, pipeline.ForSource(cfg, src), ext); plan.Skip {
				v.Lines = append(v.Lines, "Nothing to do: "+pipeline.SkipText(plan.SkipReason))
			} else {
				v.Lines = append(v.Lines, plan.Describe()...)
			}
		}
	default:
		v.Lines = append(v.Lines, fmt.Sprintf("%d video files. Each is checked, and those needing nothing are left alone.", len(videos)))
	}
	all, _ := s.q.profiles.all()
	if len(all) > 1 {
		for _, p := range all {
			if p.ID != chosen.ID {
				v.Links = append(v.Links, link{Text: "Use profile " + p.Name, Href: fmt.Sprintf("pick-%d-%d.html", id, p.ID)})
			}
		}
	}
	if cfgErr == nil {
		if s.writable(src) {
			v.Links = append(v.Links, link{Text: "Replace the original", Href: fmt.Sprintf("confirm-%d-%d.html", id, chosen.ID), Button: true, Kind: "destructive"})
		}
		v.Links = append(v.Links, link{Text: "Save to a folder", Href: fmt.Sprintf("dest-%d-%d.html", id, chosen.ID), Button: true, Kind: "primary"})
	}
	v.Links = append(v.Links, back)
	return s.render(v)
}

// start queues the job and leaves the page, so a reload cannot queue it again.
func (s *site) start(src string, p Profile, replace bool, dest string) (int, []byte) {
	for _, f := range videosIn(src, p.types()) {
		s.q.addManual(f, p, replace, dest)
	}
	return s.render(view{Title: "Queued", Go: "index.html"})
}

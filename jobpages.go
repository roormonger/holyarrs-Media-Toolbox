package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

var (
	jobsBack = link{Text: "Back to jobs", Href: "jobs.html"}
	weekdays = []string{"Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"}
)

// editor is the job form's fields.
type editor struct {
	// Originals says what becomes of a replaced file.
	Originals string
	R         Rule
	Media     []option
	Folders   []option // Library folders for new downloads
	Libs      []option // Library folders for a folder job
	NoList    string   // why the Library folders could not be read
	Profiles  []option
	Watches   []option
	Outputs   []option
	Grid      []string // the hours that are on, a string of 24 digits per weekday
}

func (s *site) libraryFolders(ctx context.Context) ([]libraryFolder, error) {
	if s.q.hub == nil {
		return nil, fmt.Errorf("HolyArrs cannot be asked")
	}
	return s.q.hub.folders(ctx)
}

// hours says when a job may run.
func hours(r Rule) string {
	switch {
	case len(r.Grid) == 7:
		return fmt.Sprintf("in %d of the %d hours of the week", hoursOn(r.Grid), gridSize)
	case r.From == "" && r.To == "":
		return "at any time"
	case r.To == "":
		return "from " + r.From + " to midnight"
	case r.From == "":
		return "from midnight to " + r.To
	}
	return "from " + r.From + " to " + r.To
}

// libraryNames says which Library folders these are.
func libraryNames(ids []int64, folders []libraryFolder) string {
	var names []string
	for _, id := range ids {
		name := fmt.Sprintf("folder %d (gone)", id)
		if i := slices.IndexFunc(folders, func(f libraryFolder) bool { return f.ID == id }); i >= 0 {
			name = folders[i].name()
		} else if folders == nil {
			name = fmt.Sprintf("folder %d", id)
		}
		names = append(names, name)
	}
	return strings.Join(names, ", ")
}

func (s *site) summaryOf(r Rule, folders []libraryFolder) string {
	profile := s.q.profileFor(r.Profile).Name
	if r.watch() == watchDownloads {
		what := "movies and shows"
		if len(r.Media) == 1 {
			what = r.Media[0] + "s"
		}
		where := "any Library folder"
		if len(r.Folders) > 0 {
			where = libraryNames(r.Folders, folders)
		}
		out := fmt.Sprintf("New %s in %s. Profile %s.", what, where, profile)
		if r.From != "" || r.To != "" {
			out += " Runs " + hours(r) + "."
		}
		return out
	}
	var from []string
	from = append(from, r.Sources...)
	if len(r.Libs) > 0 {
		from = append(from, libraryNames(r.Libs, folders))
	}
	source := "No folder chosen"
	if len(from) > 0 {
		source = strings.Join(from, ", ")
	}
	out := "replaces the originals"
	if !r.Replace {
		out = "saves to " + r.Dest
	}
	when := "Runs when you press Run now, " + hours(r)
	switch {
	case r.Schedule == "daily":
		when = "Every day, " + hours(r)
	case r.Schedule == "weekly":
		when = "Every " + weekdays[r.Day] + ", " + hours(r)
	case r.Type == ruleAuto:
		when = "Looks for new files once an hour, " + hours(r)
	}
	return fmt.Sprintf("%s, %s. Profile %s. %s.", source, out, profile, when)
}

func (f libraryFolder) name() string {
	if f.Label != "" {
		return f.Label
	}
	return f.Path
}

func (s *site) jobList(ctx context.Context, problem, note string) (int, []byte) {
	folders, _ := s.libraryFolders(ctx)
	v := view{Tab: "jobs", Title: "Jobs", Error: problem, Links: []link{
		{Text: "New auto job", Href: "rule-0-auto.html", Button: true, Kind: "primary"},
		{Text: "New manual job", Href: "rule-0-manual.html", Button: true},
		{Text: "Run a file now", Href: "roots.html", Button: true},
	}}
	if note != "" {
		v.Lines = append(v.Lines, note)
	}
	v.Lines = append(v.Lines, "A new download takes the first auto job that matches it; one that matches none is left alone. Job hours use the server's time, now "+time.Now().Format("15:04")+".")
	all := s.q.rules.all()
	slices.SortStableFunc(all, func(a, b Rule) int { return strings.Compare(a.Type, b.Type) })
	first := map[string]bool{}
	for _, r := range all {
		c := card{Title: r.Name, Tag: "auto", Text: s.summaryOf(r, folders)}
		if r.Type == ruleManual {
			c.Tag = "manual"
			c.Links = append(c.Links, link{Text: "Run now", Href: fmt.Sprintf("rulerun-%d.html", r.ID), Kind: "primary"})
		}
		if !r.Enabled {
			c.Tag += ", off"
		}
		c.Links = append(c.Links, link{Text: "Edit", Href: fmt.Sprintf("rule-%d.html", r.ID)})
		if r.Type == ruleAuto && r.watch() == watchDownloads && first[r.lane()] {
			c.Links = append(c.Links, link{Text: "Move up", Href: fmt.Sprintf("ruleup-%d.html", r.ID)})
		}
		first[r.lane()] = true
		c.Links = append(c.Links, link{Text: "Remove", Href: fmt.Sprintf("rulegone-%d.html", r.ID), Kind: "destructive"})
		v.Cards = append(v.Cards, c)
	}
	return s.render(v)
}

func (s *site) ruleForm(ctx context.Context, r Rule) *editor {
	// A job saved with start and end times, or run daily or weekly, shows the
	// hours it came to, so saving it does not change what it did.
	if r.watch() == watchFolder && len(r.Grid) != 7 && (r.Schedule != "" || r.From != "" || r.To != "") {
		if r.Schedule != "" {
			r.Type = ruleAuto
		}
		r.Grid, r.Schedule = gridOf(r), ""
	}
	r.Watch = r.watch()
	e := &editor{R: r, Grid: r.Grid, Originals: s.q.originalsNote()}
	if len(e.Grid) != 7 {
		e.Grid = slices.Repeat([]string{strings.Repeat("1", 24)}, 7)
	}
	folders, err := s.libraryFolders(ctx)
	if err != nil {
		e.NoList = "The Library folders could not be read. Approve the plugin's new permissions on the Plugins page. (" + err.Error() + ")"
		// Keep what was chosen, so saving does not widen the job.
		for _, id := range r.Folders {
			e.Folders = append(e.Folders, option{Value: fmt.Sprint(id), Label: fmt.Sprintf("folder %d", id), On: true})
		}
		for _, id := range r.Libs {
			e.Libs = append(e.Libs, option{Value: fmt.Sprint(id), Label: fmt.Sprintf("folder %d", id), On: true})
		}
	}
	for _, f := range folders {
		label := f.name() + " (" + f.Path + ")"
		// A job for a whole media type has all of its Library folders ticked.
		on := slices.Contains(r.Folders, f.ID) || len(r.Folders) == 0 && slices.Contains(r.Media, f.Kind)
		e.Folders = append(e.Folders, option{Value: fmt.Sprint(f.ID), Label: label, Kind: f.Kind, On: on})
		e.Libs = append(e.Libs, option{Value: fmt.Sprint(f.ID), Label: label, On: slices.Contains(r.Libs, f.ID)})
	}
	for _, m := range []string{"movie", "show"} {
		on := slices.Contains(r.Media, m)
		// With Library folders ticked, a type is on when all of its own are.
		if len(r.Folders) > 0 && slices.ContainsFunc(folders, func(f libraryFolder) bool { return f.Kind == m }) {
			on = !slices.ContainsFunc(folders, func(f libraryFolder) bool { return f.Kind == m && !slices.Contains(r.Folders, f.ID) })
		}
		e.Media = append(e.Media, option{Value: m, Label: map[string]string{"movie": "Movies", "show": "Shows"}[m], On: on})
	}
	all, def := s.q.profiles.all()
	chosen := r.Profile
	if !slices.ContainsFunc(all, func(p Profile) bool { return p.ID == chosen }) {
		chosen = def
	}
	for _, p := range all {
		e.Profiles = append(e.Profiles, option{Value: fmt.Sprint(p.ID), Label: p.Name, On: p.ID == chosen})
	}
	e.Watches = choose(r.Watch, watchDownloads, "New downloads", watchFolder, "Folder")
	output := "folder"
	if r.Replace {
		output = "replace"
	}
	e.Outputs = choose(output, "folder", "Save to a folder", "replace", "Replace the original")
	return e
}

// editorView is the job form's page. Auto and manual jobs each have their own
// form. problem says why the last save failed.
func (s *site) editorView(ctx context.Context, r Rule, problem string) view {
	title := "Edit " + r.Name
	kind := ruleAuto
	if r.Type == ruleManual {
		kind = ruleManual
	}
	switch {
	case problem != "":
		title = "Job not saved"
	case r.ID == 0:
		title = "New " + kind + " job"
	}
	return view{Tab: "jobs", Title: title, Error: problem, Links: []link{jobsBack}, Editor: s.ruleForm(ctx, r)}
}

func (s *site) rulePage(ctx context.Context, parts []string) (int, []byte) {
	id, err := strconv.Atoi(parts[1])
	if err != nil {
		return s.jobList(ctx, "That job is gone.", "")
	}
	r, ok := s.q.rules.get(id)
	if id == 0 {
		_, def := s.q.profiles.all()
		r, ok = Rule{Type: ruleAuto, Enabled: true, Profile: def}, true
		if len(parts) > 2 && parts[2] == ruleManual {
			r.Type, r.Watch = ruleManual, watchFolder
		}
	}
	if !ok {
		return s.jobList(ctx, "That job is gone.", "")
	}
	switch parts[0] {
	case "rule":
		return s.render(s.editorView(ctx, r, ""))
	case "rulerun":
		if r.Type != ruleManual {
			break
		}
		before := s.q.lastJob()
		n := s.q.runRule(r, true)
		if n == 0 {
			return s.jobList(ctx, "", r.Name+": there is nothing new to do.")
		}
		return s.started(before)
	case "ruleup":
		s.q.rules.up(id)
	case "rulegone":
		return s.render(view{Tab: "jobs", Title: "Remove " + r.Name + "?",
			Lines: []string{"Jobs already queued still run."},
			Links: []link{{Text: "Yes, remove", Href: fmt.Sprintf("ruledrop-%d.html", id), Button: true, Kind: "destructive"}, jobsBack}})
	case "ruledrop":
		s.q.rules.remove(id)
	}
	return s.render(view{Title: "Saved", Go: "jobs.html"})
}

// unpackValues reads the values the job form put in a page name.
func unpackValues(packed string) (map[string]string, bool) {
	raw, err := base64.RawURLEncoding.DecodeString(packed)
	var v map[string]string
	return v, err == nil && json.Unmarshal(raw, &v) == nil
}

// narrow keeps the one of the two filters that says what was ticked, as a
// download has to pass both. Ticking a media type ticks its Library folders, so
// when those are all that is ticked the type alone is kept, and a Library folder
// added later counts too. Otherwise the folders say it all.
func narrow(r *Rule, folders []libraryFolder) {
	if len(r.Folders) == 0 {
		return
	}
	var whole []int64
	for _, f := range folders {
		if slices.Contains(r.Media, f.Kind) {
			whole = append(whole, f.ID)
		}
	}
	chosen := slices.Clone(r.Folders)
	slices.Sort(whole)
	slices.Sort(chosen)
	if slices.Equal(whole, chosen) {
		r.Folders = nil
	} else {
		r.Media = nil
	}
}

// sourceList reads the chosen folders the job form holds, each once.
func sourceList(text string) []string {
	var in, out []string
	_ = json.Unmarshal([]byte(text), &in)
	for _, p := range in {
		if p = strings.TrimSpace(p); p != "" && !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	return out
}

// SourceList is the chosen folders as the form holds them.
func (e *editor) SourceList() string {
	raw, _ := json.Marshal(append([]string{}, e.R.Sources...))
	return string(raw)
}

// ruleFrom is the job the form's values describe, as typed and unchecked.
func ruleFrom(v map[string]string) Rule {
	id, _ := strconv.Atoi(v["id"])
	profile, _ := strconv.Atoi(v["profile"])
	r := Rule{ID: id, Name: strings.TrimSpace(v["name"]), Type: v["type"], Enabled: v["enabled"] == "true", Profile: profile,
		Watch: v["watch"], Sources: sourceList(v["sources"]), Replace: v["output"] == "replace"}
	if !r.Replace {
		r.Dest = strings.TrimSpace(v["dest"])
	}
	for _, m := range strings.Split(v["media"], ",") {
		if m == "movie" || m == "show" {
			r.Media = append(r.Media, m)
		}
	}
	ids := func(list string) (out []int64) {
		for _, f := range strings.Split(v[list], ",") {
			if n, err := strconv.ParseInt(f, 10, 64); err == nil {
				out = append(out, n)
			}
		}
		return out
	}
	r.Folders, r.Libs = ids("folders"), ids("libs")
	r.Grid, _ = parseGrid(v["grid"])
	return r
}

// storeRule saves the values the job form put in a page name.
func (s *site) storeRule(ctx context.Context, packed string) (int, []byte) {
	v, ok := unpackValues(packed)
	if !ok {
		return s.jobList(ctx, "That job could not be read; try saving it again.", "")
	}
	r := ruleFrom(v)
	_, on := parseGrid(v["grid"])
	var bad []string
	if r.Name == "" || len(r.Name) > 60 {
		bad = append(bad, "give the job a name of up to 60 characters")
	}
	if _, ok := s.q.profiles.get(r.Profile); !ok {
		bad = append(bad, "choose a profile")
	}
	switch r.Type {
	case ruleAuto, ruleManual:
		// A manual job works on a folder, since there is nothing to wait for.
		if r.Type == ruleManual || r.Watch == watchFolder {
			r.Watch = watchFolder
			// A manual job is only started by hand, so it has no switch.
			r.Enabled = r.Enabled || r.Type == ruleManual
			bad = append(bad, s.checkFolderJob(ctx, &r, v["sure"] == "true", on)...)
		} else {
			// New downloads are taken as they arrive, so the hours do not apply.
			r = Rule{ID: r.ID, Name: r.Name, Type: r.Type, Enabled: r.Enabled, Profile: r.Profile, Watch: watchDownloads,
				Media: r.Media, Folders: r.Folders}
			// Without the list, what was ticked is kept as it is.
			if folders, err := s.libraryFolders(ctx); err == nil {
				narrow(&r, folders)
			}
		}
	default:
		bad = append(bad, "choose a type")
	}
	if len(bad) > 0 {
		return s.render(s.editorView(ctx, r, strings.Join(bad, "; ")))
	}
	s.q.rules.put(r)
	return s.render(view{Title: "Saved", Go: "jobs.html"})
}

// checkFolderJob says what is wrong with a folder job, and tidies it: what
// only new downloads use is dropped. on is how many hours of the week are on.
func (s *site) checkFolderJob(ctx context.Context, r *Rule, sure bool, on int) []string {
	r.Media, r.Folders = nil, nil
	var bad []string
	var sources []string
	for i, src := range r.Sources {
		if _, err := os.Stat(src); !s.granted(src) || err != nil {
			bad = append(bad, src+" is not a folder inside a folder the plugin was given")
		} else {
			r.Sources[i] = filepath.Clean(src)
			sources = append(sources, r.Sources[i])
		}
	}
	if len(r.Libs) > 0 {
		all, err := s.libraryFolders(ctx)
		if err != nil {
			bad = append(bad, "the Library folders could not be read")
		}
		for _, id := range r.Libs {
			i := slices.IndexFunc(all, func(f libraryFolder) bool { return f.ID == id })
			switch {
			case err != nil:
			case i < 0:
				bad = append(bad, fmt.Sprintf("Library folder %d is gone", id))
			default:
				if _, err := os.Stat(all[i].Path); !s.granted(all[i].Path) || err != nil {
					bad = append(bad, all[i].name()+" is not inside a folder the plugin was given")
				} else {
					sources = append(sources, filepath.Clean(all[i].Path))
				}
			}
		}
	}
	if len(r.Sources) == 0 && len(r.Libs) == 0 {
		bad = append(bad, "choose a folder or a Library folder to work on")
	}
	if on == 0 {
		bad = append(bad, "tick at least one hour")
	}
	if len(bad) > 0 {
		return bad
	}
	if r.Replace {
		for _, src := range sources {
			if !s.writable(src) {
				bad = append(bad, "the plugin may not write to "+src)
			} else if s.q.seeding(src) {
				bad = append(bad, src+" is in the downloads folder, where a torrent client may still be seeding, so its files are not replaced; choose Save to a folder")
			}
		}
		if !sure {
			bad = append(bad, "tick the box to say the originals may be replaced")
		}
		return bad
	}
	if r.Dest == "" || !s.writable(r.Dest) {
		return append(bad, "the output folder must be inside a folder the plugin may write to")
	}
	if r.Dest = filepath.Clean(r.Dest); slices.Contains(sources, r.Dest) {
		bad = append(bad, "the output folder must not be a source folder")
	}
	return bad
}

// granted says whether path is inside a folder the plugin was given.
func (s *site) granted(path string) bool {
	return slices.ContainsFunc(s.roots, func(r root) bool { return within(r.Path, path) })
}

const ruleTmpl = `{{define "rule"}}{{$manual := eq .R.Type "manual"}}<form id="rule" onsubmit="return false">
<input type="hidden" name="id" value="{{.R.ID}}">
<input type="hidden" name="type" value="{{.R.Type}}">
<fieldset><legend>Job</legend>
<label>Name<input type="text" name="name" maxlength="60" value="{{.R.Name}}"></label>
<label>Profile<select name="profile">{{template "options" .Profiles}}</select></label>
{{if not $manual}}<label class="check"><input type="checkbox" name="enabled"{{if .R.Enabled}} checked{{end}}> On</label>
{{end}}<p class="all note">A profile that lists languages removes the audio and subtitles in every other language from the new file.</p></fieldset>
<fieldset><legend>Source</legend>
<div class="all split"><div class="col">
{{if $manual}}<input type="hidden" name="watch" value="folder">{{else}}<label>From<select name="watch">{{template "options" .Watches}}</select></label>
<p class="note" data-watch="downloads">Tick nothing to match everything.</p>
<p class="note" data-watch="downloads">HolyArrs imports the new file in place of the download, and normally deletes a Usenet download afterwards. There is then no original to go back to.</p>
<div class="group" data-watch="downloads"><b>Media type</b>{{range .Media}}<label class="check"><input type="checkbox" data-list="media" value="{{.Value}}"{{if .On}} checked{{end}}> {{.Label}}</label>{{end}}</div>
<div class="group" data-watch="downloads"><b>Library folder</b>{{if .NoList}}<p class="error">{{.NoList}}</p>{{end}}{{range .Folders}}<label class="check"><input type="checkbox" data-list="folders" data-kind="{{.Kind}}" value="{{.Value}}"{{if .On}} checked{{end}}> {{.Label}}</label>{{end}}</div>{{end}}
<div class="group" data-watch="folder"><b>Folder</b><input type="hidden" name="sources" value="{{.SourceList}}">
<button type="button" id="choose">Add folder</button>
<span class="note">Files already done are left alone on the next run.</span></div>
<div class="group" data-watch="folder"><b>Library folder</b>{{if .NoList}}<p class="error">{{.NoList}}</p>{{end}}{{range .Libs}}<label class="check"><input type="checkbox" data-list="libs" value="{{.Value}}"{{if .On}} checked{{end}}> {{.Label}}</label>{{end}}</div>
</div>
<div class="group picked" data-watch="folder"><b>Chosen folders</b><span class="note" id="none">No folder chosen</span><ul id="picked"></ul></div>
</div>
</fieldset>
<fieldset data-watch="folder"><legend>Output</legend>
<label>Output<select name="output">{{template "options" .Outputs}}</select></label>
<div class="all group" id="dest"><b>Output folder</b><input type="hidden" name="dest" value="{{.R.Dest}}"><span id="destname" class="note"></span>
<span class="actions"><button type="button" id="choosedest">Choose folder</button><button type="button" id="cleardest">Clear</button></span></div>
<label class="check all" id="sure"><input type="checkbox" name="sure"{{if .R.Replace}} checked{{end}}> Replace the originals<span>Each is {{.Originals}}</span></label>
</fieldset>
<fieldset id="when"><legend>When</legend>
{{if $manual}}<p class="all note">A manual job starts when you press Run now, and works only in the hours ticked.</p>{{else}}<p class="all note" data-watch="downloads">New downloads are taken as they arrive, so hours do not apply to them.</p>
<p class="all note" data-watch="folder">An auto job looks for new files once in each hour ticked. Hours use the server's time.</p>{{end}}
<label class="check all"><input type="checkbox" id="h24"> 24-hour clock</label>
<div class="all gridwrap"><table class="grid" id="grid"></table></div>
</fieldset>
<button type="button" id="save" class="primary">Save job</button>
</form>
<script>
const form = document.getElementById('rule'), f = form.elements
const show = () => {
	for (const e of form.querySelectorAll('[data-watch]')) e.hidden = e.dataset.watch !== f.watch.value
	document.getElementById('when').disabled = f.watch.value !== 'folder'
	document.getElementById('dest').hidden = f.output.value === 'replace'
	document.getElementById('sure').hidden = f.output.value !== 'replace'
	document.getElementById('destname').textContent = f.dest.value || 'No folder chosen'
}
f.watch.onchange = f.output.onchange = show

// The folders a folder job works on, each with a button to take it out.
const libs = [...form.querySelectorAll('[data-list=libs]')]
const showPicked = () => {
	const items = JSON.parse(f.sources.value).map((path) => [path, () => {
		f.sources.value = JSON.stringify(JSON.parse(f.sources.value).filter((p) => p !== path))
	}]).concat(libs.filter((b) => b.checked).map((b) => [b.parentElement.textContent.trim(), () => { b.checked = false }]))
	document.getElementById('picked').replaceChildren(...items.map(([text, drop]) => {
		const item = document.createElement('li'), name = document.createElement('span'), button = document.createElement('button')
		name.textContent = text
		Object.assign(button, { type: 'button', textContent: 'Remove', onclick: () => { drop(); showPicked() } })
		button.setAttribute('aria-label', 'Remove ' + text)
		item.append(name, button)
		return item
	}))
	document.getElementById('none').hidden = items.length > 0
}
for (const b of libs) b.onchange = showPicked
showPicked()

// A media type ticks its Library folders, and is ticked when all of them are.
const folderBoxes = [...form.querySelectorAll('[data-list=folders]')]
for (const type of form.querySelectorAll('[data-list=media]')) {
	const own = folderBoxes.filter((b) => b.dataset.kind === type.value)
	type.onchange = () => { for (const b of own) b.checked = type.checked }
	for (const b of own) b.onchange = () => { type.checked = own.every((x) => x.checked) }
}

// The hours: a box for each hour of each weekday, and a box to tick a whole
// day, a whole hour of the week, or everything.
const dayNames = ['Sunday', 'Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday', 'Saturday']
const start = {{.Grid}}
const table = document.getElementById('grid'), h24 = document.getElementById('h24')
const make = (tag, props, ...kids) => { const e = Object.assign(document.createElement(tag), props); e.append(...kids); return e }
const tick = (label, data) => {
	const e = make('input', { type: 'checkbox' })
	e.setAttribute('aria-label', label)
	Object.assign(e.dataset, data)
	return e
}
const hourName = (h) => h24.checked ? String(h).padStart(2, '0') : (h % 12 || 12) + (h < 12 ? 'a' : 'p')
const head = table.createTHead().insertRow()
head.append(make('th', {}, tick('Every day and hour', { all: 1 }), make('span', {}, 'All')))
for (let h = 0; h < 24; h++) head.append(make('th', { className: 'hour' }, make('span', { className: 'hn', id: 'hn' + h }), tick('', { col: h })))
const body = table.createTBody()
dayNames.forEach((name, d) => {
	const row = body.insertRow()
	row.append(make('th', { className: 'day' }, tick('Every hour of ' + name, { row: d }), make('span', {}, name)))
	for (let h = 0; h < 24; h++) {
		const box = tick('', { d, h })
		box.checked = start[d][h] === '1'
		row.append(make('td', {}, box))
	}
})
const cells = [...table.querySelectorAll('[data-d]')]
const label = () => {
	for (let h = 0; h < 24; h++) {
		document.getElementById('hn' + h).textContent = hourName(h)
		table.querySelector('[data-col="' + h + '"]').setAttribute('aria-label', 'Every day at ' + hourName(h))
	}
	for (const c of cells) c.setAttribute('aria-label', dayNames[c.dataset.d] + ' ' + hourName(Number(c.dataset.h)))
}
const sync = () => {
	const set = (box, list) => {
		const n = list.filter((c) => c.checked).length
		box.checked = n === list.length
		box.indeterminate = n > 0 && n < list.length
	}
	for (const r of table.querySelectorAll('[data-row]')) set(r, cells.filter((c) => c.dataset.d === r.dataset.row))
	for (const c of table.querySelectorAll('[data-col]')) set(c, cells.filter((x) => x.dataset.h === c.dataset.col))
	set(table.querySelector('[data-all]'), cells)
}
table.onchange = (e) => {
	const t = e.target, d = t.dataset
	for (const c of cells) {
		if ('all' in d || 'row' in d && c.dataset.d === d.row || 'col' in d && c.dataset.h === d.col) c.checked = t.checked
	}
	sync()
}
h24.onchange = label
label()
sync()
show()

const pack = () => {
	const values = {}
	for (const e of f) {
		if (e.name) values[e.name] = e.type === 'checkbox' ? String(e.checked) : e.value
	}
	for (const list of ['media', 'folders', 'libs']) {
		values[list] = [...form.querySelectorAll('[data-list=' + list + ']:checked')].map((e) => e.value).join(',')
	}
	values.grid = dayNames.map((_, d) => cells.filter((c) => c.dataset.d == d).map((c) => (c.checked ? '1' : '0')).join('')).join(',')
	const bytes = new TextEncoder().encode(JSON.stringify(values))
	return btoa(String.fromCharCode(...bytes)).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '')
}
document.getElementById('save').onclick = () => { location.href = 'rule.' + pack() + '.html' }
// Choosing a folder is a page of its own, so what is typed so far goes with it.
document.getElementById('choose').onclick = () => { location.href = 'srcpick.' + pack() + '.html' }
document.getElementById('choosedest').onclick = () => { location.href = 'destpick.' + pack() + '.html' }
document.getElementById('cleardest').onclick = () => { f.dest.value = ''; show() }
</script>{{end}}`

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
	R        Rule
	Media    []option
	Folders  []option
	NoList   string // why the Library folders could not be read
	Profiles []option
	Types    []option
	Outputs  []option
	Runs     []option
	Days     []option
	Places   []string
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
	case r.From == "" && r.To == "":
		return "at any time"
	case r.To == "":
		return "from " + r.From + " to midnight"
	case r.From == "":
		return "from midnight to " + r.To
	}
	return "from " + r.From + " to " + r.To
}

func (s *site) summaryOf(r Rule, folders []libraryFolder) string {
	profile := s.q.profileFor(r.Profile).Name
	if r.Type == ruleAuto {
		what := "movies and shows"
		if len(r.Media) == 1 {
			what = r.Media[0] + "s"
		}
		where := "any Library folder"
		if len(r.Folders) > 0 {
			var names []string
			for _, id := range r.Folders {
				name := fmt.Sprintf("folder %d (gone)", id)
				if i := slices.IndexFunc(folders, func(f libraryFolder) bool { return f.ID == id }); i >= 0 {
					name = folders[i].name()
				} else if folders == nil {
					name = fmt.Sprintf("folder %d", id)
				}
				names = append(names, name)
			}
			where = strings.Join(names, ", ")
		}
		return fmt.Sprintf("New %s in %s. Profile %s. Runs %s.", what, where, profile, hours(r))
	}
	out := "replaces the originals"
	if !r.Replace {
		out = "saves to " + r.Dest
	}
	when := "Runs when you press Run now, " + hours(r)
	switch r.Schedule {
	case "daily":
		when = "Every day, " + hours(r)
	case "weekly":
		when = "Every " + weekdays[r.Day] + ", " + hours(r)
	}
	return fmt.Sprintf("%s, %s. Profile %s. %s.", r.Source, out, profile, when)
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
		if r.Type == ruleAuto && first[r.Type] {
			c.Links = append(c.Links, link{Text: "Move up", Href: fmt.Sprintf("ruleup-%d.html", r.ID)})
		}
		first[r.Type] = true
		c.Links = append(c.Links, link{Text: "Remove", Href: fmt.Sprintf("rulegone-%d.html", r.ID), Kind: "destructive"})
		v.Cards = append(v.Cards, c)
	}
	return s.render(v)
}

// places are the granted folders and what is just inside them, to choose from
// while typing a path.
func (s *site) places() []string {
	var out []string
	for _, r := range s.roots {
		out = append(out, r.Path)
		for _, e := range entries(r.Path) {
			if e.IsDir() && len(out) < 300 {
				out = append(out, filepath.Join(r.Path, e.Name()))
			}
		}
	}
	return out
}

func (s *site) ruleForm(ctx context.Context, r Rule) *editor {
	e := &editor{R: r, Places: s.places()}
	for _, m := range []string{"movie", "show"} {
		e.Media = append(e.Media, option{Value: m, Label: map[string]string{"movie": "Movies", "show": "Shows"}[m], On: slices.Contains(r.Media, m)})
	}
	folders, err := s.libraryFolders(ctx)
	if err != nil {
		e.NoList = "The Library folders could not be read. Approve the plugin's new permissions on the Plugins page. (" + err.Error() + ")"
		// Keep what was chosen, so saving does not widen the job.
		for _, id := range r.Folders {
			e.Folders = append(e.Folders, option{Value: fmt.Sprint(id), Label: fmt.Sprintf("folder %d", id), On: true})
		}
	}
	for _, f := range folders {
		e.Folders = append(e.Folders, option{Value: fmt.Sprint(f.ID), Label: f.name() + " (" + f.Path + ")", On: slices.Contains(r.Folders, f.ID)})
	}
	all, def := s.q.profiles.all()
	chosen := r.Profile
	if !slices.ContainsFunc(all, func(p Profile) bool { return p.ID == chosen }) {
		chosen = def
	}
	for _, p := range all {
		e.Profiles = append(e.Profiles, option{Value: fmt.Sprint(p.ID), Label: p.Name, On: p.ID == chosen})
	}
	e.Types = choose(r.Type, ruleAuto, "Auto: new downloads", ruleManual, "Manual: a folder or file")
	output := "folder"
	if r.Replace {
		output = "replace"
	}
	e.Outputs = choose(output, "folder", "Save to a folder", "replace", "Replace the original")
	e.Runs = choose(r.Schedule, "", "Only when I press Run now", "daily", "Every day", "weekly", "Every week")
	for i, d := range weekdays {
		e.Days = append(e.Days, option{Value: fmt.Sprint(i), Label: d, On: i == r.Day})
	}
	return e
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
			r.Type = ruleManual
		}
	}
	if !ok {
		return s.jobList(ctx, "That job is gone.", "")
	}
	switch parts[0] {
	case "rule":
		title := "Edit " + r.Name
		if id == 0 {
			title = "New job"
		}
		return s.render(view{Tab: "jobs", Title: title, Links: []link{jobsBack}, Editor: s.ruleForm(ctx, r)})
	case "rulerun":
		if r.Type != ruleManual {
			break
		}
		n := s.q.runRule(r, true)
		if n == 0 {
			return s.jobList(ctx, "", r.Name+": there is nothing new to do.")
		}
		return s.render(view{Title: "Queued", Go: "index.html"})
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

// storeRule saves the values the job form put in a page name.
func (s *site) storeRule(ctx context.Context, packed string) (int, []byte) {
	raw, err := base64.RawURLEncoding.DecodeString(packed)
	var v map[string]string
	if err != nil || json.Unmarshal(raw, &v) != nil {
		return s.jobList(ctx, "That job could not be read; try saving it again.", "")
	}
	id, _ := strconv.Atoi(v["id"])
	profile, _ := strconv.Atoi(v["profile"])
	day, _ := strconv.Atoi(v["day"])
	r := Rule{ID: id, Name: strings.TrimSpace(v["name"]), Type: v["type"], Enabled: v["enabled"] == "true", Profile: profile,
		From: v["from"], To: v["to"]}
	var bad []string
	if r.Name == "" || len(r.Name) > 60 {
		bad = append(bad, "give the job a name of up to 60 characters")
	}
	if _, ok := s.q.profiles.get(profile); !ok {
		bad = append(bad, "choose a profile")
	}
	for _, clock := range []string{r.From, r.To} {
		if _, ok := minutes(clock); clock != "" && !ok {
			bad = append(bad, "write times as 01:30")
			break
		}
	}
	switch r.Type {
	case ruleAuto:
		for _, m := range strings.Split(v["media"], ",") {
			if m == "movie" || m == "show" {
				r.Media = append(r.Media, m)
			}
		}
		for _, f := range strings.Split(v["folders"], ",") {
			if n, err := strconv.ParseInt(f, 10, 64); err == nil {
				r.Folders = append(r.Folders, n)
			}
		}
	case ruleManual:
		r.Source = strings.TrimSpace(v["source"])
		r.Replace = v["output"] == "replace"
		r.Schedule = v["schedule"]
		if r.Schedule != "" && r.Schedule != "daily" && r.Schedule != "weekly" {
			bad = append(bad, "choose when it runs")
		}
		if r.Schedule == "weekly" {
			r.Day = min(max(day, 0), 6)
		}
		if _, err := os.Stat(r.Source); r.Source == "" || !s.granted(r.Source) || err != nil {
			bad = append(bad, "the source must be a folder or file inside a folder the plugin was given")
		} else if r.Source = filepath.Clean(r.Source); r.Replace {
			if !s.writable(r.Source) {
				bad = append(bad, "the plugin may not write to the source folder")
			}
			if v["sure"] != "true" {
				bad = append(bad, "tick the box to say the originals may be replaced")
			}
		} else {
			r.Dest = strings.TrimSpace(v["dest"])
			if r.Dest == "" || !s.writable(r.Dest) {
				bad = append(bad, "the output folder must be inside a folder the plugin may write to")
			} else if r.Dest = filepath.Clean(r.Dest); r.Dest == r.Source {
				bad = append(bad, "the output folder must not be the source folder")
			}
		}
	default:
		bad = append(bad, "choose a type")
	}
	if len(bad) > 0 {
		return s.render(view{Tab: "jobs", Title: "Job not saved", Error: strings.Join(bad, "; "), Links: []link{jobsBack}, Editor: s.ruleForm(ctx, r)})
	}
	s.q.rules.put(r)
	return s.render(view{Title: "Saved", Go: "jobs.html"})
}

// granted says whether path is inside a folder the plugin was given.
func (s *site) granted(path string) bool {
	return slices.ContainsFunc(s.roots, func(r root) bool { return within(r.Path, path) })
}

const ruleTmpl = `{{define "rule"}}<form id="rule" onsubmit="return false">
<input type="hidden" name="id" value="{{.R.ID}}">
<fieldset><legend>Job</legend>
<label>Name<input type="text" name="name" maxlength="60" value="{{.R.Name}}"></label>
<label>Type<select name="type">{{template "options" .Types}}</select></label>
<label>Profile<select name="profile">{{template "options" .Profiles}}</select></label>
<label class="check"><input type="checkbox" name="enabled"{{if .R.Enabled}} checked{{end}}> On</label>
</fieldset>
<fieldset data-type="auto"><legend>Which new downloads</legend>
<p class="all note">Tick nothing to match everything.</p>
<div class="all group"><b>Media type</b>{{range .Media}}<label class="check"><input type="checkbox" data-list="media" value="{{.Value}}"{{if .On}} checked{{end}}> {{.Label}}</label>{{end}}</div>
<div class="all group"><b>Library folder</b>{{if .NoList}}<p class="error">{{.NoList}}</p>{{end}}{{range .Folders}}<label class="check"><input type="checkbox" data-list="folders" value="{{.Value}}"{{if .On}} checked{{end}}> {{.Label}}</label>{{end}}</div>
</fieldset>
<fieldset data-type="manual"><legend>Files</legend>
<label class="wide">Source folder or file<input type="text" name="source" list="places" value="{{.R.Source}}"><span>Files already done are left alone on the next run.</span></label>
<label>Output<select name="output">{{template "options" .Outputs}}</select></label>
<label class="wide" id="dest">Output folder<input type="text" name="dest" list="places" value="{{.R.Dest}}"></label>
<label class="check all" id="sure"><input type="checkbox" name="sure"{{if .R.Replace}} checked{{end}}> Replace the originals<span>Each is deleted once its new file has passed its checks. This cannot be undone.</span></label>
<datalist id="places">{{range .Places}}<option value="{{.}}">{{end}}</datalist>
</fieldset>
<fieldset><legend>When</legend>
<label data-type="manual">Run<select name="schedule">{{template "options" .Runs}}</select></label>
<label data-type="manual" id="day">Day<select name="day">{{template "options" .Days}}</select></label>
<label>Start time<input type="time" name="from" value="{{.R.From}}"><span>Empty is any time.</span></label>
<label>End time<input type="time" name="to" value="{{.R.To}}"><span>Work already under way is finished.</span></label>
<p class="all note" data-type="auto">A download waiting for these hours is not imported until it is done. After 48 hours HolyArrs imports the original.</p>
</fieldset>
<button type="button" id="save" class="primary">Save job</button>
</form>
<script>
const form = document.getElementById('rule'), f = form.elements
const show = () => {
	for (const e of form.querySelectorAll('[data-type]')) e.hidden = e.dataset.type !== f.type.value
	document.getElementById('dest').hidden = f.output.value === 'replace'
	document.getElementById('sure').hidden = f.output.value !== 'replace'
	document.getElementById('day').hidden = f.type.value !== 'manual' || f.schedule.value !== 'weekly'
}
f.type.onchange = f.output.onchange = f.schedule.onchange = show
show()
document.getElementById('save').onclick = () => {
	const values = {}
	for (const e of f) {
		if (e.name) values[e.name] = e.type === 'checkbox' ? String(e.checked) : e.value
	}
	for (const list of ['media', 'folders']) {
		values[list] = [...form.querySelectorAll('[data-list=' + list + ']:checked')].map((e) => e.value).join(',')
	}
	const bytes = new TextEncoder().encode(JSON.stringify(values))
	const packed = btoa(String.fromCharCode(...bytes)).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '')
	location.href = 'rule.' + packed + '.html'
}
</script>{{end}}`

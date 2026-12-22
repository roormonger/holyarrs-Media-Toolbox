package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// Rule is a saved job, as the Jobs tab lists them. An auto job picks the new
// downloads it works on; a manual job works on a folder or file of the owner's.
type Rule struct {
	ID      int    `json:"id"`
	Name    string `json:"name"`
	Type    string `json:"type"` // auto or manual
	Enabled bool   `json:"enabled"`
	Profile int    `json:"profile"`
	// Watch is what the job works on: new downloads or a folder. Jobs saved
	// before it existed are new downloads when auto and a folder when manual.
	Watch string `json:"watch,omitempty"`
	// Grid is the hours the job may run: one string of 24 digits per weekday,
	// Sunday first, "1" for an hour that is allowed. Empty is any time. From
	// and To ("01:00") are the older way to say it.
	Grid []string `json:"grid,omitempty"`
	From string   `json:"from,omitempty"`
	To   string   `json:"to,omitempty"`

	// New downloads: empty lists match everything. Folders are Library folder ids.
	Media   []string `json:"media,omitempty"`
	Folders []int64  `json:"folders,omitempty"`

	// A folder job: Sources are the folders the owner chose, Libs are Library
	// folders whose folders are worked on too. Source is how jobs saved before
	// there could be several hold theirs.
	Source   string    `json:"source,omitempty"`
	Sources  []string  `json:"sources,omitempty"`
	Libs     []int64   `json:"libs,omitempty"`
	Replace  bool      `json:"replace,omitempty"`
	Dest     string    `json:"dest,omitempty"`
	Schedule string    `json:"schedule,omitempty"` // "", daily or weekly
	Day      int       `json:"day,omitempty"`      // weekly: 0 is Sunday
	LastRun  time.Time `json:"last_run,omitzero"`
	// Done are the files already worked on, so a repeat leaves them alone.
	Done map[string]string `json:"done,omitempty"`
}

const (
	ruleAuto   = "auto"
	ruleManual = "manual"

	watchDownloads = "downloads"
	watchFolder    = "folder"
)

// watch is what the job works on.
func (r Rule) watch() string {
	switch {
	case r.Watch == watchDownloads || r.Watch == watchFolder:
		return r.Watch
	case r.Type == ruleManual:
		return watchFolder
	}
	return watchDownloads
}

// lane is the list a job's place in the order matters in: the first auto job
// for new downloads that matches wins.
func (r Rule) lane() string { return r.Type + "/" + r.watch() }

// rules is the saved jobs and the files-at-once choice made on the dashboard.
type rules struct {
	file string

	mu   sync.Mutex
	data struct {
		Rules  []Rule `json:"rules"`
		NextID int    `json:"next_id"`
		// AtOnce holds while the plugin setting is still AtOnceFor.
		AtOnce    int `json:"at_once,omitempty"`
		AtOnceFor int `json:"at_once_for,omitempty"`
	}
}

func openRules(file string) *rules {
	r := &rules{file: file}
	raw, err := os.ReadFile(file)
	if err == nil {
		err = json.Unmarshal(raw, &r.data)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		log.Printf("could not read the saved jobs: %v", err)
	}
	for i, x := range r.data.Rules {
		if x.Source != "" {
			r.data.Rules[i].Sources, r.data.Rules[i].Source = []string{x.Source}, ""
		}
	}
	return r
}

// save writes the file. Call it with mu held.
func (r *rules) save() {
	if err := writeJSON(r.file, r.data); err != nil {
		log.Printf("could not save the jobs: %v", err)
	}
}

func writeJSON(file string, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	tmp := file + ".new"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, file)
}

func (r *rules) all() []Rule {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.data.Rules)
}

func (r *rules) get(id int) (Rule, bool) {
	for _, x := range r.all() {
		if x.ID == id {
			return x, true
		}
	}
	return Rule{}, false
}

// put adds a job (ID 0) or changes one, keeping what it has done.
func (r *rules) put(x Rule) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i, old := range r.data.Rules {
		if old.ID == x.ID {
			x.LastRun, x.Done = old.LastRun, old.Done
			// A changed output is new work. What was done is kept by path, so
			// adding or removing a folder does not redo the others.
			if old.Dest != x.Dest || old.Profile != x.Profile || old.Replace != x.Replace {
				x.Done = nil
			}
			r.data.Rules[i] = x
			r.save()
			return x.ID
		}
	}
	r.data.NextID++
	x.ID = r.data.NextID
	// The first scheduled run is the next one due, not this minute.
	x.LastRun = time.Now()
	r.data.Rules = append(r.data.Rules, x)
	r.save()
	return x.ID
}

// change edits one job in place.
func (r *rules) change(id int, edit func(*Rule)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range r.data.Rules {
		if r.data.Rules[i].ID == id {
			edit(&r.data.Rules[i])
			r.save()
		}
	}
}

func (r *rules) remove(id int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.data.Rules = slices.DeleteFunc(r.data.Rules, func(x Rule) bool { return x.ID == id })
	r.save()
}

// up moves a job one place earlier: the first auto job that matches wins.
func (r *rules) up(id int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := 1; i < len(r.data.Rules); i++ {
		if r.data.Rules[i].ID != id {
			continue
		}
		for k := i - 1; k >= 0; k-- {
			if r.data.Rules[k].Type == r.data.Rules[i].Type {
				r.data.Rules[i], r.data.Rules[k] = r.data.Rules[k], r.data.Rules[i]
				r.save()
				break
			}
		}
		return
	}
}

func (r *rules) anyAuto() bool {
	return slices.ContainsFunc(r.all(), func(x Rule) bool { return x.Type == ruleAuto && x.watch() == watchDownloads && x.Enabled })
}

var errNoFolder = errors.New("its Library folder is not known")

// match is the first auto job for a download of this kind in these Library
// folders. unknown says the folders could not be read: a job that asks for one
// then stops the search, so a later job cannot take what was meant for it.
func (r *rules) match(kind string, folders []int64, unknown bool) (Rule, bool, error) {
	for _, x := range r.all() {
		if x.Type != ruleAuto || x.watch() != watchDownloads || !x.Enabled || len(x.Media) > 0 && !slices.Contains(x.Media, kind) {
			continue
		}
		if len(x.Folders) > 0 {
			if unknown {
				return Rule{}, false, errNoFolder
			}
			// Every version the download is for must be in a chosen folder.
			if len(folders) == 0 || slices.ContainsFunc(folders, func(f int64) bool { return !slices.Contains(x.Folders, f) }) {
				continue
			}
		}
		return x, true, nil
	}
	return Rule{}, false, nil
}

func (r *rules) atOnce(setting int) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.data.AtOnce > 0 && r.data.AtOnceFor == setting {
		return r.data.AtOnce
	}
	return setting
}

func (r *rules) setAtOnce(n, setting int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.data.AtOnce, r.data.AtOnceFor = min(max(n, 1), atOnceMax), setting
	r.save()
}

const atOnceMax = 8

// minutes reads "01:30" as minutes after midnight.
func minutes(clock string) (int, bool) {
	t, err := time.Parse("15:04", clock)
	if err != nil {
		return 0, false
	}
	return t.Hour()*60 + t.Minute(), true
}

// inWindow says whether now is within the hours from and to, which may run
// past midnight. A missing end is midnight.
func inWindow(from, to string, now time.Time) bool {
	a, hasA := minutes(from)
	b, hasB := minutes(to)
	if !hasA && !hasB || hasA && hasB && a == b {
		return true
	}
	if !hasB {
		b = 24 * 60
	}
	n := now.Hour()*60 + now.Minute()
	if a <= b {
		return n >= a && n < b
	}
	return n >= a || n < b
}

// gridSize is the hours in the weekly grid: seven days of 24.
const gridSize = 7 * 24

// parseGrid reads the grid the form sends: seven comma separated strings of 24
// digits. It gives nil, any time, when every hour is on or the text is no grid,
// and says how many hours are on.
func parseGrid(text string) (grid []string, on int) {
	days := strings.Split(text, ",")
	if len(days) != 7 {
		return nil, gridSize
	}
	for _, d := range days {
		if len(d) != 24 || strings.Trim(d, "01") != "" {
			return nil, gridSize
		}
		on += strings.Count(d, "1")
	}
	if on == gridSize {
		return nil, on
	}
	return days, on
}

// gridAllows says whether the grid has now's hour on. No grid is any time.
func gridAllows(grid []string, now time.Time) bool {
	if len(grid) != 7 || len(grid[0]) != 24 {
		return true
	}
	return grid[now.Weekday()][now.Hour()] == '1'
}

// hoursOn is how many hours of the week the grid allows.
func hoursOn(grid []string) int {
	if len(grid) != 7 {
		return gridSize
	}
	n := 0
	for _, d := range grid {
		n += strings.Count(d, "1")
	}
	return n
}

// gridOf is the grid an older job's hours come to, so editing one shows what
// it did: the hours that start inside its window, or for a daily or weekly job
// the one it started at.
func gridOf(x Rule) []string {
	if len(x.Grid) == 7 {
		return x.Grid
	}
	at, hasFrom := minutes(x.From)
	if x.Schedule == "" && x.From == "" && x.To == "" {
		return nil
	}
	grid := make([]string, 7)
	for d := range grid {
		hours := make([]byte, 24)
		for h := range hours {
			hours[h] = '0'
			switch {
			case x.Schedule != "":
				if h == at/60 && (x.Schedule == "daily" || d == x.Day) {
					hours[h] = '1'
				}
			case inWindow(x.From, x.To, time.Date(2001, 1, 1, h, 0, 0, 0, time.UTC)):
				hours[h] = '1'
			}
		}
		grid[d] = string(hours)
	}
	_ = hasFrom
	return grid
}

// open says whether a job with these hours may run now.
func hoursOpen(grid []string, from, to string, now time.Time) bool {
	if len(grid) == 7 {
		return gridAllows(grid, now)
	}
	return inWindow(from, to, now)
}

// due says whether a scheduled job should start now.
func (x Rule) due(now time.Time) bool {
	if x.Schedule != "" {
		return x.dueOnce(now)
	}
	if x.Type != ruleAuto || x.watch() != watchFolder || !x.Enabled || !hoursOpen(x.Grid, x.From, x.To, now) {
		return false
	}
	// Once in each hour that is allowed.
	hour := time.Date(now.Year(), now.Month(), now.Day(), now.Hour(), 0, 0, 0, now.Location())
	return x.LastRun.Before(hour)
}

// dueOnce is due for a job saved before the grid, which runs daily or weekly.
func (x Rule) dueOnce(now time.Time) bool {
	if x.Type != ruleManual || !x.Enabled || x.Schedule == "" || !inWindow(x.From, x.To, now) {
		return false
	}
	at, _ := minutes(x.From)
	start := time.Date(now.Year(), now.Month(), now.Day(), at/60, at%60, 0, 0, now.Location())
	if start.After(now) { // the window began yesterday
		start = start.AddDate(0, 0, -1)
	}
	if x.Schedule == "weekly" && int(start.Weekday()) != x.Day {
		return false
	}
	return x.LastRun.Before(start)
}

// signature tells whether a file is still the one that was worked on.
func signature(path string) string {
	st, err := os.Stat(path)
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%d/%d", st.Size(), st.ModTime().Unix())
}

// sources are the folders and files a job works on: those chosen, and the
// folders of the Library folders it names.
func (q *jobs) sources(x Rule) []string {
	out := slices.Clone(x.Sources)
	if len(x.Libs) > 0 && q.hub != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		all, err := q.hub.folders(ctx)
		if err != nil {
			log.Printf("job %q: the Library folders could not be read: %v", x.Name, err)
		}
		for _, f := range all {
			if p := filepath.Clean(f.Path); f.Path != "" && slices.Contains(x.Libs, f.ID) && !slices.Contains(out, p) {
				out = append(out, p)
			}
		}
	}
	return out
}

// runRule queues what a folder job has not done yet and says how many. retry
// takes the files that failed before too.
func (q *jobs) runRule(x Rule, retry bool) int {
	p := q.profileFor(x.Profile)
	q.rules.change(x.ID, func(r *Rule) { r.LastRun = time.Now() })
	queued := 0
	shelf := q.shelf()
	for _, source := range q.sources(x) {
		for _, f := range videosWhere(source, p.types(), func(path string) bool {
			if x.Dest != "" && x.Dest != source && within(x.Dest, path) {
				return false
			}
			was, seen := x.Done[path]
			if !seen {
				return true
			}
			outcome, sig, _ := strings.Cut(was, ":")
			return sig != signature(path) || retry && outcome == "fail"
		}) {
			dest := x.Dest
			// A folder keeps its own layout under the output folder.
			if rel, err := filepath.Rel(source, filepath.Dir(f)); !x.Replace && err == nil && filepath.IsLocal(rel) {
				dest = filepath.Join(x.Dest, rel)
			}
			if x.Replace {
				if why, no := shelf.refusedNow(f); no {
					q.addRefused(q.use(&Job{Title: filepath.Base(f), Src: f, Replace: true,
						Rule: x.ID, RuleName: x.Name}, p), why)
					continue
				}
			}
			if q.addRuleFile(f, p, x, dest) {
				queued++
			}
		}
	}
	return queued
}

func within(dir, path string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && filepath.IsLocal(rel)
}

func (q *jobs) addRuleFile(src string, p Profile, x Rule, dest string) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, j := range q.list {
		if j.Src == src && j.active() {
			return false
		}
	}
	q.add(q.use(&Job{Title: filepath.Base(src), Src: src, Replace: x.Replace, DestDir: dest,
		Rule: x.ID, RuleName: x.Name, From: x.From, To: x.To, Grid: x.Grid}, p))
	return true
}

// schedule starts the manual jobs that are due.
func (q *jobs) schedule(now time.Time) {
	for _, x := range q.rules.all() {
		if x.due(now) {
			log.Printf("scheduled job %q: %d files queued", x.Name, q.runRule(x, false))
		}
	}
}

// profileFor is a job's profile, or the default one when it was removed.
func (q *jobs) profileFor(id int) Profile {
	if p, ok := q.profiles.get(id); ok {
		return p
	}
	return q.profiles.automatic()
}

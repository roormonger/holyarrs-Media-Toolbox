package main

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// fakeHolyArrs answers what the plugin asks about one movie download in
// Library folder 2.
func fakeHolyArrs(t *testing.T, r *rig, titleDir string) *hub {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		var out any
		switch req.URL.Path {
		case "/api/v1/downloads/view":
			out = map[string]any{"downloads": []any{map[string]any{"id": 1, "title_id": 40, "version": "Default"}}}
		case "/api/v1/titles/40":
			// HolyArrs leaves the Library folders out for a plugin.
			out = map[string]any{"id": 40, "name": "Film", "year": 2020, "overview": "About a film.",
				"artwork": []string{"/api/v1/artwork/p.jpg"}, "versions": []any{map[string]any{"label": "Default", "library_folder_id": 0}}}
		case "/api/v1/titles/40/copies":
			out = map[string]any{"versions": []any{map[string]any{"id": 1, "label": "Default", "library_folder_id": 2}}}
		case "/api/v1/titles":
			out = map[string]any{"titles": []any{map[string]any{"id": 40, "name": "Film", "folder_path": titleDir}}}
		case "/api/v1/library-folders":
			out = map[string]any{"library_folders": []any{map[string]any{"id": 2, "kind": "movie", "label": "Kids", "path": "/media/kids"},
				map[string]any{"id": 3, "kind": "artist", "label": "Music", "path": "/media/music"}}}
		case "/api/v1/artwork/p.jpg":
			_, _ = w.Write([]byte("\xff\xd8\xff\xe0 poster"))
			return
		default:
			http.NotFound(w, req)
			return
		}
		_ = json.NewEncoder(w).Encode(out)
	}))
	t.Cleanup(srv.Close)
	return &hub{c: &client{target: srv.URL, http: srv.Client()}, art: filepath.Join(t.TempDir(), "art")}
}

func only(r *rig, x Rule) {
	for _, old := range r.q.rules.all() {
		r.q.rules.remove(old.ID)
	}
	r.q.rules.put(x)
}

func TestAutoJobsPickByTypeAndLibraryFolder(t *testing.T) {
	for name, c := range map[string]struct {
		rule Rule
		want string
	}{
		"its folder":   {Rule{Folders: []int64{2}}, "wait"},
		"other folder": {Rule{Folders: []int64{9}}, "pass"},
		"movies":       {Rule{Media: []string{"movie"}}, "wait"},
		"shows only":   {Rule{Media: []string{"show"}}, "pass"},
	} {
		r := newRig(t, nil)
		r.q.hub = fakeHolyArrs(t, r, "")
		c.rule.Name, c.rule.Type, c.rule.Enabled, c.rule.Profile = name, ruleAuto, true, 1
		only(r, c.rule)
		sample(t, filepath.Join(r.folders["downloads"], "Film.x264.mkv"), "libx264")
		in := ask(1, "downloads", "Film.x264.mkv")
		in.Kind, in.Protocol = "movie", "torrent"
		if a := r.q.check(context.Background(), in); a.Answer != c.want {
			t.Errorf("%s: %+v %+v", name, a, r.q.snapshot())
		}
	}
}

// Without the folders, a job that asks for one must not be skipped over.
func TestUnknownFolderStopsTheSearch(t *testing.T) {
	r := newRig(t, nil)
	only(r, Rule{Name: "Kids", Type: ruleAuto, Enabled: true, Profile: 1, Folders: []int64{2}})
	r.q.rules.put(Rule{Name: "Everything", Type: ruleAuto, Enabled: true, Profile: 1})
	sample(t, filepath.Join(r.folders["downloads"], "Film.x264.mkv"), "libx264")
	a := r.q.check(context.Background(), ask(1, "downloads", "Film.x264.mkv"))
	if a.Answer != "pass" || !strings.Contains(r.q.snapshot()[0].Message, "Library folder") {
		t.Fatalf("%+v %+v", a, r.q.snapshot())
	}
}

func TestDashboardShowsAFinishedDownload(t *testing.T) {
	r := newRig(t, nil)
	r.q.hub = fakeHolyArrs(t, r, "")
	sample(t, filepath.Join(r.folders["downloads"], "Film.x264.mkv"), "libx264")
	in := ask(1, "downloads", "Film.x264.mkv")
	in.Kind, in.Protocol = "movie", "usenet"
	r.q.check(context.Background(), in)
	r.work(t)
	sum := r.q.stats.snapshot()
	if sum.Files != 1 || sum.Movies != 1 || sum.Usenet != 1 || len(sum.Recent) != 1 || sum.Recent[0].Title != "Film" {
		t.Fatalf("%+v %+v", sum, r.q.snapshot())
	}
	if before, after := sum.Recent[0].Before.Video, sum.Recent[0].After.Video; before != "H264 240p" || after != "HEVC 240p" {
		t.Fatalf("%q to %q", before, after)
	}
	_, body := r.s.file(context.Background(), "index.html")
	page := string(body)
	for _, want := range []string{"Film.x265.mkv", "About a film.", "art-40.jpg", "Automatic · All"} {
		if !strings.Contains(page, want) {
			t.Errorf("the dashboard lacks %q", want)
		}
	}
	if code, _ := r.s.file(context.Background(), "art-40.jpg"); code != 200 {
		t.Error("the poster is not served")
	}
	if _, body := r.s.file(context.Background(), "show-torrent.html"); !strings.Contains(string(body), "Nothing here.") {
		t.Error("a usenet job passed the torrent filter")
	}
	// Totals outlive the list.
	r.q.sweep(time.Now().Add(unaskedMax + time.Hour))
	r.q.forget(0)
	if len(r.q.snapshot()) != 0 || r.q.stats.snapshot().Files != 1 {
		t.Fatal("clearing the list lost the totals")
	}
}

func TestManualJobSkipsWhatItHasDone(t *testing.T) {
	r := newRig(t, nil)
	movies := r.folders["folder 1"]
	sample(t, filepath.Join(movies, "Film", "Film.x264.mkv"), "libx264")
	for _, replace := range []bool{false, true} {
		x := Rule{Name: "Movies", Type: ruleManual, Enabled: true, Profile: 1, Sources: []string{movies}, Replace: replace}
		if !replace {
			x.Dest = r.folders["folder 2"]
		}
		x, _ = r.q.rules.get(r.q.rules.put(x))
		if n := r.q.runRule(x, false); n != 1 {
			t.Fatalf("replace %v: queued %d", replace, n)
		}
		r.work(t)
		x, _ = r.q.rules.get(x.ID)
		if n := r.q.runRule(x, false); n != 0 {
			t.Fatalf("replace %v: queued %d again: %+v", replace, n, r.q.snapshot()[0])
		}
		if !replace && !exists(filepath.Join(r.folders["folder 2"], "Film", "Film.x265.mkv")) {
			t.Fatal("the folder layout was not kept")
		}
	}
}

func TestJobHours(t *testing.T) {
	at := func(clock string) time.Time {
		v, _ := time.ParseInLocation("2006-01-02 15:04", "2026-06-10 "+clock, time.Local) // a Wednesday
		return v
	}
	if !inWindow("22:00", "06:00", at("23:30")) || !inWindow("22:00", "06:00", at("05:59")) || inWindow("22:00", "06:00", at("12:00")) || !inWindow("", "", at("12:00")) {
		t.Fatal("the hours are wrong")
	}
	nightly := Rule{Type: ruleManual, Enabled: true, Schedule: "daily", From: "01:00", To: "05:00", LastRun: at("00:30")}
	if nightly.due(at("00:45")) || !nightly.due(at("01:00")) {
		t.Fatal("a nightly job starts at the wrong time")
	}
	nightly.LastRun = at("01:00")
	if nightly.due(at("02:00")) {
		t.Fatal("a nightly job ran twice")
	}
	weekly := Rule{Type: ruleManual, Enabled: true, Schedule: "weekly", Day: int(time.Friday), LastRun: at("00:00")}
	if weekly.due(at("12:00")) || !weekly.due(at("12:00").AddDate(0, 0, 2)) {
		t.Fatal("a weekly job runs on the wrong day")
	}
}

func TestHoursGrid(t *testing.T) {
	at := func(day, clock string) time.Time {
		v, _ := time.ParseInLocation("2006-01-02 15:04", "2026-06-"+day+" "+clock, time.Local) // the 10th is a Wednesday
		return v
	}
	if g, on := parseGrid("garbage"); g != nil || on != gridSize {
		t.Fatal("a bad grid is any time")
	}
	row := func(hours ...int) string {
		b := []byte(strings.Repeat("0", 24))
		for _, h := range hours {
			b[h] = '1'
		}
		return string(b)
	}
	days := []string{row(), row(), row(), row(2, 3), row(), row(), row()}
	grid, on := parseGrid(strings.Join(days, ","))
	if on != 2 || !gridAllows(grid, at("10", "02:30")) || gridAllows(grid, at("10", "04:00")) || gridAllows(grid, at("11", "02:30")) {
		t.Fatal("the grid allows the wrong hours")
	}
	if all, _ := parseGrid(strings.Repeat(strings.Repeat("1", 24)+",", 6) + strings.Repeat("1", 24)); all != nil {
		t.Fatal("every hour on is any time")
	}
	watch := Rule{Type: ruleAuto, Watch: watchFolder, Enabled: true, Grid: grid, LastRun: at("10", "01:00")}
	if watch.due(at("10", "01:30")) || !watch.due(at("10", "02:00")) {
		t.Fatal("a folder job does not start in its hours")
	}
	watch.LastRun = at("10", "02:00")
	if watch.due(at("10", "02:40")) || !watch.due(at("10", "03:00")) {
		t.Fatal("a folder job runs more than once an hour")
	}
	if (Rule{Type: ruleManual, Enabled: true, LastRun: at("10", "00:00")}).due(at("10", "03:00")) {
		t.Fatal("a manual job started by itself")
	}
	if now := (Job{Grid: grid}); now.open(at("10", "04:00")) || !now.open(at("10", "02:00")) {
		t.Fatal("a queued job ignores the grid")
	}
	old := gridOf(Rule{Type: ruleManual, Schedule: "weekly", Day: int(time.Friday), From: "01:30"})
	if old[5][1] != '1' || strings.Count(strings.Join(old, ""), "1") != 1 {
		t.Fatalf("a weekly job came to %v", old)
	}
}

// The job form picks a folder on pages of their own and keeps what was typed.
func TestJobFormChoosesAFolder(t *testing.T) {
	r := newRig(t, nil)
	get := func(name string) string {
		t.Helper()
		code, body := r.s.file(context.Background(), name)
		if code != 200 {
			t.Fatalf("%s: %d", name, code)
		}
		return string(body)
	}
	root := r.folders["folder 1"]
	if err := os.MkdirAll(filepath.Join(root, "Films"), 0o777); err != nil {
		t.Fatal(err)
	}
	form := map[string]string{"id": "0", "name": "Night films", "type": "auto", "watch": "folder", "profile": "1", "output": "replace"}
	page := get("srcpick." + strings.TrimPrefix(pack(t, form), "store."))
	if !strings.Contains(page, root) {
		t.Fatal("the folders given are not listed")
	}
	films := fmt.Sprintf("srcdir-1-%d.html", r.s.id(filepath.Join(root, "Films")))
	if !strings.Contains(get(fmt.Sprintf("srcdir-1-%d.html", r.s.id(root))), films) {
		t.Fatal("the folder inside is not listed")
	}
	if back := get(fmt.Sprintf("srcuse-1-%d.html", r.s.id(filepath.Join(root, "Films")))); !strings.Contains(back, `value="Night films"`) || !strings.Contains(back, html.EscapeString(sources(filepath.Join(root, "Films")))) {
		t.Fatal("the chosen folder or the typed name was lost")
	}
	if page := get(fmt.Sprintf("srcdir-1-%d.html", r.s.id(os.TempDir()))); strings.Contains(page, "Use this folder") {
		t.Fatal("a folder outside the given ones could be chosen")
	}
	// The output folder is chosen the same way, from folders that can be written.
	toFolder := map[string]string{"id": "0", "name": "Night films", "type": "auto", "watch": "folder", "profile": "1", "output": "folder"}
	picking := get("destpick." + strings.TrimPrefix(pack(t, toFolder), "store."))
	if !strings.Contains(picking, "Choose the output folder") {
		t.Fatal("no folders to save to")
	}
	out := filepath.Join(root, "Films")
	if back := get(fmt.Sprintf("srcuse-2-%d.html", r.s.id(out))); !strings.Contains(back, `name="dest" value="`+out+`"`) {
		t.Fatal("the output folder was not kept")
	}
	for i := range r.s.roots {
		r.s.roots[i].Write = false
	}
	if page := get("destpick." + strings.TrimPrefix(pack(t, form), "store.")); strings.Contains(page, "srcdir-") {
		t.Fatal("a folder that cannot be written was offered")
	}
	for i := range r.s.roots {
		r.s.roots[i].Write = true
	}
	// An auto job that looks in a folder is saved, kept apart from new downloads, and needs an hour.
	form["sources"], form["sure"] = sources(filepath.Join(root, "Films"), root), "true"
	get(packRule(t, form))
	saved := r.q.rules.all()
	last := saved[len(saved)-1]
	if last.Name != "Night films" || last.watch() != watchFolder || !slices.Equal(last.Sources, []string{filepath.Join(root, "Films"), root}) || last.Grid != nil {
		t.Fatalf("%+v", saved)
	}
	r.q.rules.change(saved[0].ID, func(x *Rule) { x.Enabled = false })
	if x, ok, _ := r.q.rules.match("movie", nil, false); ok {
		t.Fatalf("a folder job took a new download: %+v", x)
	}
	form["id"], form["grid"] = "0", strings.TrimSuffix(strings.Repeat(strings.Repeat("0", 24)+",", 7), ",")
	if page := get(packRule(t, form)); !strings.Contains(page, "tick at least one hour") {
		t.Fatal("a job that never runs was saved")
	}
}

// A download waiting for its hours is not started, and is dropped once
// HolyArrs has given up on it.
func TestDownloadWaitsForItsHours(t *testing.T) {
	r := newRig(t, nil)
	later := time.Now().Add(2 * time.Hour).Format("15:04")
	latest := time.Now().Add(3 * time.Hour).Format("15:04")
	only(r, Rule{Name: "Night", Type: ruleAuto, Enabled: true, Profile: 1, From: later, To: latest})
	sample(t, filepath.Join(r.folders["downloads"], "Film.x264.mkv"), "libx264")
	a := r.q.check(context.Background(), ask(1, "downloads", "Film.x264.mkv"))
	if a.Answer != "wait" || !strings.Contains(a.Reason, later) {
		t.Fatalf("%+v", a)
	}
	if j, _ := r.q.take(context.Background()); j != nil {
		t.Fatal("started outside its hours")
	}
	r.q.sweep(time.Now().Add(waitMax + time.Hour))
	if state := r.q.snapshot()[0].State; state != stateCancelled {
		t.Fatal(state)
	}
}

func TestJobsAreMadeOnThePage(t *testing.T) {
	r := newRig(t, nil)
	r.q.hub = fakeHolyArrs(t, r, "")
	get := func(name string) string {
		t.Helper()
		code, body := r.s.file(context.Background(), name)
		if code != 200 {
			t.Fatalf("%s: %d", name, code)
		}
		return string(body)
	}
	form := get("rule-0-auto.html")
	if !strings.Contains(form, "Kids (/media/kids)") || strings.Contains(form, "/media/music") {
		t.Fatal("the Library folders are wrong")
	}
	get(packRule(t, map[string]string{"id": "0", "name": "Kids films", "type": "auto", "enabled": "true", "profile": "1", "media": "movie", "folders": "2", "from": "01:00"}))
	list := get("jobs.html")
	if !strings.Contains(list, "Kids films") || !strings.Contains(list, "New movies in any Library folder.") {
		t.Fatalf("not listed: %s", list)
	}
	// Each kind has its own form: a manual job has no downloads to choose.
	if !strings.Contains(form, ">New downloads</option>") || !strings.Contains(form, `name="enabled"`) {
		t.Fatal("the auto form is missing its choices")
	}
	byHand := get("rule-0-manual.html")
	for _, not := range []string{">New downloads</option>", `data-list="folders"`, `data-list="media"`, `name="enabled"`, `<select name="type"`} {
		if strings.Contains(byHand, not) {
			t.Fatalf("the manual form has %s", not)
		}
	}
	manual := map[string]string{"id": "0", "name": "Old films", "type": "manual", "profile": "1", "sources": sources(r.folders["folder 1"]), "output": "replace"}
	if page := get(packRule(t, manual)); !strings.Contains(page, "tick the box") {
		t.Fatal("replacing needed no confirmation")
	}
	manual["output"], manual["dest"] = "folder", filepath.Join(os.TempDir(), "elsewhere")
	if page := get(packRule(t, manual)); !strings.Contains(page, "output folder must be inside") {
		t.Fatal("saved outside the granted folders")
	}
	if n := len(r.q.rules.all()); n != 2 {
		t.Fatalf("%d jobs", n)
	}
	get("atonce-3.html")
	if r.q.conf().AtOnce != 3 {
		t.Fatal("jobs at once did not change")
	}
}

// packRule is what the job form's script does with its values.
func packRule(t *testing.T, values map[string]string) string {
	return "rule." + strings.TrimPrefix(pack(t, values), "store.")
}

// The new file goes once HolyArrs is finished with the download, taken or not.
func TestLeftoverGoesWhenTheDownloadEnds(t *testing.T) {
	for phase, gone := range map[string]bool{"done": true, "needs_a_decision": true, "importing": false, "waiting_to_import": false} {
		r := newRig(t, nil)
		sample(t, filepath.Join(r.folders["downloads"], "Film.x264.mkv"), "libx264")
		in := ask(1, "downloads", "Film.x264.mkv")
		r.q.check(context.Background(), in)
		r.work(t)
		if a := r.q.check(context.Background(), in); a.Answer != "replace" {
			t.Fatalf("%+v", a)
		}
		ready := filepath.Join(r.folders["downloads"], filepath.FromSlash(r.q.snapshot()[0].Ready))
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_ = json.NewEncoder(w).Encode(map[string]any{"downloads": []any{map[string]any{"id": 1, "phase": phase}}})
		}))
		r.q.hub = &hub{c: &client{target: srv.URL, http: srv.Client()}}
		r.q.sweep(time.Now().Add(time.Minute))
		if !exists(ready) {
			t.Fatalf("%s: removed before the grace", phase)
		}
		r.q.sweep(time.Now().Add(handedGrace + time.Minute))
		if exists(ready) == gone {
			t.Errorf("%s: still there is %v", phase, exists(ready))
		}
		srv.Close()
	}
}

// A replacement the job list does not know is removed at start.
func TestOrphanedReplacementIsRemoved(t *testing.T) {
	work := t.TempDir()
	orphan := filepath.Join(work, workDir, "ready", "7")
	write(t, filepath.Join(orphan, "Film.mkv"), "x")
	mine := filepath.Join(work, "Film.mkv")
	write(t, mine, "x")
	newJobs(nil, settings{}, map[string]string{"downloads": work}, nil, filepath.Join(t.TempDir(), "jobs.json"))
	if exists(orphan) || !exists(mine) {
		t.Fatal("the wrong files were removed")
	}
}

// The note is short, and a card says which episode it is.
func TestShortNoteAndCardName(t *testing.T) {
	r := newRig(t, nil)
	j := &Job{State: stateRunning, Message: "encoding", Progress: 0.43}
	if a := r.q.answer(j); a.Reason != "43%" {
		t.Fatalf("%+v", a)
	}
	j.Message = "verifying, file 2 of 3"
	if a := r.q.answer(j); a.Reason != "checking 43%" {
		t.Fatalf("%+v", a)
	}
	j.State = stateQueued
	if a := r.q.answer(j); a.Reason != "waiting" {
		t.Fatalf("%+v", a)
	}
	one := Job{State: stateRunning, Title: "Show.720p", Message: "encoding", Progress: 0.5, FPS: 182, Speed: 7.6,
		Started: time.Now().Add(-time.Minute), Files: []string{"a/Show.s01e02.720p.mkv", "a/Show.s01e02.srt"},
		Info: &info{Name: "Show", Year: 2024}}
	it := queueItemOf(one, time.Now())
	if it.Title != "Show" || it.Sub != "S01E02" || it.File != "Show.s01e02.720p.mkv" || !strings.Contains(it.Stats, "182 fps · 7.6× real time · running 1m") || !strings.Contains(it.Stats, "left") {
		t.Fatalf("%+v", it)
	}
	film := queueItemOf(Job{State: stateQueued, Title: "Film", Files: []string{"Film.mkv"}, Info: &info{Year: 2017}}, time.Now())
	if film.Sub != "2017" || film.Stats != "waiting" {
		t.Fatalf("%+v", film)
	}
}

func sources(paths ...string) string {
	raw, _ := json.Marshal(paths)
	return string(raw)
}

// A job for whole media types keeps the type, so later Library folders count,
// and any other choice keeps the folders alone.
func TestMediaTypesAndLibraryFoldersAgree(t *testing.T) {
	folders := []libraryFolder{{ID: 1, Kind: "movie"}, {ID: 2, Kind: "show"}, {ID: 3, Kind: "show"}}
	for _, c := range []struct {
		media       []string
		ticked      []int64
		keepMedia   []string
		keepFolders []int64
	}{
		{[]string{"show"}, []int64{3, 2}, []string{"show"}, nil},
		{[]string{"show"}, []int64{1, 2, 3}, nil, []int64{1, 2, 3}},
		{nil, []int64{2}, nil, []int64{2}},
		{[]string{"movie"}, nil, []string{"movie"}, nil},
	} {
		x := Rule{Media: c.media, Folders: c.ticked}
		narrow(&x, folders)
		if !slices.Equal(x.Media, c.keepMedia) || !slices.Equal(x.Folders, c.keepFolders) {
			t.Errorf("%v %v became %v %v", c.media, c.ticked, x.Media, x.Folders)
		}
	}
	file := filepath.Join(t.TempDir(), "rules.json")
	if err := os.WriteFile(file, []byte(`{"rules":[{"id":1,"source":"/old"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if x := openRules(file).all()[0]; x.Source != "" || !slices.Equal(x.Sources, []string{"/old"}) {
		t.Fatalf("%+v", x)
	}
}

// A new file left in place is judged by what the Library holds, not by being left.
func TestLeftoverSaysWhatWasImported(t *testing.T) {
	for want, imported := range map[string]bool{
		"imported": true,
		"removed: HolyArrs is done with the download: the Library does not hold the new file": false,
	} {
		r := newRig(t, nil)
		sample(t, filepath.Join(r.folders["downloads"], "Film.x264.mkv"), "libx264")
		in := ask(1, "downloads", "Film.x264.mkv")
		r.q.check(context.Background(), in)
		r.work(t)
		if a := r.q.check(context.Background(), in); a.Answer != "replace" {
			t.Fatalf("%+v", a)
		}
		j := r.q.list[0]
		j.Info = &info{TitleID: 40}
		st, err := os.Stat(filepath.Join(r.folders["downloads"], filepath.FromSlash(j.Ready), j.Videos[0]))
		if err != nil {
			t.Fatal(err)
		}
		size := st.Size()
		if !imported {
			size++
		}
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			out := map[string]any{"downloads": []any{map[string]any{"id": 1, "phase": "done"}}}
			if req.URL.Path == "/api/v1/titles/40/copies" {
				out = map[string]any{"files": []any{map[string]any{"ID": 1, "Size": size, "State": "present"}}}
			}
			_ = json.NewEncoder(w).Encode(out)
		}))
		r.q.hub = &hub{c: &client{target: srv.URL, http: srv.Client()}}
		r.q.sweep(time.Now().Add(handedGrace + time.Minute))
		if got := r.q.snapshot()[0].Message; got != want {
			t.Errorf("%q, want %q", got, want)
		}
		srv.Close()
	}
}

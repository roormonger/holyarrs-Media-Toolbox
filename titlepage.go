package main

// The page behind "More" on a movie or show: pick a file or episodes, choose
// their tracks and whether to transcode, and rewrite them in the Library.

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/roormonger/holyarrs-Media-Transcoder/internal/ffmpeg"
	"github.com/roormonger/holyarrs-Media-Transcoder/internal/lang"
	"github.com/roormonger/holyarrs-Media-Transcoder/internal/pipeline"
)

// editMax is how many files one page edits at once.
const editMax = 30

// editJob rewrites one Library file with the tracks a person chose.
type editJob struct {
	TitleID int64  `json:"title_id"`
	FileID  int64  `json:"file_id"`
	Root    string `json:"root"` // the Library folder
	Spec    string `json:"spec"` // see pipeline.ParseChoices
	// Rule stands for Spec where many files were changed at once: what it
	// comes to is worked out when the file's turn comes.
	Rule *bulkRule `json:"rule,omitempty"`

	// Once done: the new file, its signature, and where the original waits.
	Out      string `json:"out,omitempty"`
	Made     string `json:"made,omitempty"`
	Kept     string `json:"kept,omitempty"`
	Restored bool   `json:"restored,omitempty"`
	Was      string `json:"was,omitempty"` // the file as it was when asked
}

// titleFile is one of a title's files on the page.
type titleFile struct {
	ID           int64
	Group, Name  string // the folder inside the title's, and the file's name
	path, root   string
	Why          string // why it can't be changed here
	Size, Facts  string
	Audio, Subs  []trackRow
	Names, Ready bool
	rel          string // its path in the Library folder
	Bytes        int64
	Chapters     int    // chapter names that saving puts in English
	Effects      string // what each profile would mean for it; see effects
}

type tracksView struct {
	Seasons   []seasonView // a show's episodes, by season
	Count     int          // how many
	KeepDays  int
	Others    bool   // the files were picked from a list
	Trash     []card // replaced originals that can be put back
	Title     int64
	Name      string
	Poster    string
	Pick      []fileGroup // a show's files, to choose from
	Files     []titleFile // the files being edited
	Profiles  []Profile
	Languages []lang.Language
	Jobs      []fixState
	Originals string
	Blocked   int // its downloads waiting on Blocked imports
}

// seasonView is one season of a show's list.
type seasonView struct {
	Name, Short, Size string
	Files             []titleFile
}

// seasons sorts a show's files into seasons, in number order.
func seasons(files []titleFile) []seasonView {
	var out []seasonView
	var sizes []int64
	for _, f := range files {
		name := season(f)
		at := slices.IndexFunc(out, func(s seasonView) bool { return s.Name == name })
		if at < 0 {
			short := name
			if n, ok := strings.CutPrefix(name, "Season "); ok {
				short = "S" + n
			}
			at = len(out)
			out, sizes = append(out, seasonView{Name: name, Short: short}), append(sizes, 0)
		}
		out[at].Files = append(out[at].Files, f)
		sizes[at] += f.Bytes
	}
	for i := range out {
		out[i].Size = gigabytes(sizes[i])
	}
	number := func(s seasonView) int {
		if n, err := strconv.Atoi(strings.TrimPrefix(s.Name, "Season ")); err == nil {
			return n
		}
		return 1 << 20
	}
	slices.SortStableFunc(out, func(a, b seasonView) int { return number(a) - number(b) })
	return out
}

type fileGroup struct {
	Name  string
	Files []titleFile
}

// titleFiles lists the title's files, without reading them.
func (s *site) titleFiles(ctx context.Context, id int64) (*blockedTitle, []titleFile, error) {
	if s.q.hub == nil {
		return nil, nil, errors.New("HolyArrs can't be reached")
	}
	t, err := s.q.hub.blockedTitle(ctx, id)
	if err != nil {
		return nil, nil, fmt.Errorf("reading the title: %w", err)
	}
	folders, err := s.q.hub.folders(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("reading the Library folders: %w", err)
	}
	var out []titleFile
	for _, f := range t.Files {
		if f.State != "" && f.State != "present" {
			continue
		}
		one := titleFile{rel: f.RelativePath, ID: f.ID, Name: path.Base(f.RelativePath), Size: gigabytes(f.Size), Bytes: f.Size}
		// The first part of the path is the title's own folder.
		if parts := strings.Split(path.Dir(f.RelativePath), "/"); len(parts) > 1 {
			one.Group = strings.Join(parts[1:], "/")
		}
		lookOnly := false
		for _, v := range t.Versions {
			if !slices.Contains(t.versionsOf(f), v.ID) {
				continue
			}
			lookOnly = lookOnly || v.LookOnly
			for _, folder := range folders {
				if folder.ID == v.FolderID {
					one.root = filepath.Clean(folder.Path)
				}
			}
		}
		switch {
		case f.Protected:
			one.Why = "This file is protected. Turn its protection off on the title's page to change it."
		case lookOnly:
			one.Why = "Its Library folder is look-only."
		case one.root == "" || !s.grantedRoot(one.root):
			one.Why = "The plugin needs this title's Library folder. Give it on the Plugins page."
		default:
			one.path = filepath.Join(one.root, filepath.FromSlash(f.RelativePath))
			if !within(one.root, one.path) {
				one.Why, one.path = "Its path leads outside the Library folder.", ""
			}
		}
		out = append(out, one)
	}
	slices.SortFunc(out, func(a, b titleFile) int {
		return strings.Compare(strings.ToLower(a.Group+"/"+a.Name), strings.ToLower(b.Group+"/"+b.Name))
	})
	return t, out, nil
}

// titleTrash are the kept originals from the title's own folders.
func (s *site) titleTrash(title int64, files []titleFile) []card {
	var out []card
	for _, t := range s.q.trashList() {
		if slices.ContainsFunc(files, func(f titleFile) bool {
			if f.root == "" {
				return false
			}
			at := filepath.Join(f.root, filepath.FromSlash(f.rel))
			if top, _, ok := strings.Cut(f.rel, "/"); ok {
				return within(filepath.Join(f.root, top), t.Original)
			}
			return t.Original == at || t.Replacement == at
		}) && len(out) < trashShown {
			out = append(out, s.trashCard(t, title))
		}
	}
	return out
}

// versionsOf are the versions of the Slots a file fills.
func (t *blockedTitle) versionsOf(f libFile) []int64 {
	if f.VersionID != 0 {
		return []int64{f.VersionID}
	}
	var out []int64
	for _, slot := range t.Slots {
		if slices.Contains(f.SlotIDs, slot.ID) {
			out = append(out, slot.VersionID)
		}
	}
	return out
}

// open reads a file's tracks for editing.
func (s *site) open(ctx context.Context, f *titleFile) {
	if f.Why != "" {
		return
	}
	if ctx.Err() != nil {
		f.Why = "Not read yet. Reload this page."
		return
	}
	info, err := s.probe(ctx, f.path)
	if err != nil {
		f.Why = "Could not read the file's tracks: " + err.Error()
		return
	}
	if len(info.Audio()) == 0 {
		f.Why = "The file has no audio tracks, so there are no tracks to choose."
		return
	}
	if v := info.MainVideo(); v != nil {
		f.Facts = strings.ToUpper(v.Codec)
		if v.Height > 0 {
			f.Facts += fmt.Sprintf(" %dp", v.Height)
		}
	}
	f.Names = holdsNames(f.path)
	for _, name := range info.Chapters {
		if _, ok := lang.TidyChapter(name); ok && tidying.chapters {
			f.Chapters++
		}
	}
	row := func(t ffmpeg.Stream, sel string, sub bool) trackRow {
		r := rowOf(t, sel, sub)
		r.Guess = "" // nothing changes unless the person picks it
		r.suggest(t, f.Names)
		return r
	}
	for i, a := range info.Audio() {
		f.Audio = append(f.Audio, row(a, fmt.Sprintf("a%d", i), false))
	}
	for i, sub := range info.Subtitles() {
		f.Subs = append(f.Subs, row(sub, fmt.Sprintf("s%d", i), true))
	}
	f.Effects = s.effects(f.path, info)
	f.Ready = true
}

// titlePage lists a title's files; picked is empty until some are chosen.
func (s *site) titlePage(ctx context.Context, id int64, picked []int64, note string) (int, []byte) {
	ctx, cancel := context.WithTimeout(ctx, 7*time.Second)
	defer cancel()
	v := view{Title: "Media Transcoder", Tab: "jobs", Error: note, Links: []link{jobsBack}}
	tv := &tracksView{Title: id, Languages: lang.Languages, Jobs: s.editStates(id), Originals: s.q.originalsNote()}
	tv.Profiles, _ = s.q.profiles.all()
	t, files, err := s.titleFiles(ctx, id)
	if err != nil {
		v.Error = err.Error()
		return s.render(v)
	}
	tv.Name = t.Name
	if t.Year > 0 {
		tv.Name = fmt.Sprintf("%s (%d)", t.Name, t.Year)
	}
	if len(t.Artwork) > 0 {
		tv.Poster = s.poster1(ctx, id, t.Artwork[0])
	}
	if len(picked) == 0 {
		if list, jobs, err := s.entries(ctx); err == nil {
			tv.Blocked = waiting(slices.DeleteFunc(list, func(e blockedEntry) bool { return e.TitleID != id }), jobs)
		}
	}
	// A movie's files, or the only file there is, open at once.
	atOnce := t.Kind == "movie" && len(files) <= editMax || len(files) == 1
	// Where they open at once there is no list to go back to.
	tv.Others = !atOnce
	if len(picked) == 0 && atOnce {
		for _, f := range files {
			picked = append(picked, f.ID)
		}
	}
	for _, f := range files {
		if slices.Contains(picked, f.ID) && len(tv.Files) < editMax {
			s.open(ctx, &f)
			tv.Files = append(tv.Files, f)
		}
	}
	if len(tv.Files) == 0 && t.Kind != "movie" {
		tv.Seasons, tv.Count, tv.KeepDays = seasons(files), len(files), s.q.set.KeepDays
	} else if len(tv.Files) == 0 {
		for _, f := range files {
			if n := len(tv.Pick); n == 0 || tv.Pick[n-1].Name != f.Group {
				tv.Pick = append(tv.Pick, fileGroup{Name: f.Group})
			}
			g := &tv.Pick[len(tv.Pick)-1]
			g.Files = append(g.Files, f)
		}
	}
	tv.Trash = s.titleTrash(id, files)
	v.Edit = tv
	return s.render(v)
}

// editStates is where the edits of a title stand: the newest job of each file.
func (s *site) editStates(title int64) []fixState {
	out := []fixState{}
	seen := map[int64]bool{}
	for _, j := range s.q.snapshot() { // newest first
		if j.Edit == nil || j.Edit.TitleID != title || seen[j.Edit.FileID] {
			continue
		}
		seen[j.Edit.FileID] = true
		st := fixState{Key: fmt.Sprint(j.Edit.FileID), ID: j.ID, State: j.State, Active: j.active(),
			Percent: int(j.Progress * 100), Text: j.Message}
		st.Undo = j.State == stateDone && !j.Edit.Restored && j.Edit.Kept != "" && exists(j.Edit.Kept)
		out = append(out, st)
	}
	return out
}

// editRequest answers the page's press of Apply: title/file/profile/tracks.
func (s *site) editRequest(ctx context.Context, request string) (int, []byte) {
	ctx, cancel := context.WithTimeout(ctx, 9*time.Second)
	defer cancel()
	key, note := "", ""
	if parts := strings.Split(request, "/"); len(parts) == 4 {
		key = parts[1]
	}
	if err := s.queueEdit(ctx, request); err != nil {
		note = err.Error()
	}
	return editScript(map[string]string{"key": key, "error": note})
}

func (s *site) queueEdit(ctx context.Context, request string) error {
	unread := errors.New("that request could not be read; reload the page")
	parts := strings.Split(request, "/")
	if len(parts) != 4 || len(parts[3]) > 3000 || !specRe.MatchString(parts[3]) {
		return unread
	}
	var n [3]int64
	for i := range n {
		v, err := strconv.ParseInt(parts[i], 10, 64)
		if err != nil || v < 0 {
			return unread
		}
		n[i] = v
	}
	var profile *Profile
	if n[2] > 0 {
		p, ok := s.q.profiles.get(int(n[2]))
		if !ok {
			return errors.New("that profile is gone; reload the page")
		}
		profile = &p
	}
	t, files, err := s.titleFiles(ctx, n[0])
	if err != nil {
		return err
	}
	at := slices.IndexFunc(files, func(f titleFile) bool { return f.ID == n[1] })
	if at < 0 {
		return errors.New("that file is no longer part of this title")
	}
	f := files[at]
	if f.Why != "" {
		return errors.New(f.Why)
	}
	info, err := s.probe(ctx, f.path)
	if err != nil {
		return err
	}
	if _, _, err := plannedFix(f.path, info, profile, parts[3]); err != nil {
		return err
	}
	about := about(n[0], t)
	name := editName(t, f.Name)
	if t.Artwork != nil && s.q.hub != nil {
		about.Poster = s.poster1(ctx, n[0], t.Artwork[0])
	}
	return s.q.addEdit(name, f.path, editJob{TitleID: n[0], FileID: f.ID, Root: f.root, Spec: parts[3]}, profile, about)
}

// editName is what a file's job is called.
func editName(t *blockedTitle, file string) string {
	if t.Kind == "movie" {
		if t.Year > 0 {
			return fmt.Sprintf("%s (%d)", t.Name, t.Year)
		}
		return t.Name
	}
	// Episode files mostly start with the show's name already.
	episode := strings.TrimLeft(strings.TrimPrefix(stemOf(file), t.Name), " .-_")
	return t.Name + " – " + cmp.Or(episode, stemOf(file))
}

// episodeRequest answers the opening of an episode's row: its editor.
func (s *site) episodeRequest(ctx context.Context, request string) (int, []byte) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	title, file, _ := strings.Cut(request, "/")
	id, err := strconv.ParseInt(title, 10, 64)
	n, e := strconv.ParseInt(file, 10, 64)
	if err != nil || e != nil {
		return http.StatusNotFound, nil
	}
	out := map[string]string{"key": file}
	_, files, err := s.titleFiles(ctx, id)
	at := slices.IndexFunc(files, func(f titleFile) bool { return f.ID == n })
	switch {
	case err != nil:
		out["error"] = err.Error()
	case at < 0:
		out["error"] = "That file is no longer part of this title."
	default:
		f := files[at]
		s.open(ctx, &f)
		profiles, _ := s.q.profiles.all()
		var b strings.Builder
		if err := pageTmpl.ExecuteTemplate(&b, "fxcard", fxcard(f, lang.Languages, profiles)); err != nil {
			return http.StatusInternalServerError, nil
		}
		out["html"] = b.String()
	}
	return script("episode", out)
}

// cardData is what one file's editor is drawn from.
type cardData struct {
	F         titleFile
	Languages []lang.Language
	Profiles  []Profile
}

func fxcard(f titleFile, l []lang.Language, p []Profile) cardData { return cardData{f, l, p} }

func editScript(v any) (int, []byte) { return script("edits", v) }

func about(id int64, t *blockedTitle) *info {
	return &info{TitleID: id, Name: t.Name, Year: t.Year}
}

// addEdit queues the rewrite of a file, unless one is already on its way.
func (q *jobs) addEdit(title, src string, e editJob, p *Profile, about *info) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, j := range q.list {
		if j.active() && j.Src == src {
			return errors.New("a job is already waiting or running for this file")
		}
	}
	e.Was = signature(src)
	j := &Job{Title: title, Src: src, Replace: true, Edit: &e, Info: about}
	if p != nil {
		q.use(j, *p)
	}
	q.add(j)
	return nil
}

// processEdit writes the chosen tracks, with the picture copied or transcoded,
// checks the result and puts it where the file was.
func (q *jobs) processEdit(ctx context.Context, j *Job) (string, string, error) {
	e := *j.Edit
	start := time.Now()
	before := signature(j.Src)
	if before == "" {
		return "", "", errors.New("the file is gone")
	}
	// Tracks are chosen by position, so they are only good for the file that
	// was shown. This also stops a restart from applying them a second time.
	if e.Was != "" && before != e.Was {
		return "", "", errors.New("the file has changed since this was asked for, so it was left alone")
	}
	var profile *Profile
	if j.Profile != nil {
		c := *j.Profile
		profile = &c
	}
	tracksChange, saved := true, false
	if e.Rule != nil {
		// The last of many may change nothing, and the title still needs its
		// rescan for those before it.
		defer func() {
			if !saved {
				q.rescan(context.WithoutCancel(ctx), j.ID, e.TitleID)
			}
		}()
		info, err := q.tools.Probe(ctx, j.Src)
		if err != nil {
			return "", "", err
		}
		p, err := bulkPlan(j.Src, info, *e.Rule, profile)
		if err != nil {
			return stateSkipped, err.Error(), nil
		}
		if !p.Change {
			return stateSkipped, p.Text, nil
		}
		plain, err := e.Rule.apply(info, holdsNames(j.Src))
		if err != nil {
			return "", "", err
		}
		e.Spec, tracksChange = p.Spec, plain.Change
	}
	encode := func(p *Profile) (pipeline.Result, error) {
		info, err := q.tools.Probe(ctx, j.Src)
		if err != nil {
			return pipeline.Result{}, err
		}
		_, use, err := plannedFix(j.Src, info, p, e.Spec)
		if err != nil {
			return pipeline.Result{}, err
		}
		return q.encodeWith(ctx, j, j.Src, 0, 1, *use, func(info *ffmpeg.Info) (pipeline.Plan, error) {
			plan, _, err := plannedFix(j.Src, info, p, e.Spec)
			return plan, err
		})
	}
	res, err := encode(profile)
	note := ""
	if err == nil && res.Skipped && res.SkipReason == pipeline.SkipLarger && profile != nil && !tracksChange {
		return stateSkipped, "The transcode was not smaller, so the file was left as it is.", nil
	}
	if err == nil && res.Skipped && res.SkipReason == pipeline.SkipLarger && profile != nil {
		note = " The transcode was not smaller, so the picture was kept as it was."
		profile = nil
		res, err = encode(nil)
	}
	if err != nil {
		return "", "", err
	}
	if res.Skipped {
		return "", "", errors.New(res.SkipNote)
	}
	if signature(j.Src) != before {
		return "", "", errors.New("the file changed while it was being read, so it was not replaced")
	}
	// A copy keeps the kind of file; only a transcode may change it.
	to := j.Src
	if profile != nil || !slices.Contains([]string{".mkv", ".mp4", ".m4v", ".mov"}, strings.ToLower(filepath.Ext(j.Src))) {
		to = filepath.Join(filepath.Dir(j.Src), stemOf(filepath.Base(j.Src))+filepath.Ext(res.OutName))
	}
	if to != j.Src && exists(to) {
		return "", "", fmt.Errorf("%s is already there; the original was not replaced", to)
	}
	made := result(j.Src, res)
	made.Out = filepath.Base(to)
	made.Seconds = int(time.Since(start).Seconds())
	if made.After.Video == "" {
		if after, err := q.tools.Probe(ctx, res.TempPath); err == nil {
			made.After = describe(made.Out, res.OutSize, after)
		}
	}
	if err := q.shelf().mayChange(ctx, j.Src); err != nil {
		return "", "", err
	}
	kept := ""
	if q.set.KeepDays > 0 {
		if kept, err = keepOriginal(ctx, q.trashRoot(j.Src), j.Src, time.Now()); err != nil {
			return "", "", fmt.Errorf("could not keep the original, so it was not replaced: %w", err)
		}
	}
	if err := replaceFile(res.TempPath, j.Src, to); err != nil {
		if kept != "" && exists(j.Src) {
			_ = os.Remove(kept)
		}
		return "", "", err
	}
	noteKept(kept, j.Src, to)
	q.mu.Lock()
	j.Results = append(j.Results, made)
	j.Edit.Out, j.Edit.Made, j.Edit.Kept = to, signature(to), kept
	q.mu.Unlock()
	saved = true
	q.rescan(ctx, j.ID, e.TitleID)
	text := "Saved."
	if kept != "" {
		text += " The original is in " + trashDir + "."
	}
	return stateDone, text + note, nil
}

// rescan asks HolyArrs to read the title again, once no other edit of it is
// still to come: for a show that also looks its episodes up.
func (q *jobs) rescan(ctx context.Context, job int, title int64) {
	if q.hub == nil {
		return
	}
	for _, o := range q.snapshot() {
		if o.ID != job && o.Edit != nil && o.Edit.TitleID == title && o.active() {
			return
		}
	}
	status, err := q.hub.send(ctx, 30*time.Second, fmt.Sprintf("/api/v1/titles/%d/rescan", title), map[string]any{}, nil)
	if err != nil || status >= http.StatusMultipleChoices {
		log.Printf("asking HolyArrs to rescan title %d: answered %d %v", title, status, err)
	}
}

// restore puts a job's original back. The file that replaced it goes to the
// trash in its place, so this can be taken back too.
func (s *site) restore(ctx context.Context, id int) (title int64, err error) {
	s.restoring.Lock()
	defer s.restoring.Unlock()
	var job *Job
	for _, j := range s.q.snapshot() {
		if j.ID == id && j.Edit != nil {
			job = &j
		}
	}
	if job == nil {
		return 0, errors.New("that job is no longer in the list")
	}
	e := *job.Edit
	title = e.TitleID
	switch {
	case e.Restored:
		return title, nil
	case job.State != stateDone || e.Kept == "" || !exists(e.Kept):
		return title, errors.New("the original is no longer in the trash")
	case signature(e.Out) != e.Made:
		return title, errors.New("the file has changed since, so it was left alone; the original is still at " + e.Kept)
	}
	s.q.mu.Lock()
	for _, j := range s.q.list {
		if j.active() && (j.Src == e.Out || j.Src == job.Src) {
			s.q.mu.Unlock()
			return title, errors.New("a job is waiting or running for this file")
		}
	}
	s.q.mu.Unlock()
	if err := s.q.shelf().mayChange(ctx, e.Out); err != nil {
		return title, err
	}
	ctx = context.WithoutCancel(ctx)
	aside, err := keepOriginal(ctx, s.q.trashRoot(e.Out), e.Out, time.Now())
	if err != nil {
		return title, fmt.Errorf("could not keep the current file, so nothing was changed: %w", err)
	}
	if err := replaceFile(e.Kept, e.Out, job.Src); err != nil {
		_ = os.Remove(aside)
		return title, err
	}
	_ = os.Remove(e.Kept + trashNote)
	noteKept(aside, e.Out, job.Src)
	s.q.mu.Lock()
	for _, j := range s.q.list {
		if j.ID == id {
			j.Edit.Restored, j.Message = true, "The original was put back."
		}
	}
	s.q.save()
	s.q.mu.Unlock()
	s.q.rescan(ctx, id, title)
	return title, nil
}

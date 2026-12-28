package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/roormonger/holyarrs-Media-Toolbox/internal/ffmpeg"
	"github.com/roormonger/holyarrs-Media-Toolbox/internal/pipeline"
)

// Job states.
const (
	stateQueued    = "queued"
	stateRunning   = "running"
	stateDone      = "done"
	stateFailed    = "failed"
	stateSkipped   = "nothing to do"
	stateCancelled = "cancelled"
)

const (
	keptJobs = 200
	keptLog  = 80
	// handedGrace is how long a replacement stays after HolyArrs was told of
	// it and its videos are gone, so a retried import still finds the rest.
	handedGrace = 10 * time.Minute
	// handedMax removes a replacement HolyArrs copied instead of moving.
	handedMax = 48 * time.Hour
	// waitMax is how long HolyArrs waits before it imports the original.
	waitMax = 48 * time.Hour
	// unaskedMax removes a replacement HolyArrs never came back for.
	unaskedMax = 72 * time.Hour
)

var videoExts = map[string]bool{".mkv": true, ".mp4": true, ".m4v": true, ".avi": true, ".ts": true, ".m2ts": true, ".mov": true, ".wmv": true}

// wanted says whether a profile processes this file. Samples are copied, not encoded.
func wanted(path string, types []string) bool {
	return !isSample(path) && slices.Contains(types, strings.TrimPrefix(strings.ToLower(filepath.Ext(path)), "."))
}

func isSample(path string) bool {
	stem := strings.ToLower(strings.TrimSuffix(filepath.Base(path), filepath.Ext(path)))
	return stem == "sample" || strings.HasSuffix(stem, "-sample") || strings.HasSuffix(stem, ".sample")
}

// isVideo says whether a file is a video, whatever a profile makes of it.
func isVideo(path string) bool {
	return !isSample(path) && videoExts[strings.ToLower(filepath.Ext(path))]
}

// Job is one piece of work: a download HolyArrs asked about, or one file
// started by hand.
type Job struct {
	ID    int    `json:"id"`
	Title string `json:"title"`
	State string `json:"state"`
	// Message says why it ended that way, or what it is doing.
	Message  string    `json:"message,omitempty"`
	Progress float64   `json:"progress,omitempty"`
	Log      []string  `json:"log,omitempty"`
	Created  time.Time `json:"created"`
	Finished time.Time `json:"finished,omitzero"`

	// A download: Key names it, Base holds the files, Files are under Base.
	Key   string   `json:"key,omitempty"`
	Base  string   `json:"base,omitempty"`
	Files []string `json:"files,omitempty"`
	// Extra are videos under Base that HolyArrs would not import. They are
	// handed back as they are.
	Extra []string `json:"extra,omitempty"`
	// Ready is the finished folder under the work folder, Videos its encodes.
	Ready  string    `json:"ready,omitempty"`
	Videos []string  `json:"videos,omitempty"`
	Handed time.Time `json:"handed,omitzero"`

	// A download with several videos to re-make is a pack: Pack marks the job
	// HolyArrs hears about, and Todo lists the videos that each become a job
	// of their own. Such a job has Parent set, Part is its video under Base
	// and Out the encode it left in the pack's folder. The pack itself is
	// never worked on, it is finished when its last video job ends.
	Pack   bool     `json:"pack,omitempty"`
	Todo   []string `json:"todo,omitempty"`
	Parent int      `json:"parent,omitempty"`
	Part   string   `json:"part,omitempty"`
	Out    string   `json:"out,omitempty"`
	// Leave are the side files under Base that this video's encode makes unneeded.
	Leave []string `json:"leave,omitempty"`
	// finishing is set while the pack's last files are being put together.
	finishing bool

	// By hand: Src is replaced, or the result goes to DestDir.
	Src     string `json:"src,omitempty"`
	Replace bool   `json:"replace,omitempty"`
	DestDir string `json:"dest_dir,omitempty"`
	// Refused marks a file left alone because it may not be replaced.
	Refused bool `json:"refused,omitempty"`

	// Fix, when set, makes this the fix of a blocked import, from Src.
	Fix *fixJob `json:"fix,omitempty"`
	// Edit, when set, makes this a rewrite of a Library file from its title.
	Edit *editJob `json:"edit,omitempty"`

	// Profile is a copy, so editing or removing a profile leaves queued work
	// as it was. Folder names the granted folder the working files go in.
	Profile *Profile `json:"profile,omitempty"`
	Folder  string   `json:"folder,omitempty"`

	// Rule and RuleName are the saved job this came from, and Grid or From and
	// To the hours it may run.
	Rule     int      `json:"rule,omitempty"`
	RuleName string   `json:"rule_name,omitempty"`
	Grid     []string `json:"grid,omitempty"`
	From     string   `json:"from,omitempty"`
	To       string   `json:"to,omitempty"`

	// For the dashboard.
	Kind     string    `json:"kind,omitempty"` // movie or show
	Protocol string    `json:"protocol,omitempty"`
	Started  time.Time `json:"started,omitzero"`
	// Current is the file being worked on, FPS and Speed how fast.
	Current string       `json:"-"`
	FPS     float64      `json:"-"`
	Speed   float64      `json:"-"`
	Info    *info        `json:"info,omitempty"`
	Results []FileResult `json:"results,omitempty"`
}

func (j *Job) download() bool { return j.Key != "" }
func (j *Job) active() bool   { return j.State == stateQueued || j.State == stateRunning }

// open says whether the job's hours allow it to run at now.
func (j *Job) open(now time.Time) bool { return hoursOpen(j.Grid, j.From, j.To, now) }

// hoursNote says what a job outside its hours waits for.
func (j *Job) hoursNote() string {
	if len(j.Grid) != 7 && j.From != "" {
		return "waiting for " + j.From
	}
	return "waiting for its hours"
}

// jobs is the queue and its history, kept in one file so it outlives restarts.
type jobs struct {
	tools *ffmpeg.Tools
	// set changes when the Settings tab is saved: read it with conf.
	set   settings
	setMu sync.RWMutex
	prefs *prefs
	// folders are the ones the owner gave, by name.
	folders  map[string]string
	profiles *profiles
	state    string // the file the list is kept in

	mu     sync.Mutex
	list   []*Job
	nextID int
	cancel map[int]context.CancelFunc
	wake   chan struct{}
	// looking are the downloads being probed, each closed when that is done.
	looking map[string]chan struct{}

	rules *rules
	stats *stats
	hub   *hub // nil without HolyArrs to ask
	// fixed is told when a blocked import's fix ends.
	fixed func()
}

// downloadsFolder is the one folder the plugin must have. Its working files
// go there, so HolyArrs imports them the way it imports the download.
const downloadsFolder = "downloads"

// workDir is where the plugin keeps its working files inside that
// folder. The owner may pick a folder with their own files in it, and the
// plugin empties folders of its own.
const workDir = ".transcode"

func newJobs(tools *ffmpeg.Tools, set settings, folders map[string]string, profiles *profiles, state string) *jobs {
	q := &jobs{tools: tools, set: set, folders: folders, profiles: profiles, state: state, nextID: 1,
		cancel: map[int]context.CancelFunc{}, wake: make(chan struct{}, 1), looking: map[string]chan struct{}{},
		rules: openRules(filepath.Join(filepath.Dir(state), "rules.json")),
		stats: openStats(filepath.Join(filepath.Dir(state), "totals.json"))}
	// known is whether the list says what is on disk.
	raw, err := os.ReadFile(state)
	known := errors.Is(err, fs.ErrNotExist)
	if err == nil {
		if err := json.Unmarshal(raw, &q.list); err != nil {
			log.Printf("could not read the job list, starting an empty one: %v", err)
			q.list = nil
		} else {
			known = true
		}
	}
	for _, j := range q.list {
		q.nextID = max(q.nextID, j.ID+1)
		if j.State == stateRunning {
			j.State, j.Progress, j.Message = stateQueued, 0, "waiting to start again"
		}
	}
	// Half written files from the last run are no use to anyone.
	for _, f := range folders {
		_ = os.RemoveAll(filepath.Join(f, workDir, "tmp"))
	}
	if known {
		q.removeOrphans()
	}
	return q
}

// removeOrphans removes finished replacements no job in the list owns.
func (q *jobs) removeOrphans() {
	for _, f := range q.folders {
		ready := filepath.Join(f, workDir, "ready")
		entries, _ := os.ReadDir(ready)
		for _, e := range entries {
			dir := filepath.Join(ready, e.Name())
			if !slices.ContainsFunc(q.list, func(j *Job) bool {
				if j.Pack && j.active() && fmt.Sprint(j.ID) == e.Name() {
					return true // its finished videos wait there
				}
				return j.Ready != "" && filepath.Join(q.work(j), filepath.FromSlash(j.Ready)) == dir
			}) {
				if err := os.RemoveAll(dir); err != nil {
					log.Printf("could not remove %s: %v", dir, err)
				}
			}
		}
	}
}

// folderFor is the granted folder a profile's working files go in: its own, or
// downloads when that one is no longer given.
func (q *jobs) folderFor(p Profile) string {
	if q.folders[p.Folder] != "" {
		return p.Folder
	}
	return downloadsFolder
}

// use gives a job its copy of a profile.
func (q *jobs) use(j *Job, p Profile) *Job {
	j.Profile, j.Folder = &p, q.folderFor(p)
	return j
}

// work is the folder a job's working files go in.
func (q *jobs) work(j *Job) string {
	if p := q.folders[j.Folder]; p != "" {
		return p
	}
	return q.folders[downloadsFolder]
}

// conf is the settings as they are now.
func (q *jobs) conf() settings {
	q.setMu.RLock()
	defer q.setMu.RUnlock()
	return q.set
}

func (q *jobs) apply(s settings) {
	q.setMu.Lock()
	q.set = s
	q.setMu.Unlock()
	s.use()
	select {
	case q.wake <- struct{}{}:
	default:
	}
}

// keep has the settings saved in p.
func (q *jobs) keep(p *prefs) {
	q.prefs = p
	q.apply(p.settings())
}

// change saves these settings and uses them from now on.
func (q *jobs) change(values map[string]string) error {
	if err := q.prefs.put(values); err != nil {
		return fmt.Errorf("could not save the settings: %w", err)
	}
	q.apply(q.prefs.settings())
	return nil
}

// save writes the list. Call it with mu held.
func (q *jobs) save() {
	for i := 0; len(q.list) > max(q.conf().KeepJobs, 10) && i < len(q.list); {
		if j := q.list[i]; !q.holds(j) {
			q.list = slices.Delete(q.list, i, i+1)
			continue
		}
		i++
	}
	raw, err := json.Marshal(q.list)
	if err == nil {
		tmp := q.state + ".new"
		if err = os.WriteFile(tmp, raw, 0o600); err == nil {
			err = os.Rename(tmp, q.state)
		}
	}
	if err != nil {
		log.Printf("could not save the job list: %v", err)
	}
}

// holds says whether a job has to stay in the list: it is still to be done,
// or HolyArrs has yet to take its files, or it is a video of a pack that is.
// Call it with mu held.
func (q *jobs) holds(j *Job) bool {
	if j.active() || j.Ready != "" {
		return true
	}
	if j.Parent == 0 {
		return false
	}
	return slices.ContainsFunc(q.list, func(p *Job) bool { return p.ID == j.Parent && (p.active() || p.Ready != "") })
}

// children are the video jobs of a pack. Call it with mu held.
func (q *jobs) children(p *Job) []*Job {
	var out []*Job
	for _, k := range q.list {
		if k.Parent == p.ID {
			out = append(out, k)
		}
	}
	return out
}

// spawn makes a job of its own for each video a pack has to re-make. Call it
// with mu held.
func (q *jobs) spawn(p *Job) {
	for _, rel := range p.Todo {
		var lines []string
		for _, l := range p.Log {
			if strings.HasPrefix(l, filepath.Base(rel)+": ") {
				lines = append(lines, l)
			}
		}
		k := &Job{Title: p.Title, Parent: p.ID, Part: rel, Files: []string{rel}, Base: p.Base, Log: lines,
			Kind: p.Kind, Protocol: p.Protocol, Info: p.Info, Rule: p.Rule, RuleName: p.RuleName,
			Grid: p.Grid, From: p.From, To: p.To, Profile: p.Profile, Folder: p.Folder}
		q.add(k)
	}
}

// refresh sets a pack's state and progress from its video jobs. Call it with
// mu held.
func (q *jobs) refresh(p *Job) {
	if !p.Pack || !p.active() || p.finishing {
		return
	}
	kids := q.children(p)
	if len(kids) == 0 {
		return
	}
	var sum float64
	running, ended := false, 0
	for _, k := range kids {
		running = running || k.State == stateRunning
		if k.active() {
			sum += k.Progress
		} else {
			sum++
			ended++
		}
	}
	p.State, p.Progress = stateQueued, sum/float64(len(kids))
	if running {
		p.State = stateRunning
	}
	p.Message = fmt.Sprintf("%d of %d episodes done", ended, len(kids))
}

// add puts a job in the list. Call it with mu held.
func (q *jobs) add(j *Job) *Job {
	j.ID, j.Created = q.nextID, time.Now()
	q.nextID++
	if j.State == "" {
		j.State = stateQueued
	} else if !j.active() {
		j.Finished = j.Created
	}
	q.list = append(q.list, j)
	q.save()
	select {
	case q.wake <- struct{}{}:
	default:
	}
	return j
}

// snapshot copies the jobs for a page, newest first.
func (q *jobs) snapshot() []Job {
	q.mu.Lock()
	defer q.mu.Unlock()
	out := make([]Job, 0, len(q.list))
	for _, j := range slices.Backward(q.list) {
		c := *j
		c.Log = slices.Clone(j.Log)
		out = append(out, c)
	}
	return out
}

// addManual queues one file started by hand, unless it is already waiting.
func (q *jobs) addManual(src string, p Profile, replace bool, destDir string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, j := range q.list {
		if j.Src == src && j.active() {
			return
		}
	}
	q.add(q.use(&Job{Title: filepath.Base(src), Src: src, Replace: replace, DestDir: destDir}, p))
}

// stop cancels a queued or running job.
func (q *jobs) stop(id int) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, j := range q.list {
		if j.ID != id || !j.active() {
			continue
		}
		if c := q.cancel[id]; c != nil {
			c()
		} else if j.Edit != nil {
			// It never ran, so nothing else will ask. Waits for the lock.
			go q.rescan(context.Background(), 0, j.Edit.TitleID)
		}
		j.State, j.Message, j.Finished = stateCancelled, "cancelled", time.Now()
		q.dropSiblings(j)
		q.save()
	}
}

// run works through the queue until ctx ends.
func (q *jobs) run(ctx context.Context) {
	var wg sync.WaitGroup
	// take holds the number running to the chosen one.
	for range atOnceMax {
		wg.Go(func() {
			for ctx.Err() == nil {
				j, jctx := q.take(ctx)
				if j == nil {
					q.settleAll(ctx)
					select {
					case <-ctx.Done():
					case <-q.wake:
					case <-time.After(5 * time.Second):
					}
					continue
				}
				q.process(jctx, j)
				q.settleAll(ctx)
			}
		})
	}
	wg.Wait()
}

func (q *jobs) take(ctx context.Context) (*Job, context.Context) {
	limit := q.conf().AtOnce
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.cancel) >= limit {
		return nil, nil
	}
	for _, j := range q.list {
		if j.Pack || j.State != stateQueued || !j.open(time.Now()) {
			continue
		}
		jctx, cancel := context.WithCancel(context.WithValue(ctx, patient{}, true))
		q.cancel[j.ID] = cancel
		j.State, j.Message, j.Progress = stateRunning, "starting", 0
		j.Started, j.Results = time.Now(), nil
		q.save()
		return j, jctx
	}
	return nil, nil
}

func (q *jobs) process(ctx context.Context, j *Job) {
	var state, message string
	var err error
	if j.Info == nil && j.Src != "" && q.hub != nil {
		found := q.hub.file(ctx, j.Src)
		q.mu.Lock()
		j.Info = found
		q.mu.Unlock()
	}
	// A manual job notes the file as it was, so a repeat leaves it alone.
	before := signature(j.Src)
	switch {
	case j.Edit != nil:
		state, message, err = q.processEdit(ctx, j)
	case j.Fix != nil:
		state, message, err = q.processFix(ctx, j)
	case j.Parent != 0:
		state, message, err = q.processPart(ctx, j)
	case j.download():
		state, message, err = q.processDownload(ctx, j)
	default:
		state, message, err = q.processFile(ctx, j)
	}
	_ = os.RemoveAll(filepath.Join(q.work(j), workDir, "tmp", fmt.Sprint(j.ID)))

	// However an edit ended, the title may hold others already saved that are
	// waiting on this one for their rescan. Deferred first, so it runs after
	// the job's state is set and the lock is released.
	if j.Edit != nil {
		defer q.rescan(context.WithoutCancel(ctx), 0, j.Edit.TitleID)
	}

	q.mu.Lock()
	defer q.mu.Unlock()
	q.cancel[j.ID]()
	delete(q.cancel, j.ID)
	if j.State == stateCancelled {
		return
	}
	switch {
	case errors.Is(err, context.Canceled):
		j.State, j.Message = stateQueued, "waiting to start again" // the plugin is stopping
	case err != nil:
		j.State, j.Message, j.Finished = stateFailed, err.Error(), time.Now()
		log.Printf("job %d %s: failed: %v", j.ID, j.Title, err)
		q.dropSiblings(j)
	default:
		j.State, j.Message, j.Finished, j.Progress = state, message, time.Now(), 1
		log.Printf("job %d %s: %s: %s", j.ID, j.Title, state, message)
		q.stats.add(j)
	}
	q.save()
	if !errors.Is(err, errChanged) { // what is there now has not been looked at yet
		q.noteDone(j, before)
	}
	if j.Fix != nil && q.fixed != nil {
		q.fixed()
	}
}

// dropSiblings cancels the videos of a pack still waiting once one has failed
// or been cancelled, as the pack cannot be handed back whole. Call it with mu
// held.
func (q *jobs) dropSiblings(j *Job) {
	if j.Parent == 0 {
		return
	}
	for _, k := range q.list {
		if k.Parent == j.Parent && k.State == stateQueued {
			k.State, k.Message, k.Finished = stateCancelled, "another episode of the pack did not finish", time.Now()
		}
	}
}

// noteDone records on the manual job that a file has been worked on.
func (q *jobs) noteDone(j *Job, before string) {
	// A file passed by is looked at again: what stands in the way may change.
	if j.Rule == 0 || j.Src == "" || j.active() || j.Refused {
		return
	}
	outcome := "ok"
	if j.State == stateFailed {
		outcome = "fail"
	}
	q.rules.change(j.Rule, func(r *Rule) {
		if r.Done == nil {
			r.Done = map[string]string{}
		}
		if after := signature(j.Src); after != "" {
			r.Done[j.Src] = outcome + ":" + after
		} else {
			r.Done[j.Src] = outcome + ":" + before
		}
		// A replaced file may have a new name, which is the result.
		if j.Replace && j.State == stateDone && len(j.Results) == 1 {
			to := filepath.Join(filepath.Dir(j.Src), stemOf(filepath.Base(j.Src))+filepath.Ext(j.Results[0].Out))
			r.Done[to] = "ok:" + signature(to)
		}
	})
}

// choices is the profile a job runs with.
func (q *jobs) choices(j *Job) Profile {
	if j.Profile != nil {
		return *j.Profile
	}
	return q.profiles.automatic() // a job saved by an older version has none
}

// encode runs one file through the profile, reporting into j. part and parts
// place this file in the job's progress bar.
func (q *jobs) encode(ctx context.Context, j *Job, src string, part, parts int) (pipeline.Result, error) {
	return q.encodeWith(ctx, j, src, part, parts, q.choices(j), nil)
}

// encodeWith is encode with the profile given, and optionally a plan of its own.
func (q *jobs) encodeWith(ctx context.Context, j *Job, src string, part, parts int, choices Profile, plan func(*ffmpeg.Info) (pipeline.Plan, error)) (pipeline.Result, error) {
	name := filepath.Base(src)
	note := func(level, stage, msg string) {
		q.mu.Lock()
		defer q.mu.Unlock()
		j.Log = append(j.Log, fmt.Sprintf("%s %s: %s", time.Now().Format("15:04:05"), stage, msg))
		if len(j.Log) > keptLog {
			j.Log = j.Log[len(j.Log)-keptLog:]
		}
		if level != "info" || q.conf().LogSteps {
			log.Printf("job %d %s: %s: %s", j.ID, name, stage, msg)
		}
	}
	q.mu.Lock()
	j.Current, j.FPS, j.Speed = name, 0, 0
	q.mu.Unlock()
	profile, err := choices.config()
	if err != nil {
		return pipeline.Result{}, fmt.Errorf("profile %s: %w", choices.Name, err)
	}
	// A download's files are replaced as a set, so only its own count.
	var listed []string
	if j.download() || j.Parent != 0 {
		profile.Subtitles.LeaveOutCounts = true
		files := j.Files
		q.mu.Lock()
		for _, p := range q.list {
			if j.Parent != 0 && p.ID == j.Parent {
				files = p.Files
			}
		}
		q.mu.Unlock()
		listed = []string{}
		for _, rel := range files {
			listed = append(listed, filepath.Join(j.Base, rel))
		}
	}
	return pipeline.Process(ctx, q.tools, pipeline.Request{
		Listed:  listed,
		Src:     src,
		JobDir:  filepath.Join(q.work(j), workDir, "tmp", fmt.Sprint(j.ID), fmt.Sprint(part)),
		Profile: profile,
		Plan:    plan,
		Opt:     pipeline.Options{HWDecode: true},
		Log:     note,
		OnRate: func(fps, speed float64) {
			q.mu.Lock()
			defer q.mu.Unlock()
			j.FPS, j.Speed = fps, speed
		},
		OnProgress: func(f float64, stage string) {
			q.mu.Lock()
			defer q.mu.Unlock()
			j.Progress = (float64(part) + f) / float64(parts)
			j.Message = stage
			if stage != "encoding" {
				j.FPS, j.Speed = 0, 0
			}
			if parts > 1 {
				j.Message = fmt.Sprintf("%s, file %d of %d", stage, part+1, parts)
			}
		},
	})
}

// processDownload builds, in the work folder, the whole download as it should
// be imported: encodes in place of their sources, everything else copied.
func (q *jobs) processDownload(ctx context.Context, j *Job) (string, string, error) {
	ready := filepath.Join(workDir, "ready", fmt.Sprint(j.ID))
	dir := filepath.Join(q.work(j), ready)
	if err := os.RemoveAll(dir); err != nil {
		return "", "", err
	}
	done := false
	defer func() {
		if !done {
			_ = os.RemoveAll(dir)
		}
	}()

	var videos []string
	types := q.choices(j).types()
	for _, rel := range j.Files {
		if wanted(rel, types) {
			videos = append(videos, rel)
		}
	}
	renamed := map[string]string{} // old stem to new stem, by folder
	encodedFrom := map[string]bool{}
	left := map[string]bool{}
	var encoded []string
	for i, rel := range videos {
		start := time.Now()
		res, err := q.encode(ctx, j, filepath.Join(j.Base, rel), i, len(videos))
		if err != nil {
			return "", "", fmt.Errorf("%s: %w", filepath.Base(rel), err)
		}
		if res.Skipped {
			continue
		}
		out := filepath.Join(filepath.Dir(rel), res.OutName)
		if err := move(res.TempPath, filepath.Join(dir, out)); err != nil {
			return "", "", err
		}
		encodedFrom[rel] = true
		encoded = append(encoded, out)
		for _, f := range under(j.Base, res.ExternalLeft) {
			left[f] = true
		}
		q.record(j, filepath.Join(j.Base, rel), res, filepath.Join(dir, out), time.Since(start))
		renamed[stemOf(rel)] = stemOf(out)
	}
	if len(encoded) == 0 {
		return stateSkipped, "no file needed a change", nil
	}
	q.mu.Lock()
	j.Message = "copying the unchanged files"
	q.mu.Unlock()
	for _, rel := range slices.Concat(j.Files, j.Extra) {
		if encodedFrom[rel] || left[rel] {
			continue
		}
		// Subtitles and notes named after a video follow its new name.
		to := rel
		if !isVideo(rel) {
			to = follow(rel, renamed)
		}
		if err := copyFile(ctx, filepath.Join(j.Base, rel), filepath.Join(dir, to)); err != nil {
			return "", "", err
		}
	}
	done = true
	q.mu.Lock()
	j.Ready, j.Videos = filepath.ToSlash(ready), encoded
	q.mu.Unlock()
	return stateDone, fmt.Sprintf("%d of %d video files re-made, waiting for HolyArrs to import", len(encoded), len(videos)), nil
}

// processPart re-makes one video of a pack, leaving it in the pack's folder.
func (q *jobs) processPart(ctx context.Context, j *Job) (string, string, error) {
	start := time.Now()
	src := filepath.Join(j.Base, j.Part)
	res, err := q.encode(ctx, j, src, 0, 1)
	if err != nil {
		return "", "", err
	}
	if res.Skipped {
		why := pipeline.SkipText(res.SkipReason)
		if res.SkipNote != "" {
			why = res.SkipNote
		}
		return stateSkipped, why, nil
	}
	out := filepath.Join(filepath.Dir(j.Part), res.OutName)
	to := filepath.Join(q.work(j), workDir, "ready", fmt.Sprint(j.Parent), out)
	_ = os.Remove(to)
	if err := move(res.TempPath, to); err != nil {
		return "", "", err
	}
	q.record(j, src, res, to, time.Since(start))
	q.mu.Lock()
	j.Out, j.Leave = out, under(j.Base, res.ExternalLeft)
	q.mu.Unlock()
	return stateDone, "re-made", nil
}

// settleAll finishes every pack whose video jobs have all ended.
func (q *jobs) settleAll(ctx context.Context) {
	q.mu.Lock()
	var due []*Job
	for _, p := range q.list {
		if !p.Pack || !p.active() || p.finishing {
			continue
		}
		kids := q.children(p)
		if len(kids) == 0 || slices.ContainsFunc(kids, (*Job).active) {
			continue
		}
		p.finishing = true
		due = append(due, p)
	}
	q.mu.Unlock()
	for _, p := range due {
		q.finish(ctx, p)
	}
}

// finish puts a pack together once its videos are made: the encodes are in
// its folder already, the other files are copied beside them.
func (q *jobs) finish(ctx context.Context, p *Job) {
	ready := filepath.Join(workDir, "ready", fmt.Sprint(p.ID))
	dir := filepath.Join(q.work(p), ready)

	q.mu.Lock()
	p.State, p.Message, p.Progress = stateRunning, "copying the unchanged files", 1
	var failed, cancelled *Job
	var encoded []string
	encodedFrom := map[string]bool{}
	left := map[string]bool{}
	renamed := map[string]string{}
	for _, k := range q.children(p) {
		switch k.State {
		case stateFailed:
			failed = cmp.Or(failed, k)
		case stateCancelled:
			cancelled = cmp.Or(cancelled, k)
		case stateDone:
			encoded = append(encoded, k.Out)
			encodedFrom[k.Part] = true
			for _, f := range k.Leave {
				left[f] = true
			}
			renamed[stemOf(k.Part)] = stemOf(k.Out)
		}
	}
	files, extra, types := slices.Clone(p.Files), slices.Clone(p.Extra), q.choices(p).types()
	q.mu.Unlock()

	end := func(state, message string) {
		q.mu.Lock()
		defer q.mu.Unlock()
		p.finishing = false
		p.State, p.Message, p.Finished, p.Progress = state, message, time.Now(), 1
		q.save()
	}
	remove := func() {
		if err := os.RemoveAll(dir); err != nil {
			log.Printf("could not remove %s: %v", dir, err)
		}
	}
	switch {
	case failed != nil:
		remove()
		end(stateFailed, fmt.Sprintf("%s: %s", filepath.Base(failed.Part), failed.Message))
		log.Printf("job %d %s: failed: %s", p.ID, p.Title, failed.Message)
		return
	case cancelled != nil:
		remove()
		end(stateCancelled, "cancelled")
		return
	case len(encoded) == 0:
		remove()
		end(stateSkipped, "no file needed a change")
		return
	}
	for _, rel := range slices.Concat(files, extra) {
		if encodedFrom[rel] || left[rel] {
			continue
		}
		to := rel
		if !isVideo(rel) {
			to = follow(rel, renamed)
		}
		target := filepath.Join(dir, to)
		if exists(target) {
			continue // copied before a restart
		}
		if err := copyFile(ctx, filepath.Join(p.Base, rel), target); err != nil {
			if ctx.Err() != nil {
				q.mu.Lock()
				p.finishing = false // the plugin is stopping, it goes on at the next start
				q.mu.Unlock()
				return
			}
			remove()
			end(stateFailed, err.Error())
			return
		}
	}
	videos := 0
	for _, rel := range files {
		if wanted(rel, types) {
			videos++
		}
	}
	q.mu.Lock()
	p.Ready, p.Videos = filepath.ToSlash(ready), encoded
	q.mu.Unlock()
	end(stateDone, fmt.Sprintf("%d of %d video files re-made, waiting for HolyArrs to import", len(encoded), videos))
	log.Printf("job %d %s: %s: %s", p.ID, p.Title, stateDone, p.Message)
}

// follow is where a side file goes when videos were renamed: beside its video
// under the new name, or in the folder of subtitles named after it, which is
// how HolyArrs tells whose they are.
func follow(rel string, renamed map[string]string) string {
	for old, now := range renamed {
		if rest, ok := strings.CutPrefix(rel, old+"."); ok {
			return now + "." + rest
		}
		under := filepath.Dir(old) + string(filepath.Separator)
		if filepath.Dir(old) == "." {
			under = ""
		}
		inner, ok := strings.CutPrefix(rel, under)
		if !ok {
			continue
		}
		parts := strings.Split(inner, string(filepath.Separator))
		for i, part := range parts[:len(parts)-1] {
			if strings.EqualFold(part, filepath.Base(old)) {
				parts[i] = filepath.Base(now)
				return under + filepath.Join(parts...)
			}
		}
	}
	return rel
}

func stemOf(rel string) string { return strings.TrimSuffix(rel, filepath.Ext(rel)) }

func (q *jobs) processFile(ctx context.Context, j *Job) (string, string, error) {
	start := time.Now()
	was := signature(j.Src)
	// allowed asks whether the file may be replaced, and marks the job when it
	// may not.
	allowed := func() (string, error) {
		if !j.Replace {
			return "", nil
		}
		err := q.shelf().mayReplaceFile(ctx, j.Src)
		var why refused
		if errors.As(err, &why) {
			q.mu.Lock()
			j.Refused = true
			q.mu.Unlock()
			return string(why), nil
		}
		return "", err
	}
	if why, err := allowed(); why != "" || err != nil {
		return stateSkipped, why, err
	}
	res, err := q.encode(ctx, j, j.Src, 0, 1)
	if err != nil {
		return "", "", err
	}
	if res.Skipped {
		why := pipeline.SkipText(res.SkipReason)
		if res.SkipNote != "" {
			why = res.SkipNote
		}
		return stateSkipped, why, nil
	}
	made := result(j.Src, res)
	if made.After.Video == "" {
		if after, err := q.tools.Probe(ctx, res.TempPath); err == nil {
			made.After = describe(res.OutName, res.OutSize, after)
		}
	}
	made.Seconds = int(time.Since(start).Seconds())
	keep := func() {
		q.mu.Lock()
		defer q.mu.Unlock()
		j.Results = append(j.Results, made)
	}
	if j.Replace {
		// The name stays, so HolyArrs keeps knowing the file; only the file
		// type can change.
		to := filepath.Join(filepath.Dir(j.Src), stemOf(filepath.Base(j.Src))+filepath.Ext(res.OutName))
		if to != j.Src && exists(to) {
			return "", "", fmt.Errorf("%s is already there; the original was not replaced", to)
		}
		// It may have been protected while the new file was being made.
		if why, err := allowed(); why != "" || err != nil {
			return stateSkipped, why, err
		}
		if signature(j.Src) != was {
			return "", "", errChanged
		}
		kept := ""
		if q.conf().KeepDays > 0 {
			var err error
			if kept, err = keepOriginal(ctx, q.trashRoot(j.Src), j.Src, time.Now()); err != nil {
				return "", "", fmt.Errorf("could not keep the original, so it was not replaced: %w", err)
			}
		}
		if err := swapFile(ctx, res.TempPath, j.Src, to, was); err != nil {
			if kept != "" && exists(j.Src) {
				_ = os.Remove(kept)
			}
			return "", "", err
		}
		noteKept(kept, j.Src, to)
		keep()
		if kept != "" {
			return stateDone, "replaced " + to + ", original kept at " + kept, nil
		}
		return stateDone, "replaced " + to, nil
	}
	to := filepath.Join(j.DestDir, res.OutName)
	if exists(to) {
		return "", "", fmt.Errorf("%s is already there; nothing was overwritten", to)
	}
	if err := publishIf(ctx, res.TempPath, to, ctx.Err); err != nil {
		return "", "", err
	}
	keep()
	// The subtitle files the profile picked go with it. A replaced original keeps its own.
	for _, x := range res.ExternalKeep {
		for _, from := range []string{x.Path, x.Companion} {
			if from == "" {
				continue
			}
			beside := filepath.Join(j.DestDir, sideName(j.Src, res.OutName, x, filepath.Ext(from)))
			if exists(beside) {
				continue
			}
			if err := copyFile(ctx, from, beside); err != nil {
				return "", "", err
			}
		}
	}
	return stateDone, "saved " + to, nil
}

// under gives the paths relative to base.
func under(base string, paths []string) []string {
	var out []string
	for _, p := range paths {
		if rel, err := filepath.Rel(base, p); err == nil && filepath.IsLocal(rel) {
			out = append(out, rel)
		}
	}
	return out
}

// sideName is what a subtitle file of src is called beside the result: named after the
// result, keeping what its own name said about it.
func sideName(src, out string, x pipeline.ExternalSub, ext string) string {
	rest, ok := strings.CutPrefix(filepath.Base(x.Path), stemOf(filepath.Base(src)))
	if ok && strings.HasPrefix(rest, ".") {
		return stemOf(out) + stemOf(rest) + ext
	}
	name := stemOf(out) + "." + x.Lang
	if x.Forced {
		name += ".forced"
	}
	if x.SDH {
		name += ".sdh"
	}
	return name + ext
}

// record notes a re-made video of a download, at its place at.
func (q *jobs) record(j *Job, src string, res pipeline.Result, at string, spent time.Duration) {
	made := result(src, res)
	made.Seconds = int(spent.Seconds())
	if made.After.Video == "" {
		if after, err := q.tools.Probe(context.Background(), at); err == nil {
			made.After = describe(res.OutName, res.OutSize, after)
		}
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	j.Results = append(j.Results, made)
}

// forget removes one finished job from the list, or all of them with id 0. A
// replacement HolyArrs has yet to take stays.
func (q *jobs) forget(id int) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.list = slices.DeleteFunc(q.list, func(j *Job) bool {
		return (id == 0 || j.ID == id) && !q.holds(j)
	})
	q.save()
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

// publish puts a finished file at to.
func publish(from, to string) error {
	return publishIf(context.Background(), from, to, func() error { return nil })
}

// publishIf is publish with a last question right before to is written. On one
// disk that is a rename. From another disk the file is copied under a hidden
// name first, so nothing ever sees half a file. from stays until to is there:
// it can be the only copy there is.
func publishIf(ctx context.Context, from, to string, still func() error) error {
	if err := still(); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(to), 0o777); err != nil {
		return err
	}
	if os.Rename(from, to) == nil {
		return nil
	}
	tmp := filepath.Join(filepath.Dir(to), ".transcode-"+filepath.Base(to)+".part")
	if st, err := os.Stat(tmp); err == nil && time.Since(st.ModTime()) > time.Minute {
		_ = os.Remove(tmp) // left by a copy that was cut off
	}
	if err := copyFile(ctx, from, tmp); err != nil {
		return err
	}
	err := still()
	if err == nil {
		err = os.Rename(tmp, to)
	}
	if err != nil {
		_ = os.Remove(tmp)
		return err
	}
	_ = os.Remove(from) // to is in place, so a leftover is no failure
	return nil
}

var errChanged = errors.New("the file changed while the new one was being made, so it was not replaced")

// replaceFile puts the encode at to and removes src. src is only removed once
// the new file is in place.
func replaceFile(from, src, to string) error {
	return swapFile(context.Background(), from, src, to, signature(src))
}

// swapFile is replaceFile for a job that began when src had the signature was.
func swapFile(ctx context.Context, from, src, to, was string) error {
	if to != src && exists(to) {
		return fmt.Errorf("%s is already there; the original was not replaced", to)
	}
	if err := publishIf(ctx, from, to, func() error {
		if ctx.Err() == nil && signature(src) != was {
			return errChanged
		}
		return ctx.Err()
	}); err != nil {
		return err
	}
	if to == src {
		return nil
	}
	return os.Remove(src)
}

// move renames a file, copying it when the two places cannot be renamed between.
func move(from, to string) error {
	if err := os.MkdirAll(filepath.Dir(to), 0o777); err != nil {
		return err
	}
	if os.Rename(from, to) == nil {
		return nil
	}
	if err := copyFile(context.Background(), from, to); err != nil {
		return err
	}
	return os.Remove(from)
}

// ctxReader stops a long copy when its job is cancelled.
type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}

// copyFile copies to a new file. A source that is not there is left out: a
// torrent can list files it never fetched.
func copyFile(ctx context.Context, from, to string) (err error) {
	in, err := os.Open(from)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(to), 0o777); err != nil {
		return err
	}
	out, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o666)
	if err != nil {
		return err
	}
	defer func() {
		if cerr := out.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			_ = os.Remove(to)
		}
	}()
	_, err = io.Copy(out, ctxReader{ctx, in})
	return err
}

// downloadID is the download a job's key was made from.
func (j *Job) downloadID() int64 {
	id, _, _ := strings.Cut(j.Key, "-")
	n, _ := strconv.ParseInt(id, 10, 64)
	return n
}

// waiting says whether any replacement is still on disk.
func (q *jobs) waiting() bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return slices.ContainsFunc(q.list, func(j *Job) bool { return j.Ready != "" && !j.active() })
}

// sweep removes replacements HolyArrs has taken or has no more use for.
func (q *jobs) sweep(now time.Time) {
	q.emptyTrash(now)
	var ended func(int64) bool
	if q.hub != nil && q.waiting() {
		ended = q.hub.ended(context.Background())
	}
	// The Library is asked afterwards, without holding up the jobs.
	for _, l := range q.clear(now, ended) {
		if message := q.hub.outcome(context.Background(), l); message != "" {
			q.mu.Lock()
			l.job.Message = message
			q.save()
			q.mu.Unlock()
		}
	}
}

// clear removes the replacements whose time is up, and returns those whose
// files were still in place.
func (q *jobs) clear(now time.Time, ended func(int64) bool) (unsure []leftover) {
	q.mu.Lock()
	defer q.mu.Unlock()
	changed := false
	for _, j := range q.list {
		// HolyArrs has imported the original by now.
		if j.download() && j.State == stateQueued && now.Sub(j.Created) > waitMax {
			j.State, j.Message, j.Finished, changed = stateCancelled, "HolyArrs stopped waiting and imported the original", now, true
		}
		if j.Ready == "" || j.active() {
			continue
		}
		dir := filepath.Join(q.work(j), filepath.FromSlash(j.Ready))
		left := slices.ContainsFunc(j.Videos, func(v string) bool { return exists(filepath.Join(dir, v)) })
		age := now.Sub(j.Handed)
		// Once HolyArrs is finished with the download the files are no use,
		// wherever they are. The grace lets a waiting import ask first.
		since := j.Handed
		if since.IsZero() {
			since = j.Finished
		}
		over := ended != nil && ended(j.downloadID()) && now.Sub(since) >= handedGrace
		switch {
		case over:
		case j.Handed.IsZero():
			if now.Sub(j.Finished) < unaskedMax {
				continue
			}
		case age < handedGrace || (left && age < handedMax):
			continue
		}
		l := leftIn(j, dir)
		if err := os.RemoveAll(dir); err != nil {
			log.Printf("could not remove %s: %v", dir, err)
			continue
		}
		j.Ready, j.Message, changed = "", "imported", true
		switch {
		case j.Handed.IsZero():
			j.Message = "removed: HolyArrs never asked for it"
		case left:
			// Stands when the Library can't be asked.
			l.ending = "removed after two days"
			if over {
				l.ending = "removed: HolyArrs is done with the download"
			}
			j.Message = l.ending
			unsure = append(unsure, l)
		}
	}
	if changed {
		q.save()
	}
	return unsure
}

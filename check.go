package main

import (
	"cmp"
	"context"
	"crypto/sha256"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/roormonger/holyarrs-Media-Toolbox/internal/pipeline"
)

// listedMax is how many files HolyArrs sends: a list that long may be cut short.
const listedMax = 100

// lookWait is how long a first question waits for the files to be read, so a
// download with nothing to do is not held for a minute. Reading that takes
// longer goes on by itself: HolyArrs gives up on a slow answer and would
// import without this plugin.
var lookWait = 30 * time.Second

// fileRef names a file by the granted folder it is in.
type fileRef struct {
	Folder string `json:"folder"`
	Path   string `json:"path"`
}

// checkJob is what HolyArrs asks about one finished download.
type checkJob struct {
	DownloadID int64  `json:"download_id"`
	Kind       string `json:"kind"`
	Title      string `json:"title"`
	Protocol   string `json:"protocol"`
	// ImportFiles are the files HolyArrs would import. A HolyArrs that does
	// not send it leaves it nil.
	ImportFiles []fileRef `json:"import_files"`
	// Files are everything in the download.
	Files []fileRef `json:"files"`
}

// handBack are the video types HolyArrs knows, discs among them.
var handBack = map[string]bool{".mkv": true, ".mp4": true, ".m4v": true, ".avi": true, ".ts": true, ".m2ts": true,
	".mov": true, ".wmv": true, ".webm": true, ".mpg": true, ".mpeg": true,
	".iso": true, ".img": true, ".vob": true, ".ifo": true, ".bdmv": true, ".mts": true}

type checkAnswer struct {
	Answer string `json:"answer"`
	Reason string `json:"reason,omitempty"`
	Folder string `json:"folder,omitempty"`
	Path   string `json:"path,omitempty"`
}

// check answers one question from HolyArrs. It is asked again every minute
// while the answer is wait.
func (q *jobs) check(ctx context.Context, in checkJob) checkAnswer {
	if in.Kind == "album" {
		return checkAnswer{Answer: "pass", Reason: "music is not processed"}
	}
	if !q.rules.anyAuto() {
		return checkAnswer{Answer: "pass", Reason: "no auto job is on"}
	}
	// Without the list there is no telling which files will be imported, and
	// the rest of a season pack must not be worked on.
	if in.ImportFiles == nil {
		return checkAnswer{Answer: "pass", Reason: "this HolyArrs does not say which files it imports"}
	}
	var files []string
	for _, f := range in.ImportFiles {
		if root := q.folders[f.Folder]; root != "" {
			files = append(files, filepath.Join(root, filepath.FromSlash(f.Path)))
		}
	}
	if len(files) == 0 {
		return checkAnswer{Answer: "pass", Reason: "HolyArrs lists nothing to import from this plugin's folders"}
	}
	key := downloadKey(in.DownloadID, files)

	q.mu.Lock()
	if j := q.byKey(key); j != nil {
		defer q.mu.Unlock()
		return q.answer(j)
	}
	looked := q.looking[key]
	if looked == nil {
		looked = make(chan struct{})
		q.looking[key] = looked
		go func() {
			j := q.look(ctx, key, in, files)
			q.mu.Lock()
			defer q.mu.Unlock()
			if ctx.Err() == nil {
				q.add(j)
				if j.Pack {
					q.spawn(j)
				}
			}
			delete(q.looking, key)
			close(looked)
		}()
	}
	q.mu.Unlock()

	select {
	case <-looked:
	case <-ctx.Done():
	case <-time.After(lookWait):
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if j := q.byKey(key); j != nil {
		return q.answer(j)
	}
	return checkAnswer{Answer: "wait", Reason: "starting"}
}

func downloadKey(id int64, files []string) string {
	sum := sha256.Sum256([]byte(strings.Join(files, "\n")))
	return fmt.Sprintf("%d-%x", id, sum[:6])
}

// byKey is the newest job for a download. Call it with mu held.
func (q *jobs) byKey(key string) *Job {
	for i := len(q.list) - 1; i >= 0; i-- {
		if q.list[i].Key == key {
			return q.list[i]
		}
	}
	return nil
}

// look probes a download's videos and decides whether there is work to do. It
// returns the job to record, whatever it decided.
func (q *jobs) look(ctx context.Context, key string, in checkJob, files []string) *Job {
	j := &Job{Key: key, Title: in.Title, Kind: in.Kind, Protocol: in.Protocol}
	skip := func(why string) *Job {
		j.State, j.Message = stateSkipped, why
		return j
	}
	switch {
	case len(files) >= listedMax, in.Kind == "show" && len(in.Files) >= listedMax:
		return skip(fmt.Sprintf("this download has %d files or more, too many to be listed in full", listedMax))
	}
	// Files a torrent never fetched are listed but not there.
	var there []string
	for _, f := range files {
		if st, err := os.Lstat(f); err == nil && st.Mode().Type()&fs.ModeType == 0 {
			there = append(there, f)
		}
	}
	if len(there) == 0 {
		return skip("none of the listed files are there")
	}
	var roots []string
	for _, r := range q.folders {
		roots = append(roots, r)
	}
	// A season pack can hold an episode the show does not list. HolyArrs does
	// not import it, and loses it unless it is handed back with the rest.
	var extra []string
	if in.Kind == "show" {
		for _, f := range in.Files {
			root := q.folders[f.Folder]
			if root == "" {
				continue
			}
			p := filepath.Join(root, filepath.FromSlash(f.Path))
			if !handBack[strings.ToLower(filepath.Ext(p))] || slices.Contains(files, p) {
				continue
			}
			if st, err := os.Lstat(p); err == nil && st.Mode().IsRegular() {
				extra = append(extra, p)
			}
		}
	}
	j.Base = baseOf(slices.Concat(there, extra), roots)
	for _, f := range extra {
		rel, err := filepath.Rel(j.Base, f)
		if err != nil || !filepath.IsLocal(rel) {
			return skip("the files do not share one folder")
		}
		j.Extra = append(j.Extra, rel)
	}
	var lookup error = errNoFolder
	if q.hub != nil {
		j.Info, lookup = q.hub.download(ctx, in.DownloadID)
	}
	var folders []int64
	if j.Info != nil {
		folders = j.Info.Folders
	}
	rule, ok, err := q.rules.match(in.Kind, folders, lookup != nil)
	switch {
	case err != nil:
		log.Printf("check %q: %v", in.Title, lookup)
		return skip(fmt.Sprintf("its Library folder could not be read: %v", lookup))
	case !ok:
		return skip("no auto job matches this download")
	}
	j.Rule, j.RuleName, j.Grid, j.From, j.To = rule.ID, rule.Name, rule.Grid, rule.From, rule.To
	q.use(j, q.profileFor(rule.Profile))
	profile, err := j.Profile.config()
	if err != nil {
		j.State, j.Message = stateFailed, fmt.Sprintf("profile %s: %v", j.Profile.Name, err)
		return j
	}
	needs, videos := 0, 0
	var why []string
	for _, f := range there {
		rel, err := filepath.Rel(j.Base, f)
		if err != nil || !filepath.IsLocal(rel) {
			return skip("the files do not share one folder")
		}
		j.Files = append(j.Files, rel)
		if !wanted(rel, profile.Files.Extensions) {
			continue
		}
		videos++
		probe, cancel := context.WithTimeout(ctx, 2*time.Minute)
		info, err := q.tools.Probe(probe, f)
		cancel()
		if err != nil {
			j.State, j.Message = stateFailed, fmt.Sprintf("could not read %s: %v", filepath.Base(f), err)
			return j
		}
		var ext []pipeline.ExternalSub
		if profile.Subtitles.External != "ignore" {
			ext = pipeline.Externals(f, there)
		}
		asDownload := pipeline.ForSource(profile, f)
		asDownload.Subtitles.LeaveOutCounts = true
		if plan := pipeline.MakePlanWith(info, asDownload, ext); plan.Skip {
			why = append(why, pipeline.SkipText(plan.SkipReason))
		} else {
			needs++
			j.Todo = append(j.Todo, rel)
			j.Log = append(j.Log, filepath.Base(f)+": "+plan.Headline())
		}
	}
	switch {
	case videos == 0:
		return skip("no video files")
	case needs == 0:
		return skip(why[0])
	}
	j.State, j.Message = stateQueued, fmt.Sprintf("%d of %d video files to process", needs, videos)
	j.Pack = needs > 1
	return j
}

// baseOf is the folder the files are handed back relative to: the one above
// what they share, so a download's own folder name survives, but never above
// a folder the plugin was given.
func baseOf(files, roots []string) string {
	base := filepath.Dir(files[0])
	for _, f := range files[1:] {
		for {
			if rel, err := filepath.Rel(base, f); err == nil && filepath.IsLocal(rel) || filepath.Dir(base) == base {
				break
			}
			base = filepath.Dir(base)
		}
	}
	for _, r := range roots {
		if filepath.Clean(r) == base {
			return base
		}
	}
	return filepath.Dir(base)
}

// answer says what HolyArrs is told about a job. Call it with mu held.
func (q *jobs) answer(j *Job) checkAnswer {
	q.refresh(j)
	switch j.State {
	case stateQueued, stateRunning:
		// HolyArrs shows this after the plugin's name, in a narrow column.
		reason := "waiting"
		if j.State == stateQueued && !j.open(time.Now()) {
			reason = j.hoursNote()
		}
		if j.State == stateRunning {
			reason = fmt.Sprintf("%d%%", int(j.Progress*100))
			if strings.HasPrefix(j.Message, "verifying") {
				reason = "checking " + reason
			}
		}
		return checkAnswer{Answer: "wait", Reason: reason}
	case stateDone:
		if j.Ready != "" && exists(filepath.Join(q.work(j), filepath.FromSlash(j.Ready))) {
			j.Handed = time.Now()
			q.save()
			return checkAnswer{Answer: "replace", Folder: cmp.Or(j.Folder, downloadsFolder), Path: j.Ready}
		}
		// Asked again after the files are gone: make them again.
		if j.Pack {
			q.list = slices.DeleteFunc(q.list, func(k *Job) bool { return k.Parent == j.ID })
			q.spawn(j)
		}
		j.State, j.Message, j.Ready, j.Handed = stateQueued, "made again", "", time.Time{}
		j.Created = time.Now()
		q.save()
		select {
		case q.wake <- struct{}{}:
		default:
		}
		return checkAnswer{Answer: "wait", Reason: "waiting"}
	case stateFailed:
		if q.conf().HoldOnFailure {
			return checkAnswer{Answer: "review", Reason: j.Message}
		}
	}
	return checkAnswer{Answer: "pass", Reason: j.Message}
}

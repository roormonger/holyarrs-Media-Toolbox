// Fix blocked imports: downloads HolyArrs would not import over their audio.
// A person says which tracks to keep, in what order and with what tags, may
// pick a profile to transcode the picture with, and the corrected file is
// written into the title's Library folder and imported by hand. The download
// itself is never changed. Ported from Media Tidy
// (github.com/deranjer/media-tidy), by the same author.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/roormonger/holyarrs-Media-Toolbox/internal/ffmpeg"
	"github.com/roormonger/holyarrs-Media-Toolbox/internal/lang"
	"github.com/roormonger/holyarrs-Media-Toolbox/internal/pipeline"
)

// importDir is where corrected files wait in a Library folder until HolyArrs
// takes them. HolyArrs' import by hand reads Library folders, and its scans
// skip folders whose name starts with a dot.
var importDir = filepath.Join(workDir, "import")

// HolyArrs' own play length limits.
const (
	runtimeCheckFloor = 20 // minutes; shorter titles are not checked
	runtimeShare      = 0.15
	runtimeFloorSecs  = 12 * 60
	runtimeLongShare  = 0.50
	runtimeLongFloor  = 30 * 60
)

// fixJob is what a queued fix of a blocked import needs.
type fixJob struct {
	SlotID     int64    `json:"slot_id"`
	DownloadID int64    `json:"download_id"`
	TitleID    int64    `json:"title_id"`
	Root       string   `json:"root"` // the Library folder it goes to
	Spec       string   `json:"spec"` // the chosen tracks, see pipeline.ParseChoices
	Need       []string `json:"need"` // languages, one or all of which it must have
	Any        bool     `json:"any"`
	Replace    int64    `json:"replace,omitempty"` // the file it takes the place of
	Importing  bool     `json:"importing,omitempty"`
}

type titleVersion struct {
	ID       int64    `json:"id"`
	Label    string   `json:"label"`
	FolderID int64    `json:"library_folder_id"`
	Audio    []string `json:"audio_languages"`
	LookOnly bool     `json:"look_only"`
}

// libFile is one of the title's files.
type libFile struct {
	VersionID    int64 // the version it belongs to; a show\'s title lists no Slots
	ID           int64
	SlotIDs      []int64
	RelativePath string
	Size         int64
	State        string
	Protected    bool
	lookOnly     bool // of its version
	folder       int64
}

// blockedTitle is what a fix needs to know of one title.
type blockedTitle struct {
	Kind     string   `json:"kind"`
	Name     string   `json:"name"`
	Year     int      `json:"year"`
	Original string   `json:"original_language"`
	Artwork  []string `json:"artwork"`
	Runtime  int      `json:"runtime_minutes"`
	Slots    []struct {
		ID        int64  `json:"id"`
		VersionID int64  `json:"version_id"`
		State     string `json:"state"`
		File      *struct {
			ID int64
		} `json:"file"`
	} `json:"slots"`
	Versions []titleVersion `json:"-"`
	Files    []libFile      `json:"-"`
}

// slotFile is the file HolyArrs would replace: the one its Slot points to, or
// 0 when HolyArrs doesn't say.
func (t *blockedTitle) slotFile(slot int64) int64 {
	for _, s := range t.Slots {
		if s.ID == slot && s.File != nil {
			return s.File.ID
		}
	}
	return 0
}

// need is the languages a file must have before it may go in: every one the
// Version asks for, or else (any) the title's own language.
func (t *blockedTitle) need(version string) (langs []string, any bool, folder int64, lookOnly bool) {
	for _, v := range t.Versions {
		if v.Label != version {
			continue
		}
		folder, lookOnly = v.FolderID, v.LookOnly
		if len(v.Audio) > 0 {
			return v.Audio, false, folder, lookOnly
		}
	}
	if t.Original != "" {
		return []string{t.Original}, true, folder, lookOnly
	}
	return nil, false, folder, lookOnly
}

// filesOf are the present files of a Slot.
func filesOf(files []libFile, slot int64) []libFile {
	var out []libFile
	for _, f := range files {
		if f.State == "present" && slices.Contains(f.SlotIDs, slot) {
			out = append(out, f)
		}
	}
	return out
}

func (h *hub) copies(ctx context.Context, title int64) (files []libFile, versions []titleVersion, err error) {
	var out struct {
		Files    []libFile      `json:"files"`
		Versions []titleVersion `json:"versions"`
	}
	err = h.get(ctx, fmt.Sprintf("/api/v1/titles/%d/copies", title), &out)
	return out.Files, out.Versions, err
}

func (h *hub) blockedTitle(ctx context.Context, id int64) (*blockedTitle, error) {
	var t blockedTitle
	if err := h.get(ctx, fmt.Sprintf("/api/v1/titles/%d", id), &t); err != nil {
		return nil, err
	}
	// The title itself leaves out its Library folders for plugins; the list of
	// its files names them.
	var err error
	t.Files, t.Versions, err = h.copies(ctx, id)
	return &t, err
}

type episodeRef struct {
	SlotID  int64  `json:"slot_id"`
	Season  int    `json:"season"`
	Episode int    `json:"episode"`
	Label   string `json:"label"`
	State   string `json:"state"`
}

type seenFile struct {
	path, name string // path is with the save folder
	size       int64
}

// blockedEntry is one Slot whose download was not imported.
type blockedEntry struct {
	SlotID, DownloadID, TitleID int64
	Title, Version, Kind        string
	Year                        int
	Reason                      string
	HasCopy                     bool
	Folder                      string     // the download's folder or file
	Files                       []seenFile // its files, as the Downloader sees them
	File                        string     // the one video, when HolyArrs names it
	Episode                     *episodeRef
}

func (e blockedEntry) name() string {
	n := e.Title
	if e.Year > 0 {
		n += fmt.Sprintf(" (%d)", e.Year)
	}
	if e.Episode != nil {
		n += " " + e.Episode.Label
	}
	return n
}

func hasFile(state string) bool { return state == "in_library" || state == "better_wanted" }

// aboutAudio says whether HolyArrs' reason is one the tracks can answer.
func aboutAudio(reason string) bool {
	reason = strings.ToLower(reason)
	return strings.Contains(reason, "audio") && !strings.Contains(reason, "likely a fake")
}

// blocked reads the imports waiting in Review and the refused ones. Those in
// fixing are listed whatever HolyArrs says of them.
func (h *hub) blocked(ctx context.Context, fixing map[int64]bool) ([]blockedEntry, error) {
	var dec struct {
		Items []struct {
			SlotID       int64       `json:"slot_id"`
			TitleID      int64       `json:"title_id"`
			Title        string      `json:"title"`
			Year         int         `json:"year"`
			Version      string      `json:"version"`
			Reason       string      `json:"reason"`
			HasCopy      bool        `json:"has_copy"`
			Kind         string      `json:"kind"`
			Episode      *episodeRef `json:"episode"`
			DownloadID   int64       `json:"download_id"`
			ImportFile   string      `json:"import_file"`
			ImportFolder string      `json:"import_folder"`
		} `json:"items"`
	}
	if err := h.get(ctx, "/api/v1/needs-decision", &dec); err != nil {
		return nil, fmt.Errorf("reading Review: %w", err)
	}
	var view struct {
		Downloads []struct {
			ID        int64        `json:"id"`
			Phase     string       `json:"phase"`
			TitleID   int64        `json:"title_id"`
			Title     string       `json:"title"`
			Year      int          `json:"year"`
			Version   string       `json:"version"`
			Kind      string       `json:"kind"`
			Refused   string       `json:"refused_why"`
			SlotState string       `json:"slot_state"`
			Episodes  []episodeRef `json:"episodes"`
		} `json:"downloads"`
	}
	if err := h.get(ctx, "/api/v1/downloads/view?limit=500", &view); err != nil {
		return nil, fmt.Errorf("reading downloads: %w", err)
	}
	// Most imports wait for reasons no track can answer.
	worth := func(download int64, reason string) bool {
		return reason == "" || aboutAudio(reason) || fixing[download]
	}
	// The view leaves the paths out for plugins; the plain list has them.
	var raw struct {
		Downloads []struct {
			ID        int64
			SavePath  string
			FilesSeen []struct {
				Name string `json:"name"`
				Size int64  `json:"size"`
			}
		} `json:"downloads"`
	}
	if err := h.get(ctx, "/api/v1/downloads?limit=500", &raw); err != nil {
		return nil, fmt.Errorf("reading downloads: %w", err)
	}
	folders, files := map[int64]string{}, map[int64][]seenFile{}
	for _, d := range raw.Downloads {
		folders[d.ID] = d.SavePath
		for _, f := range d.FilesSeen {
			files[d.ID] = append(files[d.ID], seenFile{strings.TrimRight(d.SavePath, `/\`) + "/" + f.Name, f.Name, f.Size})
		}
	}
	var out []blockedEntry
	seen := map[int64]bool{}
	for _, i := range dec.Items {
		if i.DownloadID == 0 || (i.Kind != "movie" && i.Kind != "show") || !worth(i.DownloadID, i.Reason) {
			continue // nothing arrived, music, or nothing tracks can answer
		}
		e := blockedEntry{SlotID: i.SlotID, DownloadID: i.DownloadID, TitleID: i.TitleID, Title: i.Title, Version: i.Version, Kind: i.Kind,
			Year: i.Year, Reason: i.Reason, HasCopy: i.HasCopy, Folder: i.ImportFolder, File: i.ImportFile, Files: files[i.DownloadID], Episode: i.Episode}
		if e.Folder == "" {
			e.Folder = folders[i.DownloadID]
		}
		seen[e.SlotID] = true
		out = append(out, e)
	}
	for _, d := range view.Downloads {
		if d.ID == 0 || d.Phase != "import_refused" || !worth(d.ID, d.Refused) || (d.Kind != "movie" && d.Kind != "show") {
			continue
		}
		e := blockedEntry{DownloadID: d.ID, TitleID: d.TitleID, Title: d.Title, Year: d.Year, Version: d.Version, Kind: d.Kind,
			Reason: d.Refused, HasCopy: hasFile(d.SlotState), Folder: folders[d.ID], Files: files[d.ID]}
		if d.Kind == "show" {
			for _, ep := range d.Episodes {
				if ep.SlotID == 0 || seen[ep.SlotID] {
					continue
				}
				seen[ep.SlotID] = true
				one := e
				one.SlotID, one.Episode, one.HasCopy = ep.SlotID, &ep, hasFile(ep.State)
				out = append(out, one)
			}
			continue
		}
		t, err := h.blockedTitle(ctx, d.TitleID)
		if err != nil {
			continue
		}
		for _, v := range t.Versions {
			for _, s := range t.Slots {
				if v.Label == d.Version && s.VersionID == v.ID {
					e.SlotID, e.HasCopy = s.ID, hasFile(s.State)
				}
			}
		}
		if e.SlotID > 0 && !seen[e.SlotID] {
			seen[e.SlotID] = true
			out = append(out, e)
		}
	}
	return out, nil
}

// locate finds a path of the Downloader's, or of HolyArrs', in the downloads
// folder. The Downloader may know the same folder by another name, so each
// shorter end of the path is tried until one is there.
func locate(root, p string) string {
	if root == "" || p == "" {
		return ""
	}
	if rel, err := filepath.Rel(root, p); err == nil && filepath.IsLocal(rel) {
		if _, err := os.Stat(p); err == nil && rel != "." {
			return p
		}
		return ""
	}
	parts := strings.FieldsFunc(p, func(r rune) bool { return r == '/' || r == '\\' })
	for i := range parts {
		rel := filepath.Join(parts[i:]...)
		if !filepath.IsLocal(rel) {
			continue
		}
		full := filepath.Join(root, rel)
		if _, err := os.Stat(full); err == nil {
			return full
		}
	}
	return ""
}

var (
	episodeRe = regexp.MustCompile(`(?i)(?:^|[^a-z0-9])s(\d{1,4})[ ._-]?((?:e\d{1,4}[ ._-]?(?:-?e?\d{1,4}(?:[ ._-]|$))?)+)`)
	numberRe  = regexp.MustCompile(`\d+`)
)

// videosAt lists the videos at p, a folder or one file, samples left out.
func videosAt(p string) []string {
	var out []string
	n := 0
	_ = filepath.WalkDir(p, func(f string, d fs.DirEntry, err error) error {
		if n++; n > 5000 {
			return filepath.SkipAll
		}
		if err == nil && d.Type().IsRegular() && isVideo(f) {
			out = append(out, f)
		}
		return nil
	})
	return out
}

// episodesOf reads the season and episodes a file name holds.
func episodesOf(name string) (season int, eps []int) {
	x := episodeRe.FindStringSubmatch(name)
	if x == nil {
		return 0, nil
	}
	season, _ = strconv.Atoi(x[1])
	for _, n := range numberRe.FindAllString(x[2], -1) {
		e, _ := strconv.Atoi(n)
		eps = append(eps, e)
	}
	return season, eps
}

const goneFiles = "The download isn't in the downloads folder you gave this plugin, or its files are gone."

// candidates are the download's videos, samples left out.
func candidates(downloads string, e blockedEntry) ([]string, string) {
	if len(e.Files) == 0 {
		at := locate(downloads, e.Folder)
		if at == "" || filepath.Clean(at) == filepath.Clean(downloads) {
			return nil, goneFiles
		}
		return videosAt(at), ""
	}
	var out []string
	named := false
	for _, f := range e.Files {
		if !isVideo(f.path) {
			continue
		}
		named = true
		p := locate(downloads, f.path)
		if st, err := os.Stat(p); p != "" && err == nil && st.Mode().IsRegular() && (f.size == 0 || st.Size() == f.size) {
			out = append(out, p)
		}
	}
	if !named {
		// Archives: HolyArrs or the Downloader unpacked them in the folder.
		save, _ := strings.CutSuffix(e.Files[0].path, e.Files[0].name)
		top, _, nested := strings.Cut(e.Files[0].name, "/")
		if at := locate(downloads, save+top); nested && at != "" {
			return videosAt(at), ""
		}
	}
	if named && len(out) == 0 {
		return nil, goneFiles
	}
	return out, ""
}

// sourceOf finds the video to import for e, or says why there is none.
func sourceOf(downloads string, e blockedEntry) (string, string) {
	vs, why := candidates(downloads, e)
	if why != "" {
		return "", why
	}
	if e.File != "" {
		for _, v := range vs {
			if filepath.Base(v) == e.File {
				vs = []string{v}
				break
			}
		}
	}
	if e.Episode != nil {
		var hit []string
		for _, v := range vs {
			s, eps := episodesOf(filepath.Base(v))
			if s != e.Episode.Season || !slices.Contains(eps, e.Episode.Episode) {
				continue
			}
			if len(eps) > 1 {
				return "", "This file holds more than one episode. Match it by hand in Review."
			}
			hit = append(hit, v)
		}
		if len(hit) == 0 && len(vs) == 1 {
			if _, eps := episodesOf(filepath.Base(vs[0])); len(eps) == 0 {
				hit = vs // one video for one episode, with no number in its name
			}
		}
		vs = hit
	}
	switch {
	case len(vs) == 0:
		return "", "No video for this was found in the download."
	case len(vs) > 1:
		return "", "The download holds more than one video that could be this. Match the files by hand in Review."
	}
	return vs[0], ""
}

// lengthOff repeats HolyArrs' play length check, which an import by hand
// skips, so a fix never lets a wrong or fake movie in.
func lengthOff(seconds float64, minutes int) string {
	if seconds <= 0 || minutes < runtimeCheckFloor {
		return ""
	}
	want := float64(minutes * 60)
	if seconds >= want-max(want*runtimeShare, runtimeFloorSecs) && seconds <= want+max(want*runtimeLongShare, runtimeLongFloor) {
		return ""
	}
	return fmt.Sprintf("It also plays %d min but the title runs %d min, so it may not be the right movie. Check it in Review.", int(seconds+30)/60, minutes)
}

// missingLanguages is the part of need that the audio languages have don't
// meet; with any, one of them is enough.
func missingLanguages(have, need []string, any bool) []string {
	var miss []string
	for _, n := range need {
		if !slices.ContainsFunc(have, func(h string) bool { return lang.SameLanguage(h, n) }) {
			miss = append(miss, n)
		}
	}
	if any && len(miss) < len(need) {
		return nil
	}
	return miss
}

func audioLanguages(info *ffmpeg.Info) []string {
	var out []string
	for _, a := range info.Audio() {
		out = append(out, a.Lang)
	}
	return out
}

func languageNames(codes []string) string {
	var out []string
	for _, c := range codes {
		out = append(out, lang.LanguageName(c))
	}
	return strings.Join(out, " and ")
}

// chosenLanguages is the audio languages a file would have after the choices.
func chosenLanguages(info *ffmpeg.Info, choices []pipeline.Choice) []string {
	audio := info.Audio()
	var out []string
	for _, c := range choices {
		if !c.Audio || c.N >= len(audio) {
			continue
		}
		if c.Language != "" {
			out = append(out, c.Language)
		} else {
			out = append(out, audio[c.N].Lang)
		}
	}
	return out
}

// plannedFix is the plan for a source with the chosen tracks; profile nil means
// the picture is only copied, and the file stays the kind it is.
func plannedFix(src string, info *ffmpeg.Info, p *Profile, spec string) (pipeline.Plan, *Profile, error) {
	choices, err := pipeline.ParseChoices(spec)
	if err != nil {
		return pipeline.Plan{}, nil, err
	}
	use := p
	if use == nil {
		plain := defaultProfile()
		plain.Name, plain.Encoder, plain.Verify, plain.IfLarger, plain.Container = "No transcode", "libx265", "sample", "fail", "mkv"
		if slices.Contains([]string{".mp4", ".m4v", ".mov"}, strings.ToLower(filepath.Ext(src))) {
			plain.Container = "mp4"
		}
		use = &plain
	}
	cfg, err := use.config()
	if err != nil {
		return pipeline.Plan{}, nil, fmt.Errorf("profile %s: %w", use.Name, err)
	}
	plan, err := pipeline.ChosenPlan(info, pipeline.ForSource(cfg, src), p != nil, choices)
	return plan, use, err
}

// fixName is the name the corrected file is given. A copy keeps the download's
// name, which HolyArrs reads the quality from.
func fixName(src, encoded string, transcoded bool) string {
	base := filepath.Base(src)
	if transcoded {
		return encoded
	}
	switch strings.ToLower(filepath.Ext(base)) {
	case ".mkv", ".mp4", ".m4v", ".mov":
		return base
	}
	return stemOf(base) + ".mkv"
}

// addFix queues the fix of a blocked import, unless one is already waiting.
func (q *jobs) addFix(title string, src string, f fixJob, p *Profile, about *info) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, j := range q.list {
		if j.Fix != nil && j.Fix.SlotID == f.SlotID && j.active() {
			return
		}
	}
	j := &Job{Title: title, Src: src, Fix: &f, Info: about}
	if p != nil {
		q.use(j, *p)
	}
	q.add(j)
}

// fixes are the newest fix job of each Slot.
func (q *jobs) fixes() map[int64]Job {
	out := map[int64]Job{}
	for _, j := range q.snapshot() { // newest first
		if j.Fix != nil {
			if _, ok := out[j.Fix.SlotID]; !ok {
				out[j.Fix.SlotID] = j
			}
		}
	}
	return out
}

// mayReplace makes sure the title still has the file the person agreed to
// replace (or none), and that HolyArrs keeps a replaced file for a while.
func (q *jobs) mayReplace(ctx context.Context, f fixJob, dir string) error {
	files, _, err := q.hub.copies(ctx, f.TitleID)
	if err != nil {
		return err
	}
	have := filesOf(files, f.SlotID)
	now := int64(0)
	if len(have) > 0 {
		now = have[0].ID
	}
	if now != f.Replace || len(have) > 1 {
		return errors.New("the title's file in your Library changed, so nothing was imported")
	}
	if f.Replace == 0 {
		return nil
	}
	if have[0].Protected {
		return errors.New("the title's file is protected, so nothing was imported")
	}
	var scan struct {
		AtOnce *bool `json:"delete_at_once"`
	}
	if _, err := q.hub.send(ctx, time.Minute, "/api/v1/manual-import/scan", map[string]any{"path": dir}, &scan); err != nil {
		return fmt.Errorf("asking HolyArrs whether it keeps replaced files: %w", err)
	}
	if scan.AtOnce == nil || *scan.AtOnce {
		return errors.New("HolyArrs is set to delete replaced files at once, so your current file could not be brought back. Nothing was changed")
	}
	return nil
}

// inLibrary says whether the fix's Slot has a file other than the old one.
func (q *jobs) inLibrary(ctx context.Context, f fixJob) (bool, error) {
	files, _, err := q.hub.copies(ctx, f.TitleID)
	if err != nil {
		return false, err
	}
	have := filesOf(files, f.SlotID)
	return len(have) > 0 && have[0].ID != f.Replace, nil
}

// copySides brings along subtitle files named after the video, under the new
// file's name.
func copySides(ctx context.Context, src, out string) error {
	stem := stemOf(filepath.Base(src))
	list, err := os.ReadDir(filepath.Dir(src))
	if err != nil {
		return err
	}
	for _, e := range list {
		rest, ok := strings.CutPrefix(e.Name(), stem+".")
		if !ok || !e.Type().IsRegular() {
			continue
		}
		switch strings.ToLower(filepath.Ext(e.Name())) {
		case ".srt", ".ass", ".ssa", ".sub", ".idx", ".vtt", ".sup", ".smi":
		default:
			continue
		}
		if err := copyFile(ctx, filepath.Join(filepath.Dir(src), e.Name()), stemOf(out)+"."+rest); err != nil {
			return err
		}
	}
	return nil
}

// processFix writes the corrected file into the Library folder, checks it, and
// has HolyArrs import it.
func (q *jobs) processFix(ctx context.Context, j *Job) (string, string, error) {
	f := *j.Fix
	start := time.Now()
	if q.hub == nil {
		return "", "", errors.New("HolyArrs can't be reached")
	}
	work := filepath.Join(f.Root, importDir, fmt.Sprint(j.ID))
	defer func() {
		_ = os.RemoveAll(work)
		_ = os.Remove(filepath.Join(f.Root, importDir)) // only when empty
		_ = os.Remove(filepath.Join(f.Root, workDir))
	}()
	if f.Importing { // a restart cut the import off
		if in, err := q.inLibrary(ctx, f); err != nil {
			return "", "", errors.New("the plugin restarted during the import; check the title in your Library before trying again")
		} else if in {
			return stateDone, "imported", nil
		}
	}
	if err := os.RemoveAll(work); err != nil {
		return "", "", err
	}
	// The download's folder name comes along: HolyArrs reads the quality from
	// it when the file's own name says nothing.
	dir := filepath.Join(work, filepath.Base(filepath.Dir(j.Src)))
	if err := os.MkdirAll(dir, 0o777); err != nil {
		return "", "", err
	}
	if err := q.mayReplace(ctx, f, dir); err != nil {
		return "", "", err
	}

	var profile *Profile
	if j.Profile != nil {
		c := *j.Profile
		profile = &c
	}
	// encode returns the file to import: the profile's picture, or a copy of it.
	encode := func(p *Profile) (pipeline.Result, error) {
		var use *Profile
		info, err := q.tools.Probe(ctx, j.Src)
		if err != nil {
			return pipeline.Result{}, err
		}
		_, use, err = plannedFix(j.Src, info, p, f.Spec)
		if err != nil {
			return pipeline.Result{}, err
		}
		return q.encodeWith(ctx, j, j.Src, 0, 1, *use, func(info *ffmpeg.Info) (pipeline.Plan, error) {
			plan, _, err := plannedFix(j.Src, info, p, f.Spec)
			return plan, err
		})
	}
	res, err := encode(profile)
	note := ""
	if err == nil && res.Skipped && res.SkipReason == pipeline.SkipLarger && profile != nil {
		// The tracks still need fixing when transcoding does not pay.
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
	out := filepath.Join(dir, fixName(j.Src, res.OutName, profile != nil))
	if err := move(res.TempPath, out); err != nil {
		return "", "", err
	}
	// HolyArrs checks no languages on an import by hand, so read the file again
	// and check them here.
	got, err := q.tools.Probe(ctx, out)
	if err != nil {
		return "", "", fmt.Errorf("reading the corrected file: %w", err)
	}
	if miss := missingLanguages(audioLanguages(got), f.Need, f.Any); len(miss) > 0 {
		return "", "", fmt.Errorf("the corrected file has no %s audio, so it was not imported", languageNames(miss))
	}
	if err := copySides(ctx, j.Src, out); err != nil {
		return "", "", fmt.Errorf("copying the subtitle files: %w", err)
	}
	made := result(j.Src, res)
	made.Out = filepath.Base(out)
	made.Seconds = int(time.Since(start).Seconds())
	if made.After.Video == "" {
		made.After = describe(filepath.Base(out), res.OutSize, got)
	}
	// Writing took a while: look again before anything is replaced.
	if err := q.mayReplace(ctx, f, dir); err != nil {
		return "", "", err
	}
	q.mu.Lock()
	j.Fix.Importing, j.Message, j.Progress = true, "importing", 1
	q.save()
	q.mu.Unlock()

	var ans struct {
		Results []struct {
			Outcome string `json:"outcome"`
			Error   string `json:"error"`
		} `json:"results"`
	}
	status, err := q.hub.send(ctx, 2*time.Hour, "/api/v1/manual-import", map[string]any{"items": []map[string]any{
		{"path": out, "slot_id": f.SlotID, "title_id": f.TitleID, "mode": "move", "replace": f.Replace > 0}}}, &ans)
	switch {
	case status == http.StatusForbidden:
		return "", "", errors.New("HolyArrs refused: approve the plugin's new permissions on the Plugins page, and check that it has this Library folder")
	case err != nil && status >= 300:
		return "", "", err
	case err != nil:
		// No answer: it may still have gone in.
		if in, e := q.inLibrary(ctx, f); e != nil || !in {
			return "", "", fmt.Errorf("HolyArrs did not answer: %w", err)
		}
	case len(ans.Results) != 1 || ans.Results[0].Outcome != "placed":
		why := "no reason given"
		if len(ans.Results) == 1 && ans.Results[0].Error != "" {
			why = ans.Results[0].Error
		}
		return "", "", errors.New("HolyArrs did not import it: " + why)
	}
	q.mu.Lock()
	j.Results = append(j.Results, made)
	q.mu.Unlock()
	var names []string
	for _, l := range audioLanguages(got) {
		names = append(names, lang.LanguageName(l))
	}
	text := "Imported. Audio: " + strings.Join(names, ", ") + "."
	if f.Replace > 0 {
		text += " The old file is in HolyArrs' Recently deleted."
	}
	log.Printf("fixed a blocked import: %s", j.Title)
	return stateDone, text + note, nil
}

// send posts to HolyArrs, waiting up to wait: an import may copy a whole video.
func (h *hub) send(ctx context.Context, wait time.Duration, path string, body, out any) (int, error) {
	c := &client{target: h.c.target, token: h.c.token, http: &http.Client{Timeout: wait, Transport: h.c.http.Transport}}
	status, raw, err := c.call(ctx, http.MethodPost, path, body)
	if err != nil {
		return status, err
	}
	if len(raw) == 0 || out == nil {
		return status, nil
	}
	return status, json.Unmarshal(raw, out)
}

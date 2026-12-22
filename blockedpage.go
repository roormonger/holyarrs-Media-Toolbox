package main

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/roormonger/holyarrs-Media-Transcoder/internal/ffmpeg"
	"github.com/roormonger/holyarrs-Media-Transcoder/internal/lang"
	"github.com/roormonger/holyarrs-Media-Transcoder/internal/pipeline"
)

var specRe = regexp.MustCompile(`^[A-Za-z0-9:.~_-]+$`)

type trackRow struct {
	Sel    string // a0, s1
	Sub    bool
	Has    string // the language code it is tagged with, "" for none
	Now    string // that language in words
	Guess  string // the language offered, from the track's name
	Info   string
	Name   string
	Def    bool
	Forced bool
	// Tidy is the English name on offer, for the language TidyLang.
	Tidy, TidyLang string
	Prefill        bool // start with it
}

type fileSide struct{ Name, Size, Audio string }

type blockedCard struct {
	Key                        string
	Slot, Download, TitleID    int64
	Name, Poster, Said, Reason string
	Ready                      bool // Fix can be pressed, once a language is right
	Good                       bool // as suggested, it would meet HolyArrs' rule
	Unlikely                   bool // only if a tag is wrong
	Why                        string
	Audio, Subs                []trackRow
	Current, Incoming          *fileSide
	NamesStick                 bool // the file can hold track names
	Need                       string
	Any                        bool
	Effects                    string // what each profile would mean for it

	src, root string
	need      []string
	replace   int64
	about     info
}

func (c blockedCard) Old() int64 { return c.replace }

type recentFix struct {
	Name, Text, When string
	Failed           bool
}

type blockedView struct {
	Cards     []blockedCard
	Recent    []recentFix
	Profiles  []Profile
	Languages []lang.Language
	Jobs      []fixState
	Total     int  // blocked imports, shown or not
	Only      bool // one title's alone
}

type rowData struct {
	R         trackRow
	Languages []lang.Language
	Group     string
	Names     bool
}

func fxrow(r trackRow, l []lang.Language, group string, names bool) rowData {
	return rowData{r, l, group, names}
}

// code is a language as the page's list has it.
func code(l string) string {
	for _, x := range lang.Languages {
		if lang.SameLanguage(x.Code, l) {
			return x.Code
		}
	}
	return l
}

type probed struct {
	size int64
	at   time.Time
	info *ffmpeg.Info
}

// probe is tools.Probe, remembered while the file stays as it is.
func (s *site) probe(ctx context.Context, path string) (*ffmpeg.Info, error) {
	st, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	p, ok := s.probes[path]
	s.mu.Unlock()
	if ok && p.size == st.Size() && p.at.Equal(st.ModTime()) {
		return p.info, nil
	}
	info, err := s.q.tools.Probe(ctx, path)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.probes == nil || len(s.probes) > 500 {
		s.probes = map[string]probed{}
	}
	s.probes[path] = probed{st.Size(), st.ModTime(), info}
	return info, nil
}

func audioWords(info *ffmpeg.Info) string {
	var out []string
	for _, a := range info.Audio() {
		if a.Lang == "" || a.Lang == "und" {
			out = append(out, "no language tag")
		} else {
			out = append(out, lang.LanguageName(a.Lang))
		}
	}
	return strings.Join(out, ", ")
}

func gigabytes(n int64) string {
	if n < 1<<30 {
		return fmt.Sprintf("%.0f MB", float64(n)/(1<<20))
	}
	return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
}

// grantedRoot says whether a Library folder is one the plugin may write in.
func (s *site) grantedRoot(path string) bool {
	return slices.ContainsFunc(s.roots, func(r root) bool { return r.Write && within(r.Path, path) })
}

func channelName(n int) string {
	switch n {
	case 1:
		return "mono"
	case 2:
		return "stereo"
	case 6:
		return "5.1"
	case 8:
		return "7.1"
	}
	return fmt.Sprintf("%dch", n)
}

// suggest fills in the tidy name for the language the row shows. With the
// setting on, a name that is surely understood starts out tidied.
func (r *trackRow) suggest(t ffmpeg.Stream, names bool) {
	code := cmp.Or(r.Guess, r.Has)
	if s, ok := lang.TidyName(pipeline.NameOf(t), code, false); ok && s != t.Title && names {
		r.Tidy, r.TidyLang = s, code
		if _, sure := lang.TidyName(pipeline.NameOf(t), code, true); sure && tidying.tracks {
			r.Prefill = true
		}
	}
}

func rowOf(t ffmpeg.Stream, sel string, sub bool) trackRow {
	r := trackRow{Sel: sel, Sub: sub, Name: t.Title, Def: t.Default, Forced: t.Forced, Now: "not set"}
	if t.Lang != "" && t.Lang != "und" {
		r.Has, r.Now = code(t.Lang), lang.LanguageName(t.Lang)
	} else {
		r.Guess = lang.GuessLanguage(t.Title)
	}
	parts := []string{strings.ToUpper(t.Codec)}
	if t.Channels > 0 {
		parts = append(parts, channelName(t.Channels))
	}
	for _, f := range t.Flags {
		parts = append(parts, strings.ReplaceAll(f, "_", " "))
	}
	r.Info = strings.Join(parts, " ")
	return r
}

// card works out what can be done about e.
func (s *site) card(ctx context.Context, e blockedEntry) blockedCard {
	c := blockedCard{Key: fmt.Sprintf("%d-%d", e.SlotID, e.DownloadID), Slot: e.SlotID, Download: e.DownloadID, TitleID: e.TitleID,
		Name: e.name(), Reason: e.Reason, Said: e.Reason}
	for _, part := range strings.Split(e.Reason, ";") {
		if part = strings.TrimSpace(part); aboutAudio(part) {
			c.Said = strings.ToUpper(part[:1]) + strings.TrimSuffix(part[1:], ".") + "."
			break
		}
	}
	if e.Reason != "" && !aboutAudio(e.Reason) {
		c.Why = "This isn't about audio or subtitle tracks, so it can't be fixed here. Handle it in HolyArrs' Review."
		return c
	}
	if ctx.Err() != nil {
		c.Why = "Not read yet. Reload this page."
		return c
	}
	t, err := s.q.hub.blockedTitle(ctx, e.TitleID)
	if err != nil {
		c.Why = "Could not read the title from HolyArrs: " + err.Error()
		return c
	}
	c.about = info{TitleID: e.TitleID, Name: t.Name, Year: t.Year}
	if len(t.Artwork) > 0 {
		c.Poster = s.poster1(ctx, e.TitleID, t.Artwork[0])
		c.about.Poster = c.Poster
	}
	var folder int64
	var lookOnly bool
	c.need, c.Any, folder, lookOnly = t.need(e.Version)
	var need []string
	for _, n := range c.need {
		need = append(need, code(n))
	}
	c.Need = strings.Join(need, ",")
	if lookOnly {
		c.Why = "This title's Library folder is look-only, so nothing can be added to it."
		return c
	}
	folders, err := s.q.hub.folders(ctx)
	if err != nil {
		c.Why = "Could not read the Library folders: " + err.Error()
		return c
	}
	for _, f := range folders {
		if f.ID == folder {
			c.root = filepath.Clean(f.Path)
		}
	}
	if c.root == "" || !s.grantedRoot(c.root) {
		c.Why = "The plugin needs this title's Library folder. Give it on the Plugins page."
		return c
	}
	have := filesOf(t.Files, e.SlotID)
	switch {
	case len(have) > 0 && e.Reason == "":
		// It may be a fake or worse than it said: never swap a good file for it.
		c.Why = "HolyArrs refused this download without telling plugins why, so your file won't be replaced with it."
	case len(have) == 0 && e.HasCopy:
		c.Why = "HolyArrs says this title already has a file, but doesn't say which. Decide in HolyArrs' Review."
	case len(have) > 1 || len(have) == 1 && t.slotFile(e.SlotID) != 0 && t.slotFile(e.SlotID) != have[0].ID:
		c.Why = "HolyArrs' record of this title's files doesn't match what is there, so it isn't clear which one would be replaced. Rescan the title, or decide in Review."
	case len(have) == 1 && have[0].Protected:
		c.Why = "This title already has a file, and it is protected. Turn its protection off on the title's page in HolyArrs if you want it replaced."
	case len(have) == 1 && len(have[0].SlotIDs) > 1:
		c.Why = "This title already has a file, and that file holds more than one episode, so HolyArrs can't replace it from here."
	}
	if c.Why != "" {
		return c
	}
	if c.src, c.Why = sourceOf(s.q.folders[downloadsFolder], e); c.Why != "" {
		return c
	}
	f, err := s.probe(ctx, c.src)
	if err != nil {
		c.Why = "Could not read the file's tracks: " + err.Error()
		return c
	}
	if e.Kind == "movie" {
		if c.Why = lengthOff(f.Duration, t.Runtime); c.Why != "" {
			return c
		}
	}
	if len(f.Audio()) == 0 {
		c.Why = "The file has no audio tracks at all."
		return c
	}
	if len(have) == 1 {
		cur := have[0]
		c.replace = cur.ID
		c.Current = &fileSide{Name: filepath.Base(cur.RelativePath), Size: gigabytes(cur.Size), Audio: "audio could not be read"}
		if now, err := s.probe(ctx, filepath.Join(c.root, filepath.FromSlash(cur.RelativePath))); err == nil {
			c.Current.Audio = audioWords(now)
		}
		c.Incoming = &fileSide{Name: filepath.Base(c.src), Audio: audioWords(f)}
		if st, err := os.Stat(c.src); err == nil {
			c.Incoming.Size = gigabytes(st.Size())
		}
	}
	if e.Reason == "" && len(missingLanguages(audioLanguages(f), c.need, c.Any)) == 0 {
		c.Why = "The audio languages are right in this file, so HolyArrs refused it for another reason. See the download in HolyArrs."
		return c
	}
	c.NamesStick = !slices.Contains([]string{".mp4", ".m4v", ".mov"}, strings.ToLower(filepath.Ext(c.src)))
	var after, have2 []string
	unknown := 0
	for i, a := range f.Audio() {
		r := rowOf(a, fmt.Sprintf("a%d", i), false)
		r.suggest(a, c.NamesStick)
		if r.Has == "" {
			unknown++
			after = append(after, r.Guess)
		} else {
			after = append(after, r.Has)
			have2 = append(have2, r.Now)
		}
		c.Audio = append(c.Audio, r)
	}
	for i, sub := range f.Subtitles() {
		r := rowOf(sub, fmt.Sprintf("s%d", i), true)
		r.suggest(sub, c.NamesStick)
		c.Subs = append(c.Subs, r)
	}
	wantedFirst(c.Audio, f.Audio(), c.need)
	c.Effects = s.effects(c.src, f)
	c.Ready = true
	miss := missingLanguages(after, c.need, c.Any)
	switch {
	case len(miss) == 0:
		c.Good, c.Why = true, "The suggested tracks below meet HolyArrs' rule. Check them, then fix."
	case unknown == 1:
		c.Why = fmt.Sprintf("One audio track has no language. If it's %s, pick that below.", languageNames(miss))
	case unknown > 1:
		c.Why = fmt.Sprintf("%d audio tracks have no language. If one is %s, pick that below.", unknown, languageNames(miss))
	default:
		c.Unlikely = true
		c.Why = fmt.Sprintf("No %s audio in this file, only %s. If a tag is wrong, correct it below; otherwise search again in Review.", languageNames(miss), strings.Join(have2, ", "))
	}
	return c
}

// wantedFirst moves the first track in a wanted language to the top and makes
// it the one default; without one the file's own default stays.
func wantedFirst(rows []trackRow, audio []ffmpeg.Stream, need []string) {
	at := -1
	for i, r := range rows {
		l := r.Has
		if l == "" {
			l = r.Guess
		}
		wanted := slices.ContainsFunc(need, func(n string) bool { return l != "" && lang.SameLanguage(l, n) })
		if wanted && !audio[i].Comment && !strings.Contains(strings.ToLower(r.Name), "commentary") {
			at = i
			break
		}
	}
	if at < 0 {
		at = max(slices.IndexFunc(rows, func(r trackRow) bool { return r.Def }), 0)
	} else {
		top := rows[at]
		copy(rows[1:at+1], rows[:at])
		rows[0], at = top, 0
	}
	for i := range rows {
		rows[i].Def = i == at
	}
}

// poster1 is hub.poster, kept for a day once it has been read.
func (s *site) poster1(ctx context.Context, id int64, address string) string {
	found, _ := filepath.Glob(filepath.Join(s.q.hub.art, fmt.Sprintf("art-%d.*", id)))
	for _, p := range found {
		if st, err := os.Stat(p); err == nil && time.Since(st.ModTime()) < 24*time.Hour {
			return filepath.Base(p)
		}
	}
	return s.q.hub.poster(ctx, id, address)
}

// entries are the blocked imports, those a fix is under way for among them.
func (s *site) entries(ctx context.Context) ([]blockedEntry, map[int64]Job, error) {
	if s.q.hub == nil {
		return nil, nil, fmt.Errorf("HolyArrs can't be reached")
	}
	jobs := s.q.fixes()
	fixing := map[int64]bool{}
	for _, j := range jobs {
		fixing[j.Fix.DownloadID] = true
	}
	list, err := s.q.hub.blocked(ctx, fixing)
	return list, jobs, err
}

func (s *site) blockedPage(ctx context.Context, only int64) (int, []byte) {
	// HolyArrs waits 10 seconds for a page; keep some to draw it in.
	ctx, cancel := context.WithTimeout(ctx, 7*time.Second)
	defer cancel()
	v := view{Title: "Fix blocked imports", Tab: "blocked"}
	b := &blockedView{Languages: lang.Languages, Jobs: s.fixStates()}
	b.Profiles, _ = s.q.profiles.all()
	list, jobs, err := s.entries(ctx)
	if err != nil {
		v.Error = err.Error()
	}
	var good, pick, cannot []blockedCard
	if err == nil {
		b.Total = waiting(list, jobs)
		s.blocked.Store(int32(b.Total))
		// Renaming the pages must not hold this one up.
		go s.show(context.WithoutCancel(ctx), b.Total)
	}
	if only > 0 {
		b.Only = true
		list = slices.DeleteFunc(list, func(e blockedEntry) bool { return e.TitleID != only })
	}
	for _, e := range list {
		j, has := jobs[e.SlotID]
		has = has && j.Fix.DownloadID == e.DownloadID
		if has && j.State == stateDone {
			continue
		}
		c := s.card(ctx, e)
		switch {
		case c.Good || has && j.active():
			good = append(good, c)
		case c.Ready && !c.Unlikely:
			pick = append(pick, c)
		default:
			cannot = append(cannot, c)
		}
	}
	b.Cards = append(append(good, pick...), cannot...)
	for _, j := range s.q.snapshot() {
		if j.Fix != nil && !j.active() {
			b.Recent = append(b.Recent, recentFix{Name: j.Title, Text: j.Message, Failed: j.State != stateDone, When: j.Finished.Format("2 Jan 15:04")})
		}
	}
	v.Blocked = b
	return s.render(v)
}

// fixState is what the page shows of a fix as it goes.
type fixState struct {
	Key     string `json:"key"`
	ID      int    `json:"id"`
	State   string `json:"state"`
	Active  bool   `json:"active"`
	Percent int    `json:"percent"`
	Text    string `json:"text"`
	Undo    bool   `json:"undo,omitempty"` // the original can be put back
}

func (s *site) fixStates() []fixState {
	out := []fixState{}
	for _, j := range s.q.fixes() {
		out = append(out, fixState{Key: fmt.Sprintf("%d-%d", j.Fix.SlotID, j.Fix.DownloadID), ID: j.ID, State: j.State,
			Active: j.active(), Percent: int(j.Progress * 100), Text: j.Message})
	}
	return out
}

// fixScript answers a script that hands v to the page's fixes function.
func fixScript(v any) (int, []byte) { return script("fixes", v) }

// script answers a script that hands v to one of the page's functions.
func script(to string, v any) (int, []byte) {
	b, err := json.Marshal(v)
	if err != nil {
		return http.StatusInternalServerError, nil
	}
	return http.StatusOK, append(append([]byte("window."+to+"("), b...), ')')
}

// fixRequest answers the page's press of Fix.
func (s *site) fixRequest(ctx context.Context, request string) (int, []byte) {
	ctx, cancel := context.WithTimeout(ctx, 9*time.Second)
	defer cancel()
	key, note := "", ""
	if parts := strings.SplitN(request, "/", 3); len(parts) == 3 {
		key = parts[0] + "-" + parts[1]
	}
	if err := s.queueFix(ctx, request); err != nil {
		note = err.Error()
	}
	return fixScript(map[string]string{"key": key, "error": note})
}

// queueFix starts a fix asked for as slot/download/old file/profile/tracks.
// replace is the file the person agreed to replace, and must still be it.
func (s *site) queueFix(ctx context.Context, request string) error {
	parts := strings.Split(request, "/")
	if len(parts) != 5 || len(parts[4]) > 3000 || !specRe.MatchString(parts[4]) {
		return fmt.Errorf("that request could not be read; reload the page")
	}
	var n [4]int64
	for i := range n {
		v, err := strconv.ParseInt(parts[i], 10, 64)
		if err != nil || v < 0 {
			return fmt.Errorf("that request could not be read; reload the page")
		}
		n[i] = v
	}
	var profile *Profile
	if n[3] > 0 {
		p, ok := s.q.profiles.get(int(n[3]))
		if !ok {
			return fmt.Errorf("that profile is gone; reload the page")
		}
		profile = &p
	}
	list, _, err := s.entries(ctx)
	if err != nil {
		return err
	}
	for _, e := range list {
		if e.SlotID != n[0] || e.DownloadID != n[1] {
			continue
		}
		c := s.card(ctx, e)
		if !c.Ready {
			return fmt.Errorf("%s", c.Why)
		}
		if c.replace != n[2] {
			return fmt.Errorf("the title's file in your Library changed; look at the page again before you fix it")
		}
		f, err := s.probe(ctx, c.src)
		if err != nil {
			return err
		}
		if _, _, err := plannedFix(c.src, f, profile, parts[4]); err != nil {
			return err
		}
		choices, err := pipeline.ParseChoices(parts[4])
		if err != nil {
			return err
		}
		if miss := missingLanguages(chosenLanguages(f, choices), c.need, c.Any); len(miss) > 0 {
			return fmt.Errorf("no audio track would be %s, so HolyArrs' rule would still not be met; pick the language of the right track first", languageNames(miss))
		}
		s.q.addFix(c.Name, c.src, fixJob{SlotID: e.SlotID, DownloadID: e.DownloadID, TitleID: e.TitleID, Root: c.root,
			Spec: parts[4], Need: c.need, Any: c.Any, Replace: c.replace}, profile, &c.about)
		return nil
	}
	return fmt.Errorf("that import is no longer blocked")
}

package main

// Changing many of a show's episodes at once: one rule about tracks, names and
// the picture, worked out file by file, so nothing has to be opened first.

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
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

// bulkMax is how many files one request names; the page sends more in turns.
const bulkMax = 100

// bulkRule is what to do to each of the files.
type bulkRule struct {
	// Audio and Subs are the languages to keep, the first one first. Nil keeps
	// every track; an empty Subs keeps none.
	Audio []string `json:"audio"`
	Subs  []string `json:"subs"`
	// Unlabelled keeps the tracks that name no language.
	Unlabelled   bool `json:"unlabelled,omitempty"`
	NoCommentary bool `json:"no_commentary,omitempty"`
	Tidy         bool `json:"tidy,omitempty"`
}

// parseRule reads audio/subtitles/flags as the page writes them: "all" or
// "eng-jpn", "all", "none" or languages, and letters from "uct" ("0" for none).
func parseRule(audio, subs, flags string) (bulkRule, error) {
	var r bulkRule
	bad := errors.New("that request could not be read; reload the page")
	list := func(s string) ([]string, error) {
		out := strings.Split(s, "-")
		for _, l := range out {
			if !slices.ContainsFunc(lang.Languages, func(x lang.Language) bool { return x.Code == l }) {
				return nil, bad
			}
		}
		return out, nil
	}
	var err error
	if audio != "all" {
		if r.Audio, err = list(audio); err != nil {
			return r, err
		}
	}
	switch subs {
	case "all":
	case "none":
		r.Subs = []string{}
	default:
		if r.Subs, err = list(subs); err != nil {
			return r, err
		}
	}
	if flags != "0" && strings.Trim(flags, "uct") != "" {
		return r, bad
	}
	r.Unlabelled = strings.Contains(flags, "u")
	r.NoCommentary = strings.Contains(flags, "c")
	r.Tidy = strings.Contains(flags, "t")
	return r, nil
}

// planned is what a rule comes to for one file.
type planned struct {
	Spec string // see pipeline.ParseChoices
	// Change says the tracks, their order, default or names would differ.
	Change bool
	Text   string
}

func commentary(t ffmpeg.Stream) bool {
	return t.Comment || strings.Contains(strings.ToLower(t.Title), "commentary")
}

// spoken is a track's language: its tag, or what its name plainly says.
func spoken(t ffmpeg.Stream) string {
	if t.Lang == "" || t.Lang == "und" {
		return lang.GuessLanguage(t.Title)
	}
	return t.Lang
}

func noLanguage(t ffmpeg.Stream) bool { return spoken(t) == "" }

// rank is where a track's language comes in the list, -1 when it isn't in it.
func rank(t ffmpeg.Stream, list []string) int {
	if noLanguage(t) {
		return -1
	}
	return slices.IndexFunc(list, func(l string) bool { return lang.SameLanguage(l, spoken(t)) })
}

// apply works the rule out for a file. names says it can hold track names.
func (r bulkRule) apply(info *ffmpeg.Info, names bool) (planned, error) {
	var p planned
	var items, gone []string
	renamed := 0
	moved := false
	add := func(t ffmpeg.Stream, sel string, def bool) {
		item := sel
		if def {
			item += "d"
		}
		if sel[0] == 's' && t.Forced {
			item += "f"
		}
		if r.Tidy && names {
			code := rowOf(t, sel, sel[0] == 's').Has
			if name, ok := lang.TidyName(pipeline.NameOf(t), code, false); ok && name != t.Title {
				item += "~" + base64.RawURLEncoding.EncodeToString([]byte(name))
				renamed++
			}
		}
		items = append(items, item)
	}
	words := func(t ffmpeg.Stream, kind string) string {
		if noLanguage(t) {
			return "unlabelled " + kind
		}
		return lang.LanguageName(spoken(t)) + " " + kind
	}

	audio := info.Audio()
	var keep []int
	found := false // a track in one of the languages asked for
	for i, a := range audio {
		in := r.Audio == nil || rank(a, r.Audio) >= 0 || noLanguage(a) && r.Unlabelled
		if in && !(r.NoCommentary && commentary(a)) {
			keep = append(keep, i)
			found = found || r.Audio == nil || rank(a, r.Audio) >= 0
		} else {
			what := words(a, "audio")
			if commentary(a) {
				what += " commentary"
			}
			gone = append(gone, what)
		}
	}
	switch {
	case len(keep) == 0 || !found && len(gone) > 0:
		var want []string
		for _, l := range r.Audio {
			want = append(want, lang.LanguageName(l))
		}
		if len(want) == 0 {
			return p, errors.New("It has only commentary audio, so it is left as it is.")
		}
		return p, fmt.Errorf("It has no %s audio, so it is left as it is.", strings.Join(want, " or "))
	}
	// The languages asked for, in the order given; the rest stay behind them.
	def := -1
	if r.Audio != nil {
		order := func(i int) int {
			if n := rank(audio[i], r.Audio); n >= 0 {
				return n
			}
			return len(r.Audio)
		}
		before := slices.Clone(keep)
		slices.SortStableFunc(keep, func(a, b int) int { return order(a) - order(b) })
		moved = !slices.Equal(before, keep)
		def = max(slices.IndexFunc(keep, func(i int) bool { return !commentary(audio[i]) }), 0)
	}
	for n, i := range keep {
		d := audio[i].Default
		if def >= 0 {
			d = n == def
			moved = moved || d != audio[i].Default
		}
		add(audio[i], fmt.Sprintf("a%d", i), d)
	}
	for i, s := range info.Subtitles() {
		if r.Subs != nil && rank(s, r.Subs) < 0 && !(noLanguage(s) && r.Unlabelled && len(r.Subs) > 0) {
			gone = append(gone, words(s, "subtitle"))
			continue
		}
		add(s, fmt.Sprintf("s%d", i), s.Default)
	}
	p.Spec = strings.Join(items, ".")
	var says []string
	if len(gone) > 0 {
		says = append(says, "Removes "+counted(gone))
	}
	if moved {
		says = append(says, "Changes the audio order or default")
	}
	if renamed > 0 {
		says = append(says, fmt.Sprintf("Renames %d track(s)", renamed))
	}
	p.Change = len(says) > 0
	p.Text = strings.Join(says, ". ")
	if p.Text != "" {
		p.Text += "."
	}
	return p, nil
}

// counted turns a list with repeats into "French audio, English subtitle ×2".
func counted(list []string) string {
	n := map[string]int{}
	var order []string
	for _, s := range list {
		if n[s] == 0 {
			order = append(order, s)
		}
		n[s]++
	}
	for i, s := range order {
		if n[s] > 1 {
			order[i] = fmt.Sprintf("%s ×%d", s, n[s])
		}
	}
	return strings.Join(order, ", ")
}

// holdsNames says whether a file of this kind can hold track names.
func holdsNames(src string) bool {
	return !slices.Contains([]string{".mp4", ".m4v", ".mov"}, strings.ToLower(filepath.Ext(src)))
}

// bulkPlan is the whole of a rule and a profile for one file. A file they would
// leave as it is comes back with Change false and the reason as Text.
func bulkPlan(src string, info *ffmpeg.Info, r bulkRule, profile *Profile) (planned, error) {
	p, err := r.apply(info, holdsNames(src))
	if err != nil {
		return p, err
	}
	if r.Tidy && tidying.chapters && slices.ContainsFunc(info.Chapters, func(c string) bool { _, ok := lang.TidyChapter(c); return ok }) {
		p.Change, p.Text = true, strings.TrimSpace(p.Text+" Renames chapters.")
	}
	plan, _, err := plannedFix(src, info, profile, p.Spec)
	if err != nil {
		return p, err
	}
	if profile != nil {
		ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(src)), ".")
		if plan.Video.Encode || plan.Video.Container != "" && plan.Video.Container != ext && !(plan.Video.Container == "mp4" && ext == "m4v") {
			p.Change, p.Text = true, strings.TrimSpace(p.Text+" Transcodes with "+profile.Name+".")
		}
	}
	if !p.Change {
		p.Text = "Nothing to change."
		if profile != nil {
			p.Text = "Nothing to change: the tracks and picture already suit."
		}
	}
	return p, nil
}

// bulkAsk is a request's title, profile, rule and files.
type bulkAsk struct {
	title   *blockedTitle
	id      int64
	profile *Profile
	rule    bulkRule
	files   []titleFile
}

// readBulk reads title/profile/audio/subtitles/flags/file.file…
func (s *site) readBulk(ctx context.Context, request string) (bulkAsk, error) {
	var a bulkAsk
	unread := errors.New("that request could not be read; reload the page")
	parts := strings.Split(request, "/")
	if len(parts) != 6 {
		return a, unread
	}
	id, err := strconv.ParseInt(parts[0], 10, 64)
	profile, e := strconv.Atoi(parts[1])
	if err != nil || e != nil {
		return a, unread
	}
	if a.rule, err = parseRule(parts[2], parts[3], parts[4]); err != nil {
		return a, err
	}
	var want []int64
	for _, f := range strings.Split(parts[5], ".") {
		n, err := strconv.ParseInt(f, 10, 64)
		if err != nil {
			return a, unread
		}
		want = append(want, n)
	}
	if len(want) > bulkMax {
		return a, unread
	}
	if profile > 0 {
		p, ok := s.q.profiles.get(profile)
		if !ok {
			return a, errors.New("that profile is gone; reload the page")
		}
		a.profile = &p
	}
	var files []titleFile
	a.id = id
	if a.title, files, err = s.titleFiles(ctx, id); err != nil {
		return a, err
	}
	for _, n := range want {
		if at := slices.IndexFunc(files, func(f titleFile) bool { return f.ID == n }); at >= 0 {
			a.files = append(a.files, files[at])
		}
	}
	return a, nil
}

type bulkFile struct {
	ID     string `json:"id"`
	Change bool   `json:"change"`
	Text   string `json:"text"`
}

// peekRequest answers the page's Preview: what the rule would do, for as many
// of the files as there is time to read. The page asks again for the rest.
func (s *site) peekRequest(ctx context.Context, request string) (int, []byte) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	start := time.Now()
	out := struct {
		Done  []bulkFile `json:"done"`
		Error string     `json:"error"`
	}{Done: []bulkFile{}}
	a, err := s.readBulk(ctx, request)
	if err != nil {
		out.Error = err.Error()
		return script("peek", out)
	}
	for _, f := range a.files {
		if len(out.Done) > 0 && time.Since(start) > 4*time.Second {
			break
		}
		one := bulkFile{ID: fmt.Sprint(f.ID), Text: f.Why}
		if f.Why == "" {
			var p planned
			info, err := s.probe(ctx, f.path)
			if err == nil {
				p, err = bulkPlan(f.path, info, a.rule, a.profile)
			}
			one.Change, one.Text = err == nil && p.Change, p.Text
			if err != nil {
				one.Text = err.Error()
			}
		}
		out.Done = append(out.Done, one)
	}
	return script("peek", out)
}

// bulkRequest queues a job for each of the files. What the rule means for a
// file is worked out when its turn comes.
func (s *site) bulkRequest(ctx context.Context, request string) (int, []byte) {
	ctx, cancel := context.WithTimeout(ctx, 9*time.Second)
	defer cancel()
	out := struct {
		Queued int        `json:"queued"`
		Left   []bulkFile `json:"left"`
		Error  string     `json:"error"`
	}{Left: []bulkFile{}}
	a, err := s.readBulk(ctx, request)
	if err != nil {
		out.Error = err.Error()
		return script("bulk", out)
	}
	poster := ""
	if len(a.title.Artwork) > 0 && s.q.hub != nil {
		poster = s.poster1(ctx, a.id, a.title.Artwork[0])
	}
	for _, f := range a.files {
		err := errors.New(f.Why)
		if f.Why == "" {
			info := about(a.id, a.title)
			info.Poster = poster
			rule := a.rule
			err = s.q.addEdit(editName(a.title, f.Name), f.path, editJob{TitleID: a.id, FileID: f.ID, Root: f.root, Rule: &rule}, a.profile, info)
		}
		if err != nil {
			out.Left = append(out.Left, bulkFile{ID: fmt.Sprint(f.ID), Text: err.Error()})
		} else {
			out.Queued++
		}
	}
	return script("bulk", out)
}

// stopEdits cancels every edit of a title that has not finished.
func (s *site) stopEdits(title int64) (int, []byte) {
	// The waiting ones first, or the next starts as the running one stops.
	jobs := s.q.snapshot() // newest first
	for _, state := range []string{stateQueued, ""} {
		for _, j := range jobs {
			if j.Edit != nil && j.Edit.TitleID == title && j.active() && (state == "" || j.State == state) {
				s.q.stop(j.ID)
			}
		}
	}
	// Those already saved were waiting for the last one to ask for a rescan.
	if slices.ContainsFunc(jobs, func(j Job) bool { return j.Edit != nil && j.Edit.TitleID == title && j.State == stateDone }) {
		go s.q.rescan(context.Background(), 0, title)
	}
	return editScript(s.editStates(title))
}

var seasonRe = regexp.MustCompile(`(?i)\bs(\d{1,3})[ ._-]?e\d`)

// season is the group a show's file is listed under.
func season(f titleFile) string {
	if m := seasonRe.FindStringSubmatch(f.Name); m != nil {
		n, _ := strconv.Atoi(m[1])
		if n == 0 {
			return "Specials"
		}
		return fmt.Sprintf("Season %d", n)
	}
	if f.Group != "" {
		return f.Group
	}
	return "Other files"
}

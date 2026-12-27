package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// The trash is read from the disk, so what is in it can be put back however
// old the job that made it is. Beside each kept file a small note says what
// took its place.
const trashNote = ".from.json"

type keptNote struct {
	Original    string `json:"original"`
	Replacement string `json:"replacement,omitempty"`
}

func noteKept(kept, original, replacement string) {
	if kept == "" {
		return
	}
	raw, err := json.Marshal(keptNote{original, replacement})
	if err == nil {
		err = os.WriteFile(kept+trashNote, raw, 0o666)
	}
	if err != nil {
		log.Printf("could not note what replaced %s: %v", original, err)
	}
}

type trashed struct {
	keptNote
	Kept, Root string
	Day        string
	Size       int64
}

// the time keepOriginal adds to the name of a file replaced twice in one day.
var secondKept = regexp.MustCompile(`\.\d{6}\.\d{3}$`)

// trashList is every kept file, the newest day first.
func (q *jobs) trashList() []trashed {
	var out []trashed
	seen := map[string]bool{}
	for _, root := range q.folders {
		trash := filepath.Join(root, trashDir)
		if st, err := os.Lstat(trash); err != nil || !st.IsDir() {
			continue
		}
		_ = filepath.WalkDir(trash, func(p string, e fs.DirEntry, err error) error {
			if err != nil || !e.Type().IsRegular() || strings.HasSuffix(p, trashNote) || strings.HasPrefix(e.Name(), ".") || seen[p] {
				return nil
			}
			rel, err := filepath.Rel(trash, p)
			day, rest, ok := strings.Cut(filepath.ToSlash(rel), "/")
			if _, bad := time.Parse(trashDay, day); err != nil || !ok || bad != nil {
				return nil
			}
			seen[p] = true
			t := trashed{Kept: p, Root: root, Day: day}
			if st, err := e.Info(); err == nil {
				t.Size = st.Size()
			}
			if raw, err := os.ReadFile(p + trashNote); err == nil {
				_ = json.Unmarshal(raw, &t.keptNote)
			}
			// Nothing outside the folder the trash is in.
			if t.Original == "" || !within(root, t.Original) {
				was := filepath.Join(root, filepath.FromSlash(rest))
				t.Original = secondKept.ReplaceAllString(stemOf(was), "") + filepath.Ext(was)
			}
			if t.Replacement != "" && !within(root, t.Replacement) {
				t.Replacement = ""
			}
			out = append(out, t)
			return nil
		})
	}
	slices.SortFunc(out, func(a, b trashed) int {
		if c := strings.Compare(b.Day, a.Day); c != 0 {
			return c
		}
		return strings.Compare(a.Original, b.Original)
	})
	return out
}

// inTheWay are the files that stand where putting t back would change things.
func (t trashed) inTheWay() []string {
	var out []string
	for _, p := range []string{t.Original, t.Replacement} {
		if p != "" && !slices.Contains(out, p) && exists(p) {
			out = append(out, p)
		}
	}
	return out
}

// sight stands for what was in the way when the person was asked.
func sight(paths []string) string {
	h := fnv.New32a()
	for _, p := range paths {
		fmt.Fprintf(h, "%s|%s;", p, signature(p))
	}
	return fmt.Sprintf("%x", h.Sum32())
}

// untrash puts a kept file back and has HolyArrs look at its title again.
func (s *site) untrash(ctx context.Context, t trashed, seen string) error {
	if err := s.putBack(ctx, t, seen); err != nil {
		return err
	}
	if s.q.hub != nil {
		ctx = context.WithoutCancel(ctx)
		if found := s.q.hub.file(ctx, t.Original); found != nil {
			s.q.rescan(ctx, 0, found.TitleID)
		}
	}
	return nil
}

// putBack puts a kept file back where it was. What is there now, the file that
// replaced it, is kept in the trash in its place.
func (s *site) putBack(ctx context.Context, t trashed, seen string) error {
	s.restoring.Lock()
	defer s.restoring.Unlock()
	if !exists(t.Kept) {
		return errors.New("that copy is no longer in the trash")
	}
	there := t.inTheWay()
	if sight(there) != seen {
		return errors.New("the files there have changed; look again before putting it back")
	}
	for _, j := range s.q.snapshot() {
		if j.active() && (j.Src == t.Original || slices.Contains(there, j.Src)) {
			return errors.New("a job is waiting or running for this file")
		}
	}
	shelf := s.q.shelf()
	for _, p := range append(slices.Clone(there), t.Original) {
		if err := shelf.mayChange(ctx, p); err != nil {
			return err
		}
	}
	ctx = context.WithoutCancel(ctx)
	var aside []string
	for _, p := range there {
		kept, err := keepOriginal(ctx, t.Root, p, time.Now())
		if err != nil {
			for _, k := range aside {
				_ = os.Remove(k)
			}
			return fmt.Errorf("could not keep the current file, so nothing was changed: %w", err)
		}
		aside = append(aside, kept)
	}
	if err := os.MkdirAll(filepath.Dir(t.Original), 0o777); err != nil {
		return err
	}
	if err := publish(t.Kept, t.Original); err != nil {
		for i, p := range there {
			if exists(p) {
				_ = os.Remove(aside[i])
			}
		}
		return err
	}
	_ = os.Remove(t.Kept + trashNote)
	s.q.rules.leave(t.Original)
	for i, p := range there {
		noteKept(aside[i], p, t.Original)
		if p != t.Original {
			if err := os.Remove(p); err != nil {
				return err
			}
		}
	}
	s.q.mu.Lock()
	for _, j := range s.q.list {
		if j.Edit != nil && j.Edit.Kept == t.Kept {
			j.Edit.Restored, j.Message = true, "The original was put back."
		}
	}
	s.q.save()
	s.q.mu.Unlock()
	return nil
}

func (s *site) trashCard(t trashed, title int64) card {
	name, err := filepath.Rel(t.Root, t.Original)
	if err != nil {
		name = filepath.Base(t.Original)
	}
	return card{Title: filepath.ToSlash(name), Text: fmt.Sprintf("Replaced %s · %s · %s", t.Day, gigabytes(t.Size), daysLeft(t.Day, s.q.conf().KeepDays, time.Now())),
		Links: []link{{Text: "Put it back", Href: fmt.Sprintf("untrash-%d-%d.html", s.id(t.Kept), title), Kind: "primary"}}}
}

// daysLeft says how long a day's folder has before emptyTrash removes it.
func daysLeft(day string, keep int, now time.Time) string {
	from, err := time.Parse(trashDay, day)
	today, err2 := time.Parse(trashDay, now.Format(trashDay))
	if err != nil || err2 != nil {
		return ""
	}
	switch n := max(keep, 1) - int(today.Sub(from).Hours())/24; {
	case n <= 0:
		return "deleted after today"
	case n == 1:
		return "1 day left"
	default:
		return fmt.Sprintf("%d days left", n)
	}
}

// trashShown is how many cards one list holds.
const trashShown = 200

// untrashPage asks before putting a file back (yes is "") and then does it.
func (s *site) untrashPage(ctx context.Context, id string, title int64, yes string) (int, []byte) {
	kept, ok := s.path(id)
	list := s.q.trashList()
	at := slices.IndexFunc(list, func(t trashed) bool { return ok && t.Kept == kept })
	if at < 0 {
		return s.trashPage("that copy is no longer in the trash", "")
	}
	t := list[at]
	back := link{Text: "Back to the trash", Href: "trash.html"}
	if title > 0 {
		back = link{Text: "Back to the title", Href: fmt.Sprintf("title-%d.html", title)}
	}
	problem := ""
	if yes != "" {
		ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
		defer cancel()
		if err := s.untrash(ctx, t, yes); err != nil {
			problem = err.Error()
		} else if title > 0 {
			return s.render(view{Title: "Put back", Go: fmt.Sprintf("title-%d.html", title)})
		} else {
			return s.trashPage("", "Put back: "+t.Original)
		}
	}
	there := t.inTheWay()
	v := view{Tab: "trash", Title: "Put it back?", Error: problem, Lines: []string{
		fmt.Sprintf("%s goes back to %s (replaced %s, %s).", filepath.Base(t.Kept), t.Original, t.Day, gigabytes(t.Size))}}
	for _, p := range there {
		size := int64(0)
		if st, err := os.Stat(p); err == nil {
			size = st.Size()
		}
		v.Lines = append(v.Lines, fmt.Sprintf("There now: %s (%s). It will be moved to the trash, not overwritten.", p, gigabytes(size)))
	}
	if len(there) == 0 {
		v.Lines = append(v.Lines, "Nothing is there now.")
	}
	v.Links = []link{{Text: "Put it back", Href: fmt.Sprintf("untrashyes-%s-%d-%s.html", id, title, sight(there)), Button: true, Kind: "primary"}, back}
	return s.render(v)
}

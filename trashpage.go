package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// The Trash tab: the kept originals, grouped by the show or film folder they
// came from.

type trashView struct {
	Groups []trashGroup
	Busy   bool
}

type trashGroup struct {
	Name, Text string
	Day        string // the newest
	Size       int64
	ID         int
	Back, Drop bool // whole-group buttons
	Items      []trashItem
	oldest     []trashed // one copy for each file, for putting all back
	all        []trashed
}

type trashItem struct {
	Name, Text, Day string
	Size            int64
	ID              int
}

// trashMax is how many files the tab lists; search and sort work on these.
const trashMax = 2000

// trashGroups sorts the list, newest first as given, into folders.
func (s *site) trashGroups(list []trashed) []trashGroup {
	var out []trashGroup
	at := map[string]int{}
	// The copy to put back for each file, by where it was less the extension:
	// a .mp4 replaced by an .mkv is one file.
	first := map[string]trashed{}
	for _, t := range list {
		rel, err := filepath.Rel(t.Root, t.Original)
		if err != nil {
			rel = filepath.Base(t.Original)
		}
		name, rest, inFolder := strings.Cut(filepath.ToSlash(rel), "/")
		key := filepath.Join(t.Root, name)
		if !inFolder {
			key, name, rest = stemOf(t.Original), filepath.Base(t.Original), filepath.Base(t.Original)
		}
		i, ok := at[key]
		if !ok {
			i = len(out)
			at[key] = i
			out = append(out, trashGroup{Name: name, ID: s.id(key), Day: t.Day})
		}
		g := &out[i]
		g.Size += t.Size
		g.all = append(g.all, t)
		g.Items = append(g.Items, trashItem{Name: rest, ID: s.id(t.Kept), Day: t.Day, Size: t.Size,
			Text: fmt.Sprintf("Replaced %s · %s · %s", t.Day, gigabytes(t.Size), daysLeft(t.Day, s.q.conf().KeepDays, time.Now()))})
		if was, ok := first[stemOf(t.Original)]; !ok || older(t, was) {
			first[stemOf(t.Original)] = t
		}
	}
	for i := range out {
		g := &out[i]
		seen := map[string]bool{}
		for _, t := range g.all {
			if stem := stemOf(t.Original); !seen[stem] {
				seen[stem] = true
				g.oldest = append(g.oldest, first[stem])
			}
		}
		slices.SortFunc(g.oldest, func(a, b trashed) int { return strings.Compare(a.Original, b.Original) })
		g.Back, g.Drop = len(g.oldest) > 1, len(g.all) > 1
		g.Text = fmt.Sprintf("%d files · %s · newest %s", len(g.all), gigabytes(g.Size), g.Day)
	}
	return out
}

// older says a was kept before b: by the day, then by the file's own time.
func older(a, b trashed) bool {
	if a.Day != b.Day {
		return a.Day < b.Day
	}
	x, errA := os.Stat(a.Kept)
	y, errB := os.Stat(b.Kept)
	return errA == nil && errB == nil && x.ModTime().Before(y.ModTime())
}

// bulk is the putting back of a whole folder, which outlasts one page.
type bulk struct {
	name        string
	done, total int
	failed      []string
	running     bool
}

func (s *site) bulkState() bulk {
	s.mu.Lock()
	defer s.mu.Unlock()
	b := s.bulk
	b.failed = slices.Clone(b.failed)
	return b
}

// putAllBack starts putting the files back, and returns at once: a page has
// ten seconds, and a season takes longer than that.
func (s *site) putAllBack(name string, list []trashed) error {
	s.mu.Lock()
	if s.bulk.running {
		s.mu.Unlock()
		return errors.New("another show is still being put back")
	}
	s.bulk = bulk{name: name, total: len(list), running: true}
	s.mu.Unlock()
	s.bulkWait.Add(1)
	go func() {
		defer s.bulkWait.Done()
		ctx := context.Background()
		titles := map[int64]bool{}
		for _, t := range list {
			err := s.putBack(ctx, t, sight(t.inTheWay()))
			if err == nil && s.q.hub != nil {
				if found := s.q.hub.file(ctx, t.Original); found != nil {
					titles[found.TitleID] = true
				}
			}
			s.mu.Lock()
			s.bulk.done++
			if err != nil {
				s.bulk.failed = append(s.bulk.failed, filepath.Base(t.Original)+": "+err.Error())
			}
			s.mu.Unlock()
		}
		for id := range titles {
			s.q.rescan(ctx, 0, id)
		}
		s.mu.Lock()
		s.bulk.running = false
		s.mu.Unlock()
	}()
	return nil
}

// discard deletes kept copies for good.
func (s *site) discard(list []trashed) (int, error) {
	if s.bulkState().running {
		return 0, errors.New("wait until the files being put back are done")
	}
	s.restoring.Lock()
	defer s.restoring.Unlock()
	n := 0
	var failed error
	for _, t := range list {
		if err := os.Remove(t.Kept); err != nil {
			failed = err
			continue
		}
		_ = os.Remove(t.Kept + trashNote)
		n++
	}
	return n, failed
}

func (s *site) trashPage(problem, note string) (int, []byte) {
	v := view{Tab: "trash", Title: "Trash", Error: problem}
	if note != "" {
		v.Lines = append(v.Lines, note)
	}
	b := s.bulkState()
	switch {
	case b.running:
		v.Lines = append(v.Lines, fmt.Sprintf("Putting back %s: %d of %d done.", b.name, b.done, b.total))
		v.Refresh = 2
	case b.total > 0:
		v.Lines = append(v.Lines, fmt.Sprintf("Put back %d of %d files of %s.", b.total-len(b.failed), b.total, b.name))
		v.Lines = append(v.Lines, b.failed...)
	}
	list := s.q.trashList()
	switch {
	case len(list) == 0:
		v.Lines = append(v.Lines, "There are no replaced originals in the trash.")
		return s.render(v)
	default:
		v.Lines = append(v.Lines, "A replaced original is "+s.q.originalsNote())
	}
	if len(list) > trashMax {
		v.Lines = append(v.Lines, fmt.Sprintf("The newest %d of %d are shown.", trashMax, len(list)))
		list = list[:trashMax]
	}
	v.Bin = &trashView{Groups: s.trashGroups(list), Busy: b.running}
	return s.render(v)
}

var trashBack = link{Text: "Back to the trash", Href: "trash.html"}

// listed is up to twenty of the files, one line each.
func listed(list []trashed) []string {
	var out []string
	for i, t := range list {
		if i == 20 {
			return append(out, fmt.Sprintf("…and %d more.", len(list)-i))
		}
		out = append(out, fmt.Sprintf("%s (replaced %s, %s)", filepath.Base(t.Original), t.Day, gigabytes(t.Size)))
	}
	return out
}

// seenAs stands for the copies a person was shown before saying yes.
func seenAs(list []trashed) string {
	var paths []string
	for _, t := range list {
		paths = append(paths, t.Kept)
		paths = append(paths, t.inTheWay()...)
	}
	return sight(paths)
}

// dropPage asks before deleting for good (yes is "") and then does it.
func (s *site) dropPage(name, action, id string, list []trashed, yes string) (int, []byte) {
	problem := ""
	if yes != "" {
		if yes != seenAs(list) {
			problem = "the trash has changed; look again before deleting"
		} else if n, err := s.discard(list); err != nil {
			return s.trashPage(fmt.Sprintf("deleted %d of %d: %v", n, len(list), err), "")
		} else {
			return s.render(view{Title: "Deleted", Go: "trash.html"})
		}
	}
	var size int64
	only := 0
	for _, t := range list {
		size += t.Size
		if len(t.inTheWay()) == 0 {
			only++
		}
	}
	what := "this kept copy"
	if len(list) > 1 {
		what = fmt.Sprintf("these %d kept copies", len(list))
	}
	v := view{Tab: "trash", Title: "Delete now?", Error: problem, Lines: append([]string{
		fmt.Sprintf("Delete %s of %s (%s) for good. This cannot be undone.", what, name, gigabytes(size))}, listed(list)...)}
	if only > 0 {
		note := "%d of them have no file in their place in your Library: deleting them leaves no copy at all."
		switch {
		case len(list) == 1:
			note = "%d file has nothing in its place in your Library: deleting this leaves no copy at all."
		case only == 1:
			note = "%d of them has no file in its place in your Library: deleting it leaves no copy at all."
		}
		v.Lines = append(v.Lines, fmt.Sprintf(note, only))
	}
	v.Links = []link{{Text: "Delete for good", Href: fmt.Sprintf("%syes-%s-%s.html", action, id, seenAs(list)), Button: true, Kind: "destructive"}, trashBack}
	return s.render(v)
}

// trashAction answers trashdrop-<file>, trashgroupdrop-<folder> and
// trashgroupback-<folder>, and their "yes" forms, which end in what was seen.
func (s *site) trashAction(action, id, yes string) (int, []byte) {
	list := s.q.trashList()
	if action == "trashdrop" {
		kept, ok := s.path(id)
		i := slices.IndexFunc(list, func(t trashed) bool { return ok && t.Kept == kept })
		if i < 0 {
			return s.trashPage("that copy is no longer in the trash", "")
		}
		return s.dropPage(filepath.Base(list[i].Original), action, id, list[i:i+1], yes)
	}
	n, err := strconv.Atoi(id)
	groups := s.trashGroups(list)
	i := slices.IndexFunc(groups, func(g trashGroup) bool { return err == nil && g.ID == n })
	if i < 0 {
		return s.trashPage("that folder has nothing left in the trash", "")
	}
	g := groups[i]
	if action == "trashgroupdrop" {
		return s.dropPage(g.Name, action, id, g.all, yes)
	}
	problem := ""
	if yes != "" {
		if yes != seenAs(g.oldest) {
			problem = "the files have changed; look again before putting them back"
		} else if err := s.putAllBack(g.Name, g.oldest); err != nil {
			problem = err.Error()
		} else {
			// Leave this address, so that reloading does not start it again.
			return s.render(view{Title: "Putting back", Go: "trash.html"})
		}
	}
	v := view{Tab: "trash", Title: "Put all back?", Error: problem, Lines: append([]string{
		fmt.Sprintf("Put back %d files of %s. What is in their places now is moved to the trash, not overwritten.", len(g.oldest), g.Name)}, listed(g.oldest)...)}
	if len(g.all) > len(g.oldest) {
		v.Lines = append(v.Lines, "Where a file has several copies, the oldest is put back.")
	}
	v.Links = []link{{Text: "Put all back", Href: fmt.Sprintf("trashgroupbackyes-%s-%s.html", id, seenAs(g.oldest)), Button: true, Kind: "primary"}, trashBack}
	return s.render(v)
}

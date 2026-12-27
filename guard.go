package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"
)

// refused is why a file may not be changed where it is.
type refused string

func (r refused) Error() string { return string(r) }

const (
	seedingWhy   = refused("It is in the downloads folder, where a torrent client may still be seeding it, so it isn't replaced. Choose Save to a folder instead.")
	protectedWhy = refused("This file is protected. Turn its protection off on the title's page in HolyArrs to change it.")
	lookOnlyWhy  = refused("Its Library folder is look-only, so it isn't changed.")
)

// shelf is what HolyArrs says about the Library, read once for the files asked
// about together.
type shelf struct {
	q       *jobs
	folders []libraryFolder
	titles  []titleView
	read    bool
	copies  map[int64][]libFile
}

func (q *jobs) shelf() *shelf { return &shelf{q: q, copies: map[int64][]libFile{}} }

// mayChange says whether HolyArrs lets a file be changed where it is: not a
// protected one, and nothing in a look-only Library folder. A file outside the
// Library is free. When HolyArrs can't be asked about a Library file, that is
// an error too.
func (s *shelf) mayChange(ctx context.Context, path string) error {
	if s.q.hub == nil {
		return nil
	}
	ask := func(err error) error {
		return fmt.Errorf("HolyArrs could not say whether this file is protected, so it was left alone: %w", err)
	}
	if !s.read {
		folders, err := s.q.hub.folders(ctx)
		if err != nil {
			return ask(err)
		}
		var out struct {
			Titles []titleView `json:"titles"`
		}
		if err := s.q.hub.get(ctx, "/api/v1/titles", &out); err != nil {
			return ask(err)
		}
		s.folders, s.titles, s.read = folders, out.Titles, true
	}
	path = filepath.Clean(path)
	real := realPath(path)
	// inside is where path is in a folder; either can be reached through a link.
	inside := func(dir string) (string, bool) {
		if dir == "" {
			return "", false
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil || !filepath.IsLocal(rel) {
			rel, err = filepath.Rel(realPath(dir), real)
		}
		return rel, err == nil && filepath.IsLocal(rel)
	}
	var library libraryFolder
	rel := "" // of path in it
	for _, f := range s.folders {
		if at, ok := inside(f.Path); ok && len(f.Path) > len(library.Path) {
			library, rel = f, at
		}
	}
	if library.ID == 0 {
		return nil
	}
	if library.LookOnly {
		return lookOnlyWhy
	}
	if st, err := os.Stat(path); err == nil && st.IsDir() {
		return nil // each file in it is asked about on its own
	}
	// The titles whose folder holds the file. Where HolyArrs names no folders,
	// every title is asked.
	named := false
	var near []titleView
	for _, t := range s.titles {
		_, holds := inside(t.FolderPath)
		named = named || t.FolderPath != ""
		for _, v := range t.Versions {
			named = named || v.FolderPath != ""
			if _, ok := inside(v.FolderPath); ok {
				holds = true
				if v.LookOnly {
					return lookOnlyWhy
				}
			}
		}
		if holds {
			near = append(near, t)
		}
	}
	at := letters(rel)
	other := func(t titleView) int { // 0 for a title named in the path
		if name := letters(t.Name); name != "" && strings.Contains(at, name) {
			return 0
		}
		return 1
	}
	if !named {
		// The title named in the path first: it is nearly always the one.
		near = slices.Clone(s.titles)
		slices.SortStableFunc(near, func(a, b titleView) int { return other(a) - other(b) })
	}
	beside := false // an extra in the folder of a title named in the path
	for _, t := range near {
		// Every title named in the path is still asked: two can share the top
		// folder, and the other one may own this file and protect it.
		if beside && other(t) != 0 {
			continue
		}
		files, ok := s.copies[t.ID]
		if !ok {
			var err error
			var versions []titleVersion
			if files, versions, err = s.q.hub.copies(ctx, t.ID); err != nil {
				return ask(err)
			}
			// A look-only version's files are not to be changed either.
			for i := range files {
				for _, v := range versions {
					if v.ID == files[i].VersionID {
						files[i].lookOnly, files[i].folder = v.LookOnly, v.FolderID
					}
				}
			}
			s.copies[t.ID] = files
		}
		for _, f := range files {
			if f.folder != 0 && f.folder != library.ID {
				continue
			}
			if p := filepath.Clean(filepath.FromSlash(f.RelativePath)); p != rel {
				beside = beside || other(t) == 0 && top(p) == top(rel)
				continue
			}
			if f.Protected {
				return protectedWhy
			}
			if f.lookOnly {
				return lookOnlyWhy
			}
			if f.folder != 0 {
				return nil // this is the file, no other title has it
			}
		}
	}
	return nil
}

// top is the first folder of a path in the Library.
func top(rel string) string {
	first, _, _ := strings.Cut(filepath.ToSlash(rel), "/")
	return first
}

// letters is a name without the marks and spaces that folders leave out.
func letters(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, s)
}

// realPath is p with its links followed, or p itself when it is not there.
func realPath(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return p
}

// seeding says whether a file is in the downloads folder.
func (q *jobs) seeding(path string) bool {
	downloads := q.folders[downloadsFolder]
	if downloads == "" {
		return false
	}
	return within(downloads, path) || within(realPath(downloads), realPath(path))
}

// mayReplaceFile says whether a job may swap src for its result.
func (s *shelf) mayReplaceFile(ctx context.Context, src string) error {
	if s.q.seeding(src) {
		return seedingWhy
	}
	return s.mayChange(ctx, src)
}

// refusedNow is the refusal to tell of when a job is queued. A lookup that
// fails does not count: the job asks again before it swaps anything.
func (s *shelf) refusedNow(src string) (refused, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var why refused
	return why, errors.As(s.mayReplaceFile(ctx, src), &why)
}

// addRefused lists a file a job passed by, once for the same reason.
func (q *jobs) addRefused(j *Job, why refused) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if slices.ContainsFunc(q.list, func(o *Job) bool { return o.Refused && o.Src == j.Src && o.Message == string(why) }) {
		return
	}
	j.Refused = true
	added := q.add(j)
	added.State, added.Message, added.Finished, added.Progress = stateSkipped, string(why), time.Now(), 1
	q.save()
}

package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"time"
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
	var library libraryFolder
	for _, f := range s.folders {
		if f.Path != "" && within(f.Path, path) && len(f.Path) > len(library.Path) {
			library = f
		}
	}
	if library.ID == 0 {
		return nil
	}
	if library.LookOnly {
		return lookOnlyWhy
	}
	// The titles whose folder holds the file. Where HolyArrs names no folders,
	// every title is asked.
	named := false
	var near []titleView
	for _, t := range s.titles {
		holds := t.FolderPath != "" && within(t.FolderPath, path)
		named = named || t.FolderPath != ""
		for _, v := range t.Versions {
			named = named || v.FolderPath != ""
			if v.FolderPath != "" && within(v.FolderPath, path) {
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
	if !named {
		near = s.titles
	}
	for _, t := range near {
		files, ok := s.copies[t.ID]
		if !ok {
			var err error
			var versions []titleVersion
			if files, versions, err = s.q.hub.copies(ctx, t.ID); err != nil {
				return ask(err)
			}
			// A look-only version's files are not to be changed either.
			for i := range files {
				files[i].lookOnly = slices.ContainsFunc(versions, func(v titleVersion) bool { return v.ID == files[i].VersionID && v.LookOnly })
			}
			s.copies[t.ID] = files
		}
		for _, f := range files {
			if filepath.Join(library.Path, filepath.FromSlash(f.RelativePath)) != path {
				continue
			}
			if f.Protected {
				return protectedWhy
			}
			if f.lookOnly {
				return lookOnlyWhy
			}
		}
	}
	return nil
}

// seeding says whether a file is in the downloads folder.
func (q *jobs) seeding(path string) bool {
	downloads := q.folders[downloadsFolder]
	if downloads == "" {
		return false
	}
	real := func(p string) string {
		if r, err := filepath.EvalSymlinks(p); err == nil {
			return r
		}
		return p
	}
	return within(downloads, path) || within(real(downloads), real(path))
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

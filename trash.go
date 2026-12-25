package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"time"
)

// A replaced original is kept in trashDir at the top of the granted folder it
// was in, under the day it was replaced and then its own path:
// .transcode-trash/2026-01-31/Film (2020)/Film.mkv. The name starts with a
// dot, so folder jobs and pages pass it by.
const (
	trashDir    = ".transcode-trash"
	trashDay    = "2006-01-02"
	keptDays    = 14
	keptDaysMax = 365
)

// trashRoot is the deepest granted folder src is in, or src's own folder.
func (q *jobs) trashRoot(src string) string {
	best := ""
	for _, f := range q.folders {
		if within(f, src) && len(f) > len(best) {
			best = f
		}
	}
	if best == "" {
		return filepath.Dir(src)
	}
	return best
}

// keepOriginal puts a second name for src in the trash, leaving src where it
// is, and returns that name. Where the filesystem cannot link, it copies.
func keepOriginal(ctx context.Context, root, src string, now time.Time) (string, error) {
	rel, err := filepath.Rel(root, src)
	if err != nil || !filepath.IsLocal(rel) {
		rel = filepath.Base(src)
	}
	to := filepath.Join(root, trashDir, now.Format(trashDay), rel)
	if exists(to) { // replaced twice in one day
		ext := filepath.Ext(to)
		to = fmt.Sprintf("%s.%s%s", stemOf(to), now.Format("150405.000"), ext)
	}
	if err := os.MkdirAll(filepath.Dir(to), 0o777); err != nil {
		return "", err
	}
	if os.Link(src, to) == nil {
		return to, nil
	}
	if _, err := os.Stat(src); err != nil {
		return "", err // copyFile leaves a missing source out without a word
	}
	if err := copyFile(ctx, src, to); err != nil {
		return "", err
	}
	return to, nil
}

// emptyTrash removes the days that have been kept long enough. Only folders
// named as a day are touched. With keeping turned off, what was kept before
// still gets one day.
func (q *jobs) emptyTrash(now time.Time) {
	days := max(q.conf().KeepDays, 1)
	// A day folder expires once even its last replacement is days old.
	cutoff := now.AddDate(0, 0, -(days + 1))
	for _, root := range q.folders {
		trash := filepath.Join(root, trashDir)
		if st, err := os.Lstat(trash); err != nil || !st.IsDir() {
			continue
		}
		entries, err := os.ReadDir(trash)
		if err != nil {
			if !errors.Is(err, fs.ErrNotExist) {
				log.Printf("could not read %s: %v", trash, err)
			}
			continue
		}
		for _, e := range entries {
			day, err := time.ParseInLocation(trashDay, e.Name(), now.Location())
			if err != nil || !e.IsDir() || day.After(cutoff) {
				continue
			}
			if err := os.RemoveAll(filepath.Join(trash, e.Name())); err != nil {
				log.Printf("could not empty %s: %v", filepath.Join(trash, e.Name()), err)
			}
		}
	}
}

// originalsNote says on a page what becomes of a replaced file.
func (q *jobs) originalsNote() string {
	days := q.conf().KeepDays
	switch days {
	case 0:
		return "deleted once the new file has passed its checks. This cannot be undone."
	case 1:
		return "moved to " + trashDir + " and deleted after a day."
	}
	return fmt.Sprintf("moved to %s and deleted after %d days.", trashDir, days)
}

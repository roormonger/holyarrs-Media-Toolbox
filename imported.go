package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
)

// A removed replacement whose files were still in place may or may not have
// been imported: HolyArrs copies them across drives and leaves them behind, and
// it imports the originals when it will not take what was handed back. Only the
// Library says which happened.
type leftover struct {
	job    *Job
	title  int64
	sizes  []int64 // of the new files still in place
	moved  int     // new files no longer there, so taken
	ending string  // what is true whatever the Library says
}

// leftIn notes what is left of a job's new files, before they are removed.
func leftIn(j *Job, dir string) leftover {
	l := leftover{job: j}
	if j.Info != nil {
		l.title = j.Info.TitleID
	}
	for _, v := range j.Videos {
		if st, err := os.Stat(filepath.Join(dir, v)); err == nil {
			l.sizes = append(l.sizes, st.Size())
		} else {
			l.moved++
		}
	}
	return l
}

// outcome says what became of the new files, or nothing when HolyArrs can't
// tell. A file in the Library with the same size as a new one is that file.
func (h *hub) outcome(ctx context.Context, l leftover) string {
	if h == nil || l.title == 0 {
		return ""
	}
	files, _, err := h.copies(ctx, l.title)
	if err != nil {
		log.Printf("could not see what was imported for title %d: %v", l.title, err)
		return ""
	}
	held := map[int64]int{}
	for _, f := range files {
		if f.State == "present" {
			held[f.Size]++
		}
	}
	taken, all := l.moved, l.moved+len(l.sizes)
	for _, size := range l.sizes {
		if held[size] > 0 {
			held[size]--
			taken++
		}
	}
	switch {
	case taken == all:
		return "imported"
	case taken > 0:
		return fmt.Sprintf("%s: the Library holds %d of the %d new files", l.ending, taken, all)
	case all == 1:
		return l.ending + ": the Library does not hold the new file"
	}
	return l.ending + ": the Library does not hold the new files"
}

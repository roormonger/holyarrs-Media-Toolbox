package main

// What is shown after something is started by hand: its progress, on the Jobs
// tab, rather than a jump to the Dashboard.

import (
	"fmt"
	"strings"
)

// lastJob is the newest job's number.
func (q *jobs) lastJob() int {
	n := 0
	for _, j := range q.snapshot() {
		n = max(n, j.ID)
	}
	return n
}

// started leaves for the progress of the jobs made after number before, so a
// reload cannot queue them again.
func (s *site) started(before int) (int, []byte) {
	last := s.q.lastJob()
	return s.render(view{Tab: "jobs", Title: "Queued", Go: fmt.Sprintf("started-%d-%d.html", before+1, last)})
}

// startedShown is how many of a run's jobs get a card of their own.
const startedShown = 20

func (s *site) startedPage(from, to int) (int, []byte) {
	v := view{Tab: "jobs", Title: "Started", Links: []link{jobsBack,
		{Text: "Run another", Href: "roots.html", Button: true, Kind: "primary"},
		{Text: "See all on the Dashboard", Href: "index.html", Button: true}}}
	all := s.q.snapshot() // newest first
	count := map[string]int{}
	var mine []Job
	for i := len(all) - 1; i >= 0; i-- {
		if j := all[i]; j.ID >= from && j.ID <= to && j.Fix == nil && j.Edit == nil {
			mine = append(mine, j)
			count[j.State]++
			if j.active() {
				v.Refresh = 3
			}
		}
	}
	if len(mine) == 0 {
		v.Lines = []string{"Nothing new was queued: it already has a job waiting or running, or the jobs have been cleared from the list."}
		return s.render(v)
	}
	var sum []string
	for _, state := range []string{stateRunning, stateQueued, stateDone, stateSkipped, stateFailed, stateCancelled} {
		if count[state] > 0 {
			sum = append(sum, fmt.Sprintf("%d %s", count[state], state))
		}
	}
	files := "1 file"
	if len(mine) > 1 {
		files = fmt.Sprintf("%d files", len(mine))
	}
	v.Lines = []string{files + ": " + strings.Join(sum, ", ") + "."}
	// What is running first, then what is finished, then what waits.
	rank := func(j Job) int {
		switch j.State {
		case stateRunning:
			return 0
		case stateQueued:
			return 2
		}
		return 1
	}
	for r := 0; r < 3; r++ {
		for _, j := range mine {
			if rank(j) != r || len(v.Cards) >= startedShown {
				continue
			}
			text := j.Message
			if j.State == stateRunning && j.Progress > 0 {
				text += fmt.Sprintf(" %d%%", int(j.Progress*100))
			}
			c := card{Title: j.Title, Tag: j.State, Text: text,
				Links: []link{{Text: "Details", Href: fmt.Sprintf("job-%d-%d-%d.html", j.ID, from, to)}}}
			if j.active() {
				c.Links = append(c.Links, link{Text: "Cancel", Href: fmt.Sprintf("cancel-%d-%d-%d.html", j.ID, from, to), Kind: "destructive"})
			}
			v.Cards = append(v.Cards, c)
		}
	}
	if len(mine) > startedShown {
		v.Lines = append(v.Lines, fmt.Sprintf("%d are shown; the rest are on the Dashboard.", startedShown))
	}
	return s.render(v)
}

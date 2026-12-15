package main

import (
	"cmp"
	"fmt"
	"math"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// queueItem is one job on the dashboard, running or waiting its turn.
type queueItem struct {
	ID      int
	Running bool
	Title   string
	Sub     string // the episode, or the year
	File    string
	Poster  string
	Percent int
	Stats   string
}

func queueItemOf(j Job, now time.Time) queueItem {
	it := queueItem{ID: j.ID, Running: j.State == stateRunning, Title: j.Title, Percent: int(j.Progress * 100)}
	var videos []string
	for _, f := range j.Files {
		if isVideo(f) {
			videos = append(videos, filepath.Base(f))
		}
	}
	if len(videos) == 0 && j.Src != "" {
		videos = []string{filepath.Base(j.Src)}
	}
	if it.Running && j.Current != "" {
		videos = []string{j.Current}
	}
	if len(videos) == 1 {
		it.File = videos[0]
	} else if len(videos) > 1 {
		it.File = fmt.Sprintf("%d files", len(videos))
	}

	var episodes []string
	for _, n := range videos {
		m := episodeTag.FindStringSubmatch(n)
		if m == nil {
			continue
		}
		season, _ := strconv.Atoi(m[1])
		episode, _ := strconv.Atoi(m[2])
		tag := fmt.Sprintf("S%02dE%02d", season, episode)
		if j.Info != nil && len(videos) == 1 {
			for _, e := range j.Info.Episodes {
				if e.Season == season && e.Episode == episode && e.Name != "" {
					tag += " · " + e.Name
				}
			}
		}
		episodes = append(episodes, tag)
	}
	it.Sub = strings.Join(episodes, ", ")
	if i := j.Info; i != nil {
		it.Title, it.Poster = cmp.Or(i.Name, it.Title), i.Poster
		if it.Sub == "" && i.Year > 0 {
			it.Sub = fmt.Sprint(i.Year)
		}
	}
	it.Stats = queueStats(j, now)
	return it
}

// queueStats is the small line under a job: what it is doing and how fast.
func queueStats(j Job, now time.Time) string {
	var out []string
	if j.State != stateRunning {
		out = append(out, "waiting")
		if j.Message != "" && j.Message != "waiting" {
			out = []string{j.Message}
		}
	} else {
		out = append(out, j.Message)
		if j.FPS > 0 {
			out = append(out, fmt.Sprintf("%.0f fps", j.FPS))
		}
		if j.Speed > 0 {
			out = append(out, fmt.Sprintf("%.1f× real time", j.Speed))
		}
		if !j.Started.IsZero() {
			ran := now.Sub(j.Started)
			out = append(out, "running "+cmp.Or(took(ran), "0s"))
			// Too little done says nothing about the rest.
			if j.Progress >= 0.03 && ran >= 10*time.Second {
				left := time.Duration(math.Round(ran.Seconds()*(1-j.Progress)/j.Progress)) * time.Second
				out = append(out, "about "+cmp.Or(took(left), "1s")+" left")
			}
		}
	}
	if j.Profile != nil {
		out = append(out, j.Profile.Name+" profile")
	}
	return strings.Join(slices.DeleteFunc(out, func(s string) bool { return s == "" }), " · ")
}

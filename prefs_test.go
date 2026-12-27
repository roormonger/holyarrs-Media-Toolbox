package main

import (
	"encoding/base64"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func TestSettingsAreKept(t *testing.T) {
	file := filepath.Join(t.TempDir(), "settings.json")
	p := openPrefs(file)
	if s := p.settings(); s.AtOnce != 1 || s.HoldOnFailure || s.KeepDays != keptDays {
		t.Fatalf("defaults: %+v", s)
	}
	if err := p.put(map[string]string{"keep_originals": "7", "at_once": "2"}); err != nil {
		t.Fatal(err)
	}
	if s := openPrefs(file).settings(); s.KeepDays != 7 || s.AtOnce != 2 {
		t.Fatalf("after a restart: %+v", s)
	}
}

func TestSettingsTabSaves(t *testing.T) {
	dir := t.TempDir()
	q := newJobs(nil, settings{}, map[string]string{"downloads": dir}, nil, filepath.Join(dir, "jobs.json"))
	q.keep(openPrefs(filepath.Join(dir, "settings.json")))
	s := &site{q: q}
	values := map[string]string{"on_failure": "hold for review", "at_once": "3", "keep_jobs": "50",
		"keep_originals": "0", "track_names": "Tidy up", "chapter_names": "Leave as is", "log_steps": "true"}
	save := func() string {
		raw, _ := json.Marshal(values)
		_, body := s.file(t.Context(), "settings."+base64.RawURLEncoding.EncodeToString(raw)+".html")
		return string(body)
	}
	t.Cleanup(func() { (settings{}).use() })
	save()
	want := settings{HoldOnFailure: true, AtOnce: 3, KeepJobs: 50, KeepDays: 0, LogSteps: true, TrackNames: true}
	if got := q.conf(); got != want {
		t.Fatalf("saved %+v", got)
	}
	values["keep_originals"] = "-1"
	if page := save(); !strings.Contains(page, "Settings not saved") || q.conf() != want {
		t.Fatal("a bad number was saved")
	}
	if _, page := s.file(t.Context(), "settings.html"); !strings.Contains(string(page), `name="keep_originals"`) {
		t.Fatal("no settings tab")
	}
}

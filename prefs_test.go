package main

import (
	"encoding/base64"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func dialog(values map[string]string) func(string) string {
	return func(name string) string {
		return values[strings.ToLower(strings.TrimPrefix(name, "HOLYARRS_PLUGIN_SETTING_"))]
	}
}

func TestDialogSettingsAreCarriedOver(t *testing.T) {
	file := filepath.Join(t.TempDir(), "settings.json")
	old := map[string]string{"keep_originals": "30", "on_failure": "hold for review", "at_once": "2"}

	p := openPrefs(file, dialog(old))
	if s := p.settings(); !p.fresh || s.KeepDays != 30 || !s.HoldOnFailure || s.AtOnce != 2 {
		t.Fatalf("first start: %+v", s)
	}
	if err := p.put(map[string]string{"keep_originals": "7"}); err != nil {
		t.Fatal(err)
	}
	// The dialog still says 30, which is no news.
	if s := openPrefs(file, dialog(old)).settings(); s.KeepDays != 7 || !s.HoldOnFailure {
		t.Fatalf("an unchanged dialog undid the tab: %+v", s)
	}
	old["keep_originals"] = "60"
	p = openPrefs(file, dialog(old))
	if s := p.settings(); s.KeepDays != 60 {
		t.Fatalf("a change in the dialog was missed: %+v", s)
	}
	if err := p.put(nil); err != nil {
		t.Fatal(err)
	}
	// A later version has no dialog at all.
	if s := openPrefs(file, dialog(nil)).settings(); s.KeepDays != 60 || !s.HoldOnFailure || s.AtOnce != 2 {
		t.Fatalf("without the dialog: %+v", s)
	}
}

func TestDashboardJobsAtOnceIsCarriedOver(t *testing.T) {
	dir := t.TempDir()
	q := newJobs(nil, settings{AtOnce: 1}, map[string]string{"downloads": dir}, nil, filepath.Join(dir, "jobs.json"))
	q.rules.data.AtOnce, q.rules.data.AtOnceFor = 4, 1
	file := filepath.Join(dir, "settings.json")
	q.keep(openPrefs(file, dialog(map[string]string{"at_once": "1"})))
	if got := q.conf().AtOnce; got != 4 {
		t.Fatalf("%d at once", got)
	}
	if got := openPrefs(file, dialog(map[string]string{"at_once": "1"})).settings().AtOnce; got != 4 {
		t.Fatalf("%d at once after a restart", got)
	}
}

func TestSettingsTabSaves(t *testing.T) {
	dir := t.TempDir()
	q := newJobs(nil, settings{}, map[string]string{"downloads": dir}, nil, filepath.Join(dir, "jobs.json"))
	q.keep(openPrefs(filepath.Join(dir, "settings.json"), dialog(nil)))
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

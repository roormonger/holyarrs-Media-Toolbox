package main

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// prefsForm is the Settings tab's fields.
type prefsForm struct {
	OnFailure, TrackNames, ChapterNames []option
	AtOnce, KeepJobs, KeepDays          int
	LogSteps                            bool
	MaxAtOnce, MaxDays                  int
}

const settingsTmpl = `{{define "settings"}}<form id="settings" onsubmit="return false">
<fieldset><legend>Jobs</legend>
<label>If a download cannot be processed<select name="on_failure">{{template "options" .OnFailure}}</select></label>
<label>Files processed at once<input type="number" name="at_once" min="1" max="{{.MaxAtOnce}}" value="{{.AtOnce}}"><span>Also on the Dashboard.</span></label>
<label>Finished jobs to keep in the list<input type="number" name="keep_jobs" min="10" max="1000" value="{{.KeepJobs}}"></label>
</fieldset>
<fieldset><legend>Files</legend>
<label>Keep replaced originals for (days)<input type="number" name="keep_originals" min="0" max="{{.MaxDays}}" value="{{.KeepDays}}"><span>They wait in .transcode-trash at the top of their folder. 0 deletes them at once.</span></label>
<label>Track names<select name="track_names">{{template "options" .TrackNames}}</select><span>Tidy up: a name in another language, such as Inglés DD+ 5.1, becomes English DD+ 5.1. Names it does not fully understand stay.</span></label>
<label>Chapter names<select name="chapter_names">{{template "options" .ChapterNames}}</select><span>Tidy up: numbered chapters in another language, such as Capítulo 01, become Chapter 1. Real chapter titles stay.</span></label>
</fieldset>
<fieldset><legend>Log</legend>
<label class="check all"><input type="checkbox" name="log_steps"{{if .LogSteps}} checked{{end}}> Write every step to the plugin log<span>Off: only problems and results.</span></label>
</fieldset>
<button type="button" id="save-settings" class="primary">Save settings</button>
</form>
<script>
document.getElementById('save-settings').onclick = () => {
	const values = {}
	for (const e of document.getElementById('settings').elements) {
		if (e.name) values[e.name] = e.type === 'checkbox' ? String(e.checked) : e.value
	}
	const bytes = new TextEncoder().encode(JSON.stringify(values))
	const packed = btoa(String.fromCharCode(...bytes)).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '')
	location.href = 'settings.' + packed + '.html'
}
</script>{{end}}`

func (s *site) settingsPage(title, problem string) (int, []byte) {
	c := s.q.conf()
	onFailure, tidy := "import the original", func(on bool) []option {
		now := "Leave as is"
		if on {
			now = "Tidy up"
		}
		return choose(now, "Leave as is", "Leave as is", "Tidy up", "Tidy up")
	}
	if c.HoldOnFailure {
		onFailure = "hold for review"
	}
	return s.render(view{Tab: "settings", Title: title, Error: problem, Prefs: &prefsForm{
		OnFailure:  choose(onFailure, "import the original", "Import the original", "hold for review", "Hold for review"),
		TrackNames: tidy(c.TrackNames), ChapterNames: tidy(c.ChapterNames),
		AtOnce: c.AtOnce, KeepJobs: c.KeepJobs, KeepDays: c.KeepDays, LogSteps: c.LogSteps,
		MaxAtOnce: atOnceMax, MaxDays: keptDaysMax,
	}})
}

// storeSettings saves the values the Settings tab put in a page name.
func (s *site) storeSettings(packed string) (int, []byte) {
	raw, err := base64.RawURLEncoding.DecodeString(packed)
	var v map[string]string
	if err != nil || json.Unmarshal(raw, &v) != nil {
		return s.settingsPage("Settings not saved", "They could not be read; try saving again.")
	}
	var bad []string
	out := map[string]string{}
	number := func(key, label string, low, high int) {
		n, err := strconv.Atoi(strings.TrimSpace(v[key]))
		if err != nil || n < low || n > high {
			bad = append(bad, fmt.Sprintf("%s must be a whole number from %d to %d", label, low, high))
		}
		out[key] = strconv.Itoa(n)
	}
	pick := func(key, label string, allowed ...string) {
		for _, a := range allowed {
			if v[key] == a {
				out[key] = a
				return
			}
		}
		bad = append(bad, "choose "+label)
	}
	pick("on_failure", "what happens to a download that cannot be processed", "import the original", "hold for review")
	number("at_once", "Files processed at once", 1, atOnceMax)
	number("keep_jobs", "Finished jobs to keep", 10, 1000)
	number("keep_originals", "Days to keep originals", 0, keptDaysMax)
	pick("track_names", "what to do with track names", "Leave as is", "Tidy up")
	pick("chapter_names", "what to do with chapter names", "Leave as is", "Tidy up")
	pick("log_steps", "whether to log every step", "true", "false")
	if len(bad) > 0 {
		return s.settingsPage("Settings not saved", strings.Join(bad, "; "))
	}
	if err := s.q.change(out); err != nil {
		return s.settingsPage("Settings not saved", err.Error())
	}
	return s.render(view{Title: "Saved", Go: "settings.html"})
}

package main

import (
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"maps"
	"os"
	"strings"
	"sync"
)

// prefKeys are the settings the plugin keeps itself, by the names they have in
// the manifest.
var prefKeys = []string{"on_failure", "at_once", "keep_jobs", "keep_originals", "track_names", "chapter_names", "log_steps"}

// prefs is settings.json. HolyArrs' settings dialog still has the same choices
// for now, so what it last said is kept too: a choice changed there is taken
// over, and one it has not changed leaves the Settings tab's alone. Once the
// manifest drops them, HolyArrs sends nothing and only the file is left.
type prefs struct {
	file string
	mu   sync.Mutex
	data struct {
		Values map[string]string `json:"values"`
		Dialog map[string]string `json:"dialog,omitempty"`
	}
	// fresh is that there was no file yet.
	fresh bool
}

func openPrefs(file string, env func(string) string) *prefs {
	p := &prefs{file: file}
	raw, err := os.ReadFile(file)
	p.fresh = errors.Is(err, fs.ErrNotExist)
	if err == nil {
		err = json.Unmarshal(raw, &p.data)
	}
	if err != nil && !p.fresh {
		log.Printf("could not read the settings: %v", err)
	}
	if p.data.Values == nil {
		p.data.Values = map[string]string{}
	}
	if p.data.Dialog == nil {
		p.data.Dialog = map[string]string{}
	}
	for _, key := range prefKeys {
		v := strings.TrimSpace(env("HOLYARRS_PLUGIN_SETTING_" + strings.ToUpper(key)))
		if v != "" && v != p.data.Dialog[key] {
			p.data.Values[key], p.data.Dialog[key] = v, v
		}
	}
	return p
}

// settings reads the kept values the way the dialog's were read.
func (p *prefs) settings() settings {
	p.mu.Lock()
	defer p.mu.Unlock()
	return readSettings(func(name string) string {
		return p.data.Values[strings.ToLower(strings.TrimPrefix(name, "HOLYARRS_PLUGIN_SETTING_"))]
	})
}

// put changes these values and writes the file. Nothing changes if it cannot
// be written.
func (p *prefs) put(values map[string]string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	before := maps.Clone(p.data.Values)
	maps.Copy(p.data.Values, values)
	err := writeJSON(p.file, p.data)
	if err != nil {
		p.data.Values = before
	}
	return err
}

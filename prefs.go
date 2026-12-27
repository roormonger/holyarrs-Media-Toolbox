package main

import (
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"maps"
	"os"
	"sync"
)

// prefs is settings.json, the choices made on the Settings tab.
type prefs struct {
	file string
	mu   sync.Mutex
	data struct {
		Values map[string]string `json:"values"`
	}
}

func openPrefs(file string) *prefs {
	p := &prefs{file: file}
	raw, err := os.ReadFile(file)
	if err == nil {
		err = json.Unmarshal(raw, &p.data)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		log.Printf("could not read the settings: %v", err)
	}
	if p.data.Values == nil {
		p.data.Values = map[string]string{}
	}
	return p
}

// settings is the kept values, with the default for each one not chosen.
func (p *prefs) settings() settings {
	p.mu.Lock()
	defer p.mu.Unlock()
	return readSettings(func(key string) string { return p.data.Values[key] })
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

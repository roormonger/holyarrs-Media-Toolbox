// The Media Toolbox plugin: it re-encodes video and tidies audio and subtitle
// tracks, for new downloads before HolyArrs imports them, or by hand.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"strings"
	"syscall"
	"time"
	// Job hours are in the server's time zone, which the sandbox may not be
	// able to read from the system.
	_ "time/tzdata"
)

const (
	pagesHook = "/api/v1/plugin-hooks/pages"
	checkHook = "/api/v1/plugin-hooks/import-check"
)

type client struct {
	target, token string
	http          *http.Client
}

func (c *client) call(ctx context.Context, method, path string, body any) (int, []byte, error) {
	return c.read(ctx, method, path, body, 1<<20)
}

// read is call for answers of up to max bytes; a longer one is cut short.
func (c *client) read(ctx context.Context, method, path string, body any, max int64) (int, []byte, error) {
	var in io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return 0, nil, err
		}
		in = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.target+path, in)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Content-Type", "application/json")
	res, err := c.http.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer res.Body.Close()
	out, err := io.ReadAll(io.LimitReader(res.Body, max))
	if err == nil && res.StatusCode >= 300 {
		err = fmt.Errorf("%s: %s", res.Status, out)
	}
	return res.StatusCode, out, err
}

// hookJob is one question HolyArrs has for the plugin.
type hookJob struct {
	ID      string          `json:"id"`
	Payload json.RawMessage `json:"payload"`
}

// serve asks for jobs on one hook until ctx ends and answers each on its own,
// so a slow answer never holds up the next question. ready runs before the
// first ask and again after HolyArrs was away.
func (c *client) serve(ctx context.Context, path string, ready func() error, answer func(json.RawMessage) (any, error)) {
	declared := false
	for ctx.Err() == nil {
		status, raw, err := 0, []byte(nil), error(nil)
		if !declared && ready != nil {
			err = ready()
			declared = err == nil
		}
		if err == nil {
			status, raw, err = c.call(ctx, http.MethodGet, path, nil)
		}
		if err != nil {
			if ctx.Err() == nil {
				log.Printf("%s: %v", path, err)
				declared = false
				select {
				case <-ctx.Done():
				case <-time.After(5 * time.Second):
				}
			}
			continue
		}
		if status == http.StatusNoContent {
			continue
		}
		var j hookJob
		if err := json.Unmarshal(raw, &j); err != nil {
			log.Printf("%s: %v", path, err)
			continue
		}
		go func() {
			out := map[string]any{"job": j.ID}
			if data, err := answer(j.Payload); err != nil {
				out["error"] = err.Error()
			} else {
				out["data"] = data
			}
			if _, _, err := c.call(ctx, http.MethodPost, path, out); err != nil && ctx.Err() == nil {
				log.Printf("%s: answer: %v", path, err)
			}
		}()
	}
}

// spareFolders is how many folders besides downloads the manifest asks for.
const spareFolders = 7

// folders are the ones the owner gave, by the name the manifest asks with.
func folders(env func(string) string) (map[string]string, []root) {
	names := []string{downloadsFolder}
	for i := 1; i <= spareFolders; i++ {
		names = append(names, fmt.Sprintf("folder %d", i))
	}
	byName := map[string]string{}
	var roots []root
	for _, name := range names {
		p := env("HOLYARRS_PLUGIN_FOLDER_" + upper(strings.ReplaceAll(name, " ", "_")))
		if p == "" {
			continue
		}
		byName[name] = filepath.Clean(p)
		roots = append(roots, root{Name: name, Path: filepath.Clean(p), Write: true})
	}
	return byName, roots
}

func upper(s string) string { return string(bytes.ToUpper([]byte(s))) }

func main() {
	log.SetFlags(0)
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()

	c := &client{target: os.Getenv("HOLYARRS_PLUGIN_TARGET"), token: os.Getenv("HOLYARRS_PLUGIN_TOKEN"),
		http: &http.Client{Timeout: time.Minute}}
	data := os.Getenv("HOLYARRS_PLUGIN_DATA")
	if c.target == "" || data == "" {
		log.Fatal("run this inside HolyArrs")
	}
	kept := openPrefs(filepath.Join(data, "settings.json"))
	set := kept.settings()
	byName, roots := folders(os.Getenv)
	if byName[downloadsFolder] == "" {
		log.Fatal("give the plugin its downloads folder on the Plugins page")
	}
	tools, err := loadTools()
	if err != nil {
		log.Fatal(err)
	}
	debug.FreeOSMemory() // unpacking took about 250 MiB
	saved, err := openProfiles(filepath.Join(data, "profiles.json"))
	if err != nil {
		log.Fatal(err)
	}
	q := newJobs(tools, set, byName, saved, filepath.Join(data, "jobs.json"))
	q.keep(kept)
	q.hub = &hub{c: c, art: filepath.Join(data, "art")}
	s := &site{q: q, roots: roots}

	go c.serve(ctx, checkHook, nil, func(raw json.RawMessage) (any, error) {
		var in checkJob
		if err := json.Unmarshal(raw, &in); err != nil {
			return nil, err
		}
		a := q.check(ctx, in)
		log.Printf("check %q: %s %s", in.Title, a.Answer, a.Reason)
		return a, nil
	})
	recount := make(chan struct{}, 1)
	q.fixed = func() {
		select {
		case recount <- struct{}{}:
		default: // one is already asked for
		}
	}
	go s.counting(ctx, recount)
	declare := func() error { return s.declare(ctx) }
	go c.serve(ctx, pagesHook, declare, func(raw json.RawMessage) (any, error) {
		var in struct {
			Path string `json:"path"`
		}
		if err := json.Unmarshal(raw, &in); err != nil {
			return nil, err
		}
		status, body := s.file(ctx, in.Path)
		return map[string]any{"status": status, "body": body}, nil
	})
	go func() {
		t := time.NewTicker(time.Minute)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-t.C:
				q.sweep(now)
				q.schedule(now)
			}
		}
	}()
	log.Print("ready")
	q.run(ctx)
}

//go:build linux

// The transcode test plugin: one page with a button per capability the real
// plugin will need.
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
	"strings"
	"syscall"
	"time"
)

func logLine(test, line string) { log.Printf("%s: %s", test, line) }

type app struct {
	target, token string
	client        *http.Client
	ff            *ffmpeg
	report        report
}

func main() {
	log.SetFlags(0)
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()
	ff, err := loadFFmpeg()
	if err != nil {
		log.Fatal(err)
	}
	a := &app{target: os.Getenv("HOLYARRS_PLUGIN_TARGET"), token: os.Getenv("HOLYARRS_PLUGIN_TOKEN"),
		client: &http.Client{Timeout: time.Minute}, ff: ff}
	if a.target == "" {
		log.Fatal("HOLYARRS_PLUGIN_TARGET is not set: run this inside HolyArrs")
	}
	page := `[{"id":"tests","title":"Transcode tests","file":"index.html"}]`
	for declared := false; ctx.Err() == nil; {
		if !declared {
			if _, _, err := a.call(ctx, http.MethodPut, []byte(page)); err != nil {
				log.Printf("add the page: %v", err)
				pause(ctx)
				continue
			}
			declared = true
			log.Print("ready")
		}
		if err := a.serve(ctx); err != nil && ctx.Err() == nil {
			log.Printf("serve the page: %v", err)
			declared = false // HolyArrs may have restarted
			pause(ctx)
		}
	}
}

func pause(ctx context.Context) {
	select {
	case <-ctx.Done():
	case <-time.After(5 * time.Second):
	}
}

func (a *app) call(ctx context.Context, method string, body []byte) (int, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, method, a.target+"/api/v1/plugin-hooks/pages", bytes.NewReader(body))
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Authorization", "Bearer "+a.token)
	req.Header.Set("Content-Type", "application/json")
	res, err := a.client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer res.Body.Close()
	out, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err == nil && res.StatusCode >= 300 {
		err = fmt.Errorf("%s: %s", res.Status, out)
	}
	return res.StatusCode, out, err
}

// serve waits for HolyArrs to ask for one file of the page and hands it over.
func (a *app) serve(ctx context.Context) error {
	status, raw, err := a.call(ctx, http.MethodGet, nil)
	if err != nil || status == http.StatusNoContent {
		return err
	}
	var job struct {
		ID      string `json:"id"`
		Payload struct {
			Path string `json:"path"`
		} `json:"payload"`
	}
	if err := json.Unmarshal(raw, &job); err != nil {
		return err
	}
	code, body := a.file(ctx, job.Payload.Path)
	answer, err := json.Marshal(map[string]any{"job": job.ID, "data": map[string]any{"status": code, "body": body}})
	if err != nil {
		return err
	}
	_, _, err = a.call(ctx, http.MethodPost, answer)
	return err
}

// file answers for a page: "run-<test>.html" starts a test, and every page
// shows the report so far.
func (a *app) file(ctx context.Context, path string) (int, []byte) {
	name, found := strings.CutPrefix(strings.TrimSuffix(path, ".html"), "run-")
	switch {
	case found && tests[name] != nil:
		if a.report.start(name) {
			go func() {
				defer a.report.done()
				tests[name](ctx, a.ff, &a.report)
			}()
		}
	case path != "index.html":
		return http.StatusNotFound, nil
	}
	body, err := render(&a.report)
	if err != nil {
		return http.StatusInternalServerError, nil
	}
	return http.StatusOK, body
}

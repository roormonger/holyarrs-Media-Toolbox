//go:build linux

package main

import (
	"bytes"
	"html/template"
	"slices"
	"strings"
)

// HolyArrs shows a plugin page in a frame that may not load a second script
// or style file, so the page is drawn here: a button is a link to
// "run-<test>.html", and the page reloads itself while a test runs.

var buttons = []struct{ Test, Label string }{
	{"system", "GPU check"},
	{"ffmpeg", "Run ffmpeg"},
	{"gpu", "Hardware encode and decode"},
	{"parallel-gpu", "Several at once (GPU)"},
	{"parallel-cpu", "Several at once (CPU)"},
}

type row struct{ Class, Text string }

var pageTemplate = template.Must(template.New("page").Parse(`<!doctype html>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
{{if .Running}}<meta http-equiv="refresh" content="2;url=index.html">{{end}}
<title>Transcode tests</title>
<style>
  body { font: 14px system-ui, sans-serif; margin: 0; padding: 20px; background: #14161a; color: #e8e8e8; }
  a, span.off { display: inline-block; margin: 0 8px 8px 0; padding: 8px 14px; border-radius: 6px; border: 1px solid #555; background: #23262d; color: inherit; text-decoration: none; }
  span.off { opacity: .5; }
  pre { white-space: pre-wrap; background: #0d0f12; padding: 14px; border-radius: 6px; min-height: 12em; }
  .PASS { color: #6fd08c; } .FAIL { color: #ff8080; }
</style>
<h1>Transcode tests</h1>
<p>{{range .Buttons}}{{if $.Running}}<span class="off">{{.Label}}</span>{{else}}<a href="run-{{.Test}}.html">{{.Label}}</a>{{end}}{{end}}</p>
<p>{{.Status}}</p>
<pre>{{range .Rows}}<div class="{{.Class}}">{{.Text}}</div>{{end}}</pre>
`))

// render draws the page around the report.
func render(r *report) ([]byte, error) {
	r.mu.Lock()
	name, running, lines := r.Name, r.Running, slices.Clone(r.Lines)
	r.mu.Unlock()
	status := "Pick a test."
	if name != "" {
		status = name + ": finished"
		if running {
			status = name + ": running..."
		}
	}
	rows := make([]row, len(lines))
	for i, l := range lines {
		class, _, _ := strings.Cut(l, " ")
		rows[i] = row{class, l}
	}
	var out bytes.Buffer
	err := pageTemplate.Execute(&out, map[string]any{"Buttons": buttons, "Running": running, "Status": status, "Rows": rows})
	return out.Bytes(), err
}

package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

func TestRunAFileBySearching(t *testing.T) {
	r := newRig(t, nil)
	root := r.folders["folder 1"]
	episode := filepath.Join(root, "Breaking.Bad", "Season 1", "Breaking.Bad.S01E02.720p.mkv")
	sample(t, episode, "libx264")
	write(t, filepath.Join(root, "Breaking.Bad", "Season 1", "notes.txt"), "x")
	write(t, filepath.Join(root, ".transcode-trash", "Breaking.Bad.S01E02.720p.mkv"), "x")
	page := func(name string) string {
		t.Helper()
		code, body := r.s.file(context.Background(), name)
		if code != 200 {
			t.Fatalf("%s: %d", name, code)
		}
		return string(body)
	}
	find := func(q string) (hits []hit) {
		t.Helper()
		got := page("find/" + base64.RawURLEncoding.EncodeToString([]byte(q)) + ".js")
		var answer struct{ Hits []hit }
		if err := json.Unmarshal([]byte(strings.TrimSuffix(strings.TrimPrefix(got, "window.found("), ")")), &answer); err != nil {
			t.Fatal(err, got)
		}
		return answer.Hits
	}
	if hits := find("breaking bad"); len(hits) != 2 || !hits[0].Dir || hits[0].Name != "Breaking.Bad" || hits[1].Dir {
		// The show's folder and the file that names it; not the season folder.
		t.Errorf("%+v", hits)
	}
	hits := find("Breaking s01e02")
	if len(hits) != 1 || hits[0].Dir || hits[0].Size == "" {
		t.Fatalf("%+v", hits)
	}
	// Narrowed to one kind, before the list is cut to length.
	narrowed := func(kind, q string) []hit {
		t.Helper()
		got := page("find/" + kind + "." + base64.RawURLEncoding.EncodeToString([]byte(q)) + ".js")
		var answer struct{ Hits []hit }
		if err := json.Unmarshal([]byte(strings.TrimSuffix(strings.TrimPrefix(got, "window.found("), ")")), &answer); err != nil {
			t.Fatal(err, got)
		}
		return answer.Hits
	}
	if d, f := narrowed("d", "breaking bad"), narrowed("f", "breaking bad"); len(d) != 1 || !d[0].Dir || len(f) != 1 || f[0].Dir {
		t.Errorf("folders %+v, files %+v", d, f)
	}
	var many []found
	for i := range findShown + 10 {
		many = append(many, found{name: fmt.Sprintf("show %d", i), text: fmt.Sprintf("show %d", i), dir: true})
	}
	many = append(many, found{name: "show file", text: "show file"})
	if got, total := search(many, "show", onlyFiles); len(got) != 1 || total != 1 {
		t.Errorf("files behind %d folders: %d of %d", findShown+10, len(got), total)
	}
	if len(find("notes"))+len(find("nothing here")) != 0 {
		t.Error("found what is not a video")
	}
	if !strings.Contains(page("roots.html"), `id="find"`) {
		t.Fatal("no search box")
	}

	// From a result to a run, and its progress on the Jobs tab.
	follow := func(from, text string) string {
		t.Helper()
		m := regexp.MustCompile(`<a [^>]*href="([^"]+)">` + regexp.QuoteMeta(text)).FindStringSubmatch(from)
		if m == nil {
			t.Fatalf("no link %q in %s", text, from)
		}
		return page(m[1])
	}
	file := page("pick-" + strconv.Itoa(hits[0].ID) + ".html")
	confirm := follow(file, "Replace the original")
	left := follow(confirm, "Start: replace the original")
	m := regexp.MustCompile(`url=(started-[0-9-]+\.html)`).FindStringSubmatch(left)
	if m == nil {
		t.Fatalf("not sent to the run's progress: %s", left)
	}
	run := page(m[1])
	for _, want := range []string{"1 file: 1 queued", `href="jobs.html" class="on"`, "Run another", "Back to jobs"} {
		if !strings.Contains(run, want) {
			t.Errorf("progress page lacks %q: %s", want, run)
		}
	}
	if details := follow(run, "Details"); !strings.Contains(details, "Back to the run") {
		t.Error("details do not lead back to the run")
	}
	if len(r.q.snapshot()) != 1 {
		t.Fatal("reading the pages queued more")
	}
}

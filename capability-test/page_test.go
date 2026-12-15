//go:build linux

package main

import (
	"strings"
	"testing"
)

func TestEveryButtonHasATest(t *testing.T) {
	for _, b := range buttons {
		if tests[b.Test] == nil {
			t.Errorf("no test named %q", b.Test)
		}
	}
}

// While a test runs the page reloads itself and offers no other test.
func TestRenderWhileRunning(t *testing.T) {
	var r report
	r.start("gpu")
	page, err := render(&r)
	if err != nil || !strings.Contains(string(page), `http-equiv="refresh"`) || strings.Contains(string(page), `href="run-`) {
		t.Fatalf("running page (%v): %s", err, page)
	}
	r.done()
	page, _ = render(&r)
	if strings.Contains(string(page), `http-equiv="refresh"`) || !strings.Contains(string(page), `href="run-gpu.html"`) {
		t.Fatalf("finished page: %s", page)
	}
}

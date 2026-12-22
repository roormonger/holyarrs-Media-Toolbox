package main

import (
	"context"
	"strings"
	"testing"
)

// Every page carries the card's timer, set inside HolyArrs' ten minutes.
func TestPagesSayTheyHaveExpired(t *testing.T) {
	if pageLife >= 10*60*1000 || pageLife < 9*60*1000 {
		t.Fatalf("pageLife is %d ms", pageLife)
	}
	r := newRig(t, nil)
	_, body := r.s.file(context.Background(), "index.html")
	for _, want := range []string{"This page has expired", "kept.pageSeen +  580000", "window.expired) return"} {
		if !strings.Contains(string(body), want) {
			t.Errorf("lacks %q", want)
		}
	}
}

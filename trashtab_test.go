package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// The days left have to agree with the day emptyTrash removes the folder on.
func TestDaysLeft(t *testing.T) {
	now := time.Date(2026, 1, 31, 23, 0, 0, 0, time.UTC)
	for day, want := range map[string]string{
		"2026-01-31": "14 days left",
		"2026-01-18": "1 day left",
		"2026-01-17": "deleted after today",
	} {
		if got := daysLeft(day, 14, now); got != want {
			t.Errorf("%s: %q, want %q", day, got, want)
		}
	}
	if got := daysLeft("2026-01-31", 0, now); got != "1 day left" {
		t.Errorf("keeping off: %q", got)
	}
}

func TestTrashHasItsOwnTab(t *testing.T) {
	r := newRig(t, nil)
	ctx := context.Background()
	_, jobs := r.s.jobList(ctx, "", "")
	_, trash := r.s.trashPage("", "")
	if !strings.Contains(string(trash), `<a href="trash.html" class="on" aria-current="page">Trash</a>`) {
		t.Fatal("the Trash tab is not the one shown as current")
	}
	if n := strings.Count(string(jobs), `href="trash.html"`); n != 1 {
		t.Fatalf("Jobs links to the trash %d times; only the tab should", n)
	}
}

// A movie's files open at once, so a way back to a list of them would only
// show the same page.
func TestChooseOtherFilesNeedsAList(t *testing.T) {
	r := newBlocked(t)
	if strings.Contains(r.page(t, "title-2.html"), "Choose other files") {
		t.Error("offered for a movie, where it does nothing")
	}
}

// Two copies of an episode and one of another: the show goes back as it first
// was, and deleting takes only what was asked about.
func TestTrashByShow(t *testing.T) {
	r := newRig(t, nil)
	root := r.folders["folder 1"]
	season := filepath.Join(root, "Show", "Season 1")
	one, two := filepath.Join(season, "E01.mkv"), filepath.Join(season, "E02.mkv")
	put := func(path, text string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o777); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o666); err != nil {
			t.Fatal(err)
		}
	}
	keep := func(day, rel, text, original string) {
		kept := filepath.Join(root, trashDir, day, filepath.FromSlash(rel))
		put(kept, text)
		noteKept(kept, original, "")
	}
	put(one, "third")
	put(two, "new")
	keep("2026-01-01", "Show/Season 1/E01.mkv", "first", one)
	keep("2026-01-02", "Show/Season 1/E01.mkv", "second", one)
	keep("2026-01-02", "Show/Season 1/E02.mkv", "old", two)
	groups := r.s.trashGroups(r.q.trashList())
	if len(groups) != 1 || len(groups[0].all) != 3 || len(groups[0].oldest) != 2 || !groups[0].Back {
		t.Fatalf("not one show of three copies: %+v", groups)
	}
	id := fmt.Sprint(groups[0].ID)
	_, page := r.s.trashAction("trashgroupback", id, "")
	if !strings.Contains(string(page), "Put back 2 files of Show") || bytesOf(t, one) != "third" {
		t.Fatalf("asking changed something, or says the wrong thing: %s", page)
	}
	r.s.file(context.Background(), pressed(t, page, "Put all back"))
	r.s.bulkWait.Wait()
	if got := bytesOf(t, one) + " " + bytesOf(t, two); got != "first old" {
		t.Fatalf("after putting the show back: %q (%v)", got, r.s.bulkState().failed)
	}

	// What was replaced is in the trash now: the second copy of E01 and the two just moved aside.
	groups = r.s.trashGroups(r.q.trashList())
	if len(groups) != 1 || len(groups[0].all) != 3 {
		t.Fatalf("the replaced files are not kept: %+v", groups)
	}
	r.s.trashAction("trashgroupdrop", id, "stale")
	if len(r.q.trashList()) != 3 {
		t.Fatal("deleted for something not seen")
	}
	_, page = r.s.trashAction("trashgroupdrop", id, "")
	r.s.file(context.Background(), pressed(t, page, "Delete for good"))
	if len(r.q.trashList()) != 0 || bytesOf(t, one) != "first" || bytesOf(t, two) != "old" {
		t.Fatal("deleting all left copies, or touched the Library")
	}
}

func TestDeleteNowAsksFirst(t *testing.T) {
	r := newRig(t, nil)
	root := r.folders["folder 1"]
	kept := filepath.Join(root, trashDir, "2026-01-01", "Film.mkv")
	if err := os.MkdirAll(filepath.Dir(kept), 0o777); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(kept, []byte("x"), 0o666); err != nil {
		t.Fatal(err)
	}
	id := fmt.Sprint(r.s.id(kept))
	_, page := r.s.file(context.Background(), "trashdrop-"+id+".html")
	if !strings.Contains(string(page), "no copy at all") || !exists(kept) {
		t.Fatalf("no warning, or deleted without asking: %s", page)
	}
	r.s.file(context.Background(), pressed(t, page, "Delete for good"))
	if exists(kept) {
		t.Fatal("still there")
	}
}

// pressed is the page a button with this text leads to.
func pressed(t *testing.T, page []byte, text string) string {
	t.Helper()
	m := regexp.MustCompile(`href="([^"]+)">` + text + `</a>`).FindSubmatch(page)
	if m == nil {
		t.Fatalf("no %q button: %s", text, page)
	}
	return string(m[1])
}

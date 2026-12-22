package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func putFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func textOf(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestReplaceKeepsOriginal(t *testing.T) {
	root := t.TempDir()
	src, made := filepath.Join(root, "Film", "Film.mkv"), filepath.Join(t.TempDir(), "out.mkv")
	putFile(t, src, "old")
	putFile(t, made, "new")
	now := time.Date(2026, 1, 31, 12, 0, 0, 0, time.Local)

	kept, err := keepOriginal(context.Background(), root, src, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := replaceFile(made, src, src); err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(root, trashDir, "2026-01-31", "Film", "Film.mkv"); kept != want {
		t.Fatalf("kept at %s, want %s", kept, want)
	}
	if textOf(t, src) != "new" || textOf(t, kept) != "old" {
		t.Fatal("the new file is not in place, or the original was changed")
	}

	again, err := keepOriginal(context.Background(), root, src, now)
	if err != nil {
		t.Fatal(err)
	}
	if again == kept || textOf(t, again) != "new" || textOf(t, kept) != "old" {
		t.Fatal("a second replacement on one day overwrote the first")
	}
}

func TestEmptyTrash(t *testing.T) {
	root := t.TempDir()
	now := time.Date(2026, 1, 31, 12, 0, 0, 0, time.Local)
	trash := filepath.Join(root, trashDir)
	old := filepath.Join(trash, "2026-01-16", "a.mkv")
	kept := filepath.Join(trash, "2026-01-17", "b.mkv")
	other := filepath.Join(trash, "mine", "c.mkv")
	for _, p := range []string{old, kept, other} {
		putFile(t, p, "x")
	}
	q := &jobs{set: settings{KeepDays: 14}, folders: map[string]string{"downloads": root}}
	q.emptyTrash(now)
	if exists(old) || !exists(kept) || !exists(other) {
		t.Fatalf("old %v, kept %v, other %v", exists(old), exists(kept), exists(other))
	}
}

package fsutil_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/roormonger/holyarrs-Media-Transcoder/internal/fsutil"
)

func TestStatDoesNotCreate(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "missing")
	d := fsutil.Stat(dir)
	if d.Exists || d.Error == "" {
		t.Fatalf("expected a missing folder: %+v", d)
	}
	if _, err := os.Stat(dir); err == nil {
		t.Fatal("Stat must not create the folder")
	}
}

func TestStatReportsAFolder(t *testing.T) {
	d := fsutil.Stat(t.TempDir())
	if !d.Exists || !d.IsDir || d.Error != "" || d.FreeBytes <= 0 {
		t.Fatalf("unexpected: %+v", d)
	}
}

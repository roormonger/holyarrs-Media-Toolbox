// Package fsutil has small filesystem checks used by the "Check paths" feature.
package fsutil

import "os"

// DirInfo describes a folder as seen by this app.
type DirInfo struct {
	Path      string `json:"path"`
	Exists    bool   `json:"exists"`
	IsDir     bool   `json:"isDir"`
	FreeBytes int64  `json:"freeBytes"`
	Error     string `json:"error,omitempty"`
}

// Stat reports whether path exists and is a folder, without changing anything.
func Stat(path string) DirInfo {
	d := DirInfo{Path: path, FreeBytes: -1}
	st, err := os.Stat(path)
	if err != nil {
		d.Error = friendly(err)
		return d
	}
	d.Exists, d.IsDir = true, st.IsDir()
	if !d.IsDir {
		d.Error = "this is a file, not a folder"
		return d
	}
	if free, err := freeBytes(path); err == nil {
		d.FreeBytes = free
	}
	return d
}

func friendly(err error) string {
	switch {
	case os.IsNotExist(err):
		return "folder not found"
	case os.IsPermission(err):
		return "permission denied"
	}
	return err.Error()
}

package pipeline

import (
	"path/filepath"
	"strings"

	"github.com/roormonger/holyarrs-Media-Transcoder/internal/config"
)

// ForSource is the profile as it applies to one source file: a container that follows the
// source is settled. Only mkv and mp4 are written, so every other kind becomes mkv.
func ForSource(p config.Profile, src string) config.Profile {
	if p.Video.Container != "source" {
		return p
	}
	p.Video.Container = "mkv"
	if e := strings.ToLower(filepath.Ext(src)); e == ".mp4" || e == ".m4v" {
		p.Video.Container = "mp4"
	}
	return p
}

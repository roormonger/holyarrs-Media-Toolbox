package pipeline

// Cover pictures. ffprobe shows a Matroska picture attachment (and an MP4 cover)
// as a video stream. Mapped as it is into Matroska it would become a second
// video track, so there it is taken out to a file and attached again.

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/roormonger/holyarrs-Media-Transcoder/internal/ffmpeg"
)

// Cover is a cover picture the output keeps.
type Cover struct {
	SrcIndex int    `json:"srcIndex"`
	Name     string `json:"name"`
	Mime     string `json:"mime"`
	File     string `json:"-"` // where it was taken out to, for Matroska
}

var coverKinds = map[string]struct{ mime, ext string }{
	"mjpeg": {"image/jpeg", ".jpg"}, "png": {"image/png", ".png"},
	"webp": {"image/webp", ".webp"}, "gif": {"image/gif", ".gif"}, "bmp": {"image/bmp", ".bmp"},
}

// covers are the pictures of info the container can hold, and how many it cannot.
func covers(info *ffmpeg.Info, mp4 bool) (out []Cover, dropped int) {
	for _, s := range info.Streams {
		if s.Type != "video" || !s.CoverArt {
			continue
		}
		kind, ok := coverKinds[s.Codec]
		if !ok || mp4 && s.Codec != "mjpeg" && s.Codec != "png" {
			dropped++
			continue
		}
		name := filepath.Base(s.Filename)
		if s.Filename == "" || strings.HasPrefix(name, ".") {
			name = "cover" + kind.ext
		}
		out = append(out, Cover{SrcIndex: s.Index, Name: name, Mime: firstNonEmpty(s.MimeType, kind.mime)})
	}
	return out, dropped
}

// extractCovers takes the pictures out into dir, for a Matroska output.
func extractCovers(ctx context.Context, tools *ffmpeg.Tools, src, dir string, plan *Plan) (remove func(), err error) {
	var made []string
	remove = func() {
		for _, f := range made {
			_ = os.Remove(f)
		}
	}
	if plan.Video.Container == "mp4" {
		return remove, nil
	}
	for i := range plan.Covers {
		c := &plan.Covers[i]
		c.File = filepath.Join(dir, "cover-"+strconv.Itoa(i)+".bin")
		made = append(made, c.File)
		if err := runCapture(ctx, tools.FFmpeg, "-hide_banner", "-nostdin", "-y", "-v", "error", "-i", src,
			"-map", "0:"+strconv.Itoa(c.SrcIndex), "-c", "copy", "-frames:v", "1", "-f", "image2", "-update", "1", c.File); err != nil {
			return remove, fmt.Errorf("could not take out the cover picture: %w", err)
		}
	}
	return remove, nil
}

// pictures counts the cover pictures and picture attachments of a file.
func pictures(info *ffmpeg.Info) int {
	n := 0
	for _, s := range info.Streams {
		if s.Type == "video" && s.CoverArt || s.Type == "attachment" && strings.HasPrefix(s.MimeType, "image/") {
			n++
		}
	}
	return n
}

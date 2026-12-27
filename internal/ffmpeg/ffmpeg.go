// Package ffmpeg wraps the ffmpeg and ffprobe programs: finding them, checking that
// they (and the GPU) work, and reading what is inside a media file.
package ffmpeg

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

// Tools locates the ffmpeg and ffprobe programs. By default they are found on PATH;
// FFMPEG_PATH and FFPROBE_PATH override that (handy when developing on Windows).
type Tools struct {
	FFmpeg  string
	FFprobe string

	once sync.Once
	caps Caps
}

// FromEnv builds Tools from the environment.
func FromEnv() *Tools {
	t := &Tools{FFmpeg: "ffmpeg", FFprobe: "ffprobe"}
	if v := os.Getenv("FFMPEG_PATH"); v != "" {
		t.FFmpeg = v
	}
	if v := os.Getenv("FFPROBE_PATH"); v != "" {
		t.FFprobe = v
	}
	return t
}

// Command starts ffmpeg or ffprobe. The plugin replaces it to start them
// through the loader it carries.
var Command = func(ctx context.Context, name string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = Env()
	return cmd
}

// Env is the environment ffmpeg gets: the plugin's own without what HolyArrs
// gave it, so its key is not handed to a program that reads strangers' videos.
func Env() []string {
	return slices.DeleteFunc(os.Environ(), func(v string) bool { return strings.HasPrefix(v, "HOLYARRS_") })
}

// run executes a program and returns its stdout. On failure the error carries the last
// lines of stderr, which is where ffmpeg explains itself.
func run(ctx context.Context, name string, args ...string) ([]byte, error) {
	cmd := Command(ctx, name, args...)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		if errors.Is(err, exec.ErrNotFound) || errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("%s was not found", name)
		}
		if ctx.Err() != nil {
			return nil, fmt.Errorf("%s timed out", filepath.Base(name))
		}
		msg := Explain(errb.String())
		if msg == "" {
			msg = err.Error()
		}
		return out.Bytes(), errors.New(msg)
	}
	return out.Bytes(), nil
}

// causeRe matches the lines in which ffmpeg names why the GPU could not be used.
var causeRe = regexp.MustCompile(`(?i)cannot load (nvcuda|libcuda)|no capable devices|driver does not support|CUDA_ERROR|OpenEncodeSessionEx|unsupported device|out of memory`)

// Explain shortens ffmpeg's stderr: the line that names the cause (when there is one),
// followed by the last few lines.
func Explain(stderr string) string {
	tail := lastLines(stderr, 3)
	for _, l := range strings.Split(strings.ReplaceAll(stderr, "\r", ""), "\n") {
		if causeRe.MatchString(l) {
			if i := strings.Index(l, "] "); strings.HasPrefix(l, "[") && i > 0 {
				l = l[i+2:]
			}
			l = strings.TrimSpace(l)
			if strings.Contains(strings.ToLower(l), "cannot load") {
				l += " (the NVIDIA driver is not available to this program)"
			}
			return l + " | " + tail
		}
	}
	return tail
}

func lastLines(s string, n int) string {
	lines := []string{}
	for _, l := range strings.Split(strings.ReplaceAll(s, "\r", ""), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			lines = append(lines, l)
		}
	}
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, " | ")
}

// Caps is what the installed ffmpeg can do, without touching the GPU.
type Caps struct {
	FFmpegVersion  string `json:"ffmpegVersion"`
	FFprobeVersion string `json:"ffprobeVersion"`
	HEVCNvenc      bool   `json:"hevcNvenc"`
	CUDA           bool   `json:"cuda"`
	// Encoders lists the video encoders the profiles can use that this ffmpeg has.
	Encoders []string `json:"encoders"`
	// ToneMap is true when ffmpeg has the zscale and tonemap filters (HDR to SDR).
	ToneMap bool   `json:"toneMap"`
	Error   string `json:"error,omitempty"`
}

// OK reports whether both programs run and ffmpeg lists the NVENC encoder and CUDA decoding.
func (c Caps) OK() bool { return c.Error == "" && c.HEVCNvenc && c.CUDA }

// HasEncoder reports whether ffmpeg has the video encoder.
func (c Caps) HasEncoder(id string) bool {
	for _, e := range c.Encoders {
		if e == id {
			return true
		}
	}
	return false
}

// versionOf pulls "7.1" out of "ffmpeg version 7.1-static https://..." style output.
func versionOf(out string) string {
	first, _, _ := strings.Cut(out, "\n")
	f := strings.Fields(first)
	if len(f) >= 3 && f[1] == "version" {
		return f[2]
	}
	return strings.TrimSpace(first)
}

// Capabilities inspects the installed programs. The answer is cached for the life of
// the process, since the binaries do not change while the app runs.
func (t *Tools) Capabilities() Caps {
	t.once.Do(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		var c Caps
		out, err := run(ctx, t.FFmpeg, "-hide_banner", "-version")
		if err != nil {
			c.Error = "ffmpeg: " + err.Error()
			t.caps = c
			return
		}
		c.FFmpegVersion = versionOf(string(out))
		out, err = run(ctx, t.FFprobe, "-hide_banner", "-version")
		if err != nil {
			c.Error = "ffprobe: " + err.Error()
			t.caps = c
			return
		}
		c.FFprobeVersion = versionOf(string(out))
		if out, err = run(ctx, t.FFmpeg, "-hide_banner", "-encoders"); err == nil {
			c.HEVCNvenc = hasWord(string(out), "hevc_nvenc")
			for _, id := range []string{"hevc_nvenc", "h264_nvenc", "av1_nvenc", "libx265", "libx264", "libsvtav1"} {
				if hasWord(string(out), id) {
					c.Encoders = append(c.Encoders, id)
				}
			}
		}
		if out, err = run(ctx, t.FFmpeg, "-hide_banner", "-hwaccels"); err == nil {
			c.CUDA = hasWord(string(out), "cuda")
		}
		if out, err = run(ctx, t.FFmpeg, "-hide_banner", "-filters"); err == nil {
			c.ToneMap = hasWord(string(out), "zscale") && hasWord(string(out), "tonemap")
		}
		t.caps = c
	})
	return t.caps
}

func hasWord(text, word string) bool {
	for _, l := range strings.Split(text, "\n") {
		for _, f := range strings.Fields(l) {
			if f == word {
				return true
			}
		}
	}
	return false
}

//go:build linux

package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

// report is what the page shows for the test that runs or ran last.
type report struct {
	mu      sync.Mutex
	Name    string   `json:"name"`
	Running bool     `json:"running"`
	Lines   []string `json:"lines"`
}

func (r *report) start(name string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.Running {
		return false
	}
	r.Name, r.Running, r.Lines = name, true, nil
	return true
}

func (r *report) done() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.Running = false
}

func (r *report) say(format string, a ...any) {
	line := fmt.Sprintf(format, a...)
	logLine(r.Name, line) // also in the HolyArrs log, under the plugin's id
	r.mu.Lock()
	defer r.mu.Unlock()
	r.Lines = append(r.Lines, line)
}

// check reports one ffmpeg run as PASS or FAIL with the end of its output.
func (r *report) check(ctx context.Context, f *ffmpeg, what string, args ...string) bool {
	out, took, err := f.run(ctx, append([]string{"-loglevel", "error", "-y"}, args...)...)
	if err != nil {
		r.say("FAIL %s: %v", what, err)
		for _, l := range tail(out, 8) {
			r.say("     %s", l)
		}
		return false
	}
	r.say("PASS %s (%s)", what, took)
	return true
}

func tail(s string, n int) []string {
	l := strings.Split(s, "\n")
	return l[max(0, len(l)-n):]
}

// source is a picture ffmpeg makes itself, so no media is read.
func source(size string, seconds int) []string {
	return []string{"-f", "lavfi", "-i", fmt.Sprintf("testsrc2=size=%s:rate=30:duration=%d", size, seconds)}
}

func encode(in []string, codec string, out ...string) []string {
	a := append([]string{}, in...)
	a = append(a, "-pix_fmt", "yuv420p", "-c:v", codec)
	return append(a, out...)
}

var null = []string{"-f", "null", "-"}

var tests = map[string]func(context.Context, *ffmpeg, *report){
	"system": func(ctx context.Context, f *ffmpeg, r *report) {
		release, _ := os.ReadFile("/proc/sys/kernel/osrelease")
		r.say("kernel %s, %d CPUs", strings.TrimSpace(string(release)), runtime.NumCPU())
		devices, _ := filepath.Glob("/dev/nvidia*")
		dri, _ := filepath.Glob("/dev/dri/*")
		if len(devices)+len(dri) == 0 {
			r.say("FAIL no graphics device is visible")
		}
		for _, d := range append(devices, dri...) {
			info, err := os.Stat(d)
			if err != nil || info.IsDir() {
				continue
			}
			if f, err := os.OpenFile(d, os.O_RDWR, 0); err != nil {
				r.say("FAIL open %s: %v", d, err)
			} else {
				f.Close()
				r.say("PASS open %s", d)
			}
		}
		for _, lib := range []string{"libcuda.so.1", "libnvidia-encode.so.1", "libnvcuvid.so.1"} {
			found := ""
			for _, dir := range []string{"/usr/lib64", "/usr/lib/x86_64-linux-gnu", "/usr/lib"} {
				if p := filepath.Join(dir, lib); found == "" {
					if _, err := os.Stat(p); err == nil {
						found = p
					}
				}
			}
			if found == "" {
				r.say("FAIL %s not found: is the NVIDIA runtime on?", lib)
			} else {
				r.say("PASS %s", found)
			}
		}
		// Says whether this image really has no glibc of its own.
		own := "none"
		for _, p := range []string{"/usr/lib/x86_64-linux-gnu/libc.so.6", "/usr/lib64/libc.so.6", "/usr/lib/libc.so.6"} {
			if _, err := os.Stat(p); err == nil {
				own = p
			}
		}
		r.say("NOTE glibc in the image: %s (the plugin brings its own)", own)
		details(ctx, f, r)
	},
	"ffmpeg": func(ctx context.Context, f *ffmpeg, r *report) {
		out, _, err := f.run(ctx, "-version")
		if err != nil {
			r.say("FAIL start ffmpeg from memory: %v %s", err, out)
			return
		}
		r.say("PASS %s", strings.SplitN(out, "\n", 2)[0])
		r.check(ctx, f, "CPU encode, 10 s of 720p with libx264", append(encode(source("1280x720", 10), "libx264", "-preset", "veryfast"), null...)...)
	},
	"gpu": func(ctx context.Context, f *ffmpeg, r *report) {
		for _, codec := range []string{"h264_nvenc", "hevc_nvenc"} {
			r.check(ctx, f, "encode 10 s of 1080p with "+codec, append(encode(source("1920x1080", 10), codec), null...)...)
		}
		if !r.check(ctx, f, "make a sample to decode", append(encode(source("1920x1080", 10), "libx264", "-preset", "ultrafast"), "sample.mp4")...) {
			return
		}
		defer os.Remove("sample.mp4")
		r.check(ctx, f, "decode on the card and encode on the card",
			append([]string{"-hwaccel", "cuda", "-hwaccel_output_format", "cuda", "-c:v", "h264_cuvid", "-i", "sample.mp4", "-c:v", "hevc_nvenc"}, null...)...)
	},
	"parallel-gpu": func(ctx context.Context, f *ffmpeg, r *report) {
		parallel(ctx, f, r, append(encode(source("1920x1080", 10), "hevc_nvenc"), null...))
	},
	"parallel-cpu": func(ctx context.Context, f *ffmpeg, r *report) {
		parallel(ctx, f, r, append(encode(source("1280x720", 5), "libx264", "-preset", "veryfast"), null...))
	},
}

// parallel runs 1, 2, 4 and 8 of the same encode at once, stopping at the
// first count that does not all finish.
func parallel(ctx context.Context, f *ffmpeg, r *report, args []string) {
	for _, n := range []int{1, 2, 4, 8} {
		var wg sync.WaitGroup
		var mu sync.Mutex
		failed, why := 0, ""
		start := time.Now()
		for range n {
			wg.Go(func() {
				out, _, err := f.run(ctx, append([]string{"-loglevel", "error"}, args...)...)
				if err != nil {
					mu.Lock()
					defer mu.Unlock()
					failed++
					why = strings.Join(tail(out, 4), " | ")
					if why == "" {
						why = err.Error()
					}
				}
			})
		}
		wg.Wait()
		took := time.Since(start).Round(10 * time.Millisecond)
		if failed > 0 {
			r.say("FAIL %d at once: %d did not finish: %s", n, failed, why)
			return
		}
		r.say("PASS %d at once (%s)", n, took)
	}
}

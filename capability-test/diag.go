//go:build linux

package main

import (
	"context"
	"os"
	"strings"
)

// details says what the NVIDIA driver can and cannot reach. A sandboxed
// plugin cannot list /dev, so each device is opened by its name.
func details(ctx context.Context, f *ffmpeg, r *report) {
	for _, d := range []string{"/dev/nvidiactl", "/dev/nvidia0", "/dev/nvidia-uvm", "/dev/nvidia-uvm-tools", "/dev/nvidia-modeset"} {
		file, err := os.OpenFile(d, os.O_RDWR, 0)
		if err != nil {
			r.say("FAIL %v", err)
			continue
		}
		file.Close()
		r.say("PASS open %s", d)
	}
	for _, p := range []string{"/proc/driver/nvidia/version", "/proc/driver/nvidia/params", "/proc/devices", "/proc/modules"} {
		raw, err := os.ReadFile(p)
		if err != nil {
			r.say("FAIL %v", err)
			continue
		}
		r.say("PASS read %s", p)
		for _, l := range strings.Split(string(raw), "\n") {
			if strings.Contains(strings.ToLower(l), "nvidia") {
				r.say("     %s", l)
			}
		}
	}
	// Things the driver may want and the sandbox may hold back. A FAIL here
	// is a lead, not proof that the driver needs it.
	if err := os.WriteFile("/proc/self/comm", []byte("plugin"), 0); err != nil {
		r.say("NOTE %v", err)
	}
	if file, err := os.CreateTemp("/dev/shm", "probe-*"); err != nil {
		r.say("NOTE %v", err)
	} else {
		file.Close()
		os.Remove(file.Name())
	}
	out, _, err := f.run(ctx, "-loglevel", "verbose", "-init_hw_device", "cuda=card",
		"-f", "lavfi", "-i", "nullsrc", "-frames:v", "1", "-f", "null", "-")
	if err == nil {
		r.say("PASS CUDA starts")
		return
	}
	r.say("FAIL CUDA does not start: %v", err)
	for _, l := range strings.Split(out, "\n") {
		if strings.Contains(l, "cu") || strings.Contains(l, "CUDA") || strings.Contains(l, "evice") {
			r.say("     %s", l)
		}
	}
}

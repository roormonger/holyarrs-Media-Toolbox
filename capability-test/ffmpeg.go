//go:build linux

package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	_ "embed"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// The sandbox lets a plugin start no file but its own, so ffmpeg travels
// inside the program and is run from memory.
//
//go:embed ffmpeg.gz
var packed []byte

// glibc travels too, so the image needs no system library: the loader starts
// from memory and reads the libraries from the data folder. The NVIDIA
// driver's own libraries still come from the host, in the system folders.
var (
	//go:embed ld.so
	loader []byte
	//go:embed libs.tar.gz
	libs []byte
)

const systemDirs = "/usr/lib/x86_64-linux-gnu:/usr/lib64:/usr/lib"

type ffmpeg struct {
	file *os.File // held open for as long as ffmpeg may be started
	path string
	ld   string // the carried loader
	dir  string // the carried libraries
}

func loadFFmpeg() (*ffmpeg, error) {
	fd, err := unix.MemfdCreate("ffmpeg", unix.MFD_EXEC)
	if err != nil { // kernels before 6.3 do not know the flag
		fd, err = unix.MemfdCreate("ffmpeg", 0)
	}
	if err != nil {
		return nil, fmt.Errorf("memory file: %w", err)
	}
	f := os.NewFile(uintptr(fd), "ffmpeg")
	z, err := gzip.NewReader(bytes.NewReader(packed))
	if err != nil {
		return nil, err
	}
	if _, err := io.Copy(f, z); err != nil {
		return nil, fmt.Errorf("unpack ffmpeg: %w", err)
	}
	ld, err := memfd("ld", bytes.NewReader(loader))
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(os.Getenv("HOLYARRS_PLUGIN_DATA"), "libs")
	if err := unpackLibs(dir); err != nil {
		return nil, fmt.Errorf("unpack the libraries: %w", err)
	}
	return &ffmpeg{file: f, path: fmt.Sprintf("/proc/self/fd/%d", fd), ld: ld, dir: dir}, nil
}

func memfd(name string, from io.Reader) (string, error) {
	fd, err := unix.MemfdCreate(name, unix.MFD_EXEC)
	if err != nil {
		fd, err = unix.MemfdCreate(name, 0)
	}
	if err != nil {
		return "", fmt.Errorf("memory file: %w", err)
	}
	f := os.NewFile(uintptr(fd), name)
	if _, err := io.Copy(f, from); err != nil {
		return "", err
	}
	held = append(held, f)
	return fmt.Sprintf("/proc/self/fd/%d", fd), nil
}

var held []*os.File

func unpackLibs(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	z, err := gzip.NewReader(bytes.NewReader(libs))
	if err != nil {
		return err
	}
	for t := tar.NewReader(z); ; {
		h, err := t.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		if h.Typeflag != tar.TypeReg {
			continue
		}
		raw, err := io.ReadAll(t)
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(dir, filepath.Base(h.Name)), raw, 0o600); err != nil {
			return err
		}
	}
}

// run starts one ffmpeg and returns what it printed and how long it took.
func (f *ffmpeg) run(ctx context.Context, args ...string) (string, time.Duration, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, f.ld, append([]string{"--library-path", f.dir + ":" + systemDirs, f.path, "-hide_banner", "-nostdin"}, args...)...)
	start := time.Now()
	// Both streams are read through pipes: the sandbox does not let a
	// program open /dev/null for writing.
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), time.Since(start).Round(10 * time.Millisecond), err
}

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

	"golang.org/x/sys/unix"

	"github.com/roormonger/holyarrs-Media-Transcoder/internal/ffmpeg"
)

// The sandbox lets a plugin start no file but its own, so ffmpeg and ffprobe
// travel inside the program and are run from memory. The HolyArrs image has
// no system libraries, so glibc travels too: its loader starts from memory and
// reads the libraries from the data folder. The NVIDIA driver's own libraries
// still come from the host, in the system folders.
var (
	//go:embed ffmpeg.gz
	packedFFmpeg []byte
	//go:embed ffprobe.gz
	packedFFprobe []byte
	//go:embed ld.so
	loader []byte
	//go:embed libs.tar.gz
	packedLibs []byte
)

const systemDirs = "/usr/lib/x86_64-linux-gnu:/usr/lib64:/usr/lib"

// held keeps the memory files open for as long as they may be started.
var held []*os.File

// memory puts a program in a memory file and returns the path to start it.
func memory(name string, from io.Reader) (string, error) {
	fd, err := unix.MemfdCreate(name, unix.MFD_EXEC)
	if err != nil { // kernels before 6.3 do not know the flag
		fd, err = unix.MemfdCreate(name, 0)
	}
	if err != nil {
		return "", fmt.Errorf("memory file: %w", err)
	}
	f := os.NewFile(uintptr(fd), name)
	if _, err := io.Copy(f, from); err != nil {
		return "", fmt.Errorf("unpack %s: %w", name, err)
	}
	held = append(held, f)
	return fmt.Sprintf("/proc/self/fd/%d", fd), nil
}

func unpack(name string, packed []byte) (string, error) {
	z, err := gzip.NewReader(bytes.NewReader(packed))
	if err != nil {
		return "", err
	}
	return memory(name, z)
}

// unpackLibs writes the carried libraries into dir.
func unpackLibs(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	z, err := gzip.NewReader(bytes.NewReader(packedLibs))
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

func loadTools() (*ffmpeg.Tools, error) {
	enc, err := unpack("ffmpeg", packedFFmpeg)
	if err != nil {
		return nil, err
	}
	probe, err := unpack("ffprobe", packedFFprobe)
	if err != nil {
		return nil, err
	}
	ld, err := memory("ld", bytes.NewReader(loader))
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(os.Getenv("HOLYARRS_PLUGIN_DATA"), "libs")
	if err := unpackLibs(dir); err != nil {
		return nil, fmt.Errorf("unpack the libraries: %w", err)
	}
	ffmpeg.Command = func(ctx context.Context, name string, args ...string) *exec.Cmd {
		return exec.CommandContext(ctx, ld, append([]string{"--library-path", dir + ":" + systemDirs, name}, args...)...)
	}
	return &ffmpeg.Tools{FFmpeg: enc, FFprobe: probe}, nil
}

package main

import (
	"archive/tar"
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"

	bundle "github.com/roormonger/holyarrs-ffmpeg-bundle"
	"github.com/ulikunitz/xz"
	"golang.org/x/sys/unix"

	"github.com/roormonger/holyarrs-Media-Transcoder/internal/debpkg"
	"github.com/roormonger/holyarrs-Media-Transcoder/internal/ffmpeg"
)

// The sandbox lets a plugin start no file but its own, so ffmpeg and ffprobe
// travel inside the program and are run from memory. The HolyArrs image has
// no system libraries, so glibc travels too: its loader starts from memory and
// reads the libraries from the data folder. The NVIDIA driver's own libraries
// still come from the host, in the system folders. The files come from their
// own Go module, which keeps them out of this repository.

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

// unpackPrograms puts ffmpeg and ffprobe from the release archive in memory
// files and returns the paths to start them.
func unpackPrograms(archive []byte) (enc, probe string, err error) {
	z, err := xz.NewReader(bufio.NewReader(bytes.NewReader(archive)))
	if err != nil {
		return "", "", err
	}
	for t := tar.NewReader(z); ; {
		h, err := t.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", "", err
		}
		switch h.Name {
		case "ffmpeg":
			enc, err = memory(h.Name, t)
		case "ffprobe":
			probe, err = memory(h.Name, t)
		}
		if err != nil {
			return "", "", err
		}
	}
	if enc == "" || probe == "" {
		return "", "", errors.New("the archive holds no ffmpeg and ffprobe")
	}
	return enc, probe, nil
}

// unpackLibs writes the libraries into dir and returns the loader's path.
func unpackLibs(dir string) (string, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	libs, err := debpkg.Libraries(bundle.Packages, append([]string{bundle.Loader}, bundle.Libraries...))
	if err != nil {
		return "", err
	}
	for _, name := range bundle.Libraries {
		if err := os.WriteFile(filepath.Join(dir, name), libs[name], 0o600); err != nil {
			return "", err
		}
	}
	return memory("ld", bytes.NewReader(libs[bundle.Loader]))
}

func loadTools() (*ffmpeg.Tools, error) {
	if !bundle.Supported {
		return nil, errors.New("this kind of computer is not supported: there is no ffmpeg build for it")
	}
	enc, probe, err := unpackPrograms(bundle.Archive)
	if err != nil {
		return nil, fmt.Errorf("unpack ffmpeg: %w", err)
	}
	dir := filepath.Join(os.Getenv("HOLYARRS_PLUGIN_DATA"), "libs")
	ld, err := unpackLibs(dir)
	if err != nil {
		return nil, fmt.Errorf("unpack the libraries: %w", err)
	}
	ffmpeg.Command = func(ctx context.Context, name string, args ...string) *exec.Cmd {
		return exec.CommandContext(ctx, ld, append([]string{"--library-path", dir + ":" + bundle.SystemDirs, name}, args...)...)
	}
	return &ffmpeg.Tools{FFmpeg: enc, FFprobe: probe}, nil
}

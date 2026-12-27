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
	"path"
	"path/filepath"
	"regexp"

	bundle "github.com/roormonger/holyarrs-ffmpeg-bundle"
	"github.com/ulikunitz/xz"
	"golang.org/x/sys/unix"

	"github.com/roormonger/holyarrs-Media-Toolbox/internal/debpkg"
	"github.com/roormonger/holyarrs-Media-Toolbox/internal/ffmpeg"
)

// The sandbox lets a plugin start no file but its own, so ffmpeg and ffprobe
// travel inside the program and are run from memory. The HolyArrs image has
// no system libraries, so glibc travels too: its loader starts from memory and
// reads the libraries from the data folder. ffmpeg's own libraries are by far
// the largest part, so they go there as well and take no memory from the
// plugin's share. The NVIDIA driver's own libraries still come from the host,
// in the system folders. The files come from their own Go module, which keeps
// them out of this repository.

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

// versioned matches a library's file name; the first group is the name
// programs ask the loader for.
var versioned = regexp.MustCompile(`^(.+\.so\.\d+)(\.\d+)*$`)

// unpackFFmpeg puts ffmpeg and ffprobe from the release archive in memory
// files and writes its libraries into dir. It returns the paths to start the
// two programs.
func unpackFFmpeg(archive []byte, dir string) (enc, probe string, err error) {
	z, err := xz.NewReader(bufio.NewReader(bytes.NewReader(archive)))
	if err != nil {
		return "", "", err
	}
	libs := 0
	for t := tar.NewReader(z); ; {
		h, err := t.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", "", err
		}
		if h.Typeflag != tar.TypeReg { // the other library names are links
			continue
		}
		folder, name := path.Base(path.Dir(h.Name)), path.Base(h.Name)
		switch {
		case folder == "bin" && name == "ffmpeg":
			enc, err = memory(name, t)
		case folder == "bin" && name == "ffprobe":
			probe, err = memory(name, t)
		case folder == "lib" && versioned.MatchString(name):
			libs++
			err = writeFile(filepath.Join(dir, versioned.FindStringSubmatch(name)[1]), t)
		}
		if err != nil {
			return "", "", err
		}
	}
	if enc == "" || probe == "" || libs == 0 {
		return "", "", errors.New("the archive holds no ffmpeg, ffprobe and libraries")
	}
	return enc, probe, nil
}

func writeFile(name string, from io.Reader) error {
	f, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(f, from)
	return errors.Join(err, f.Close())
}

// unpackLibs writes the system libraries into dir and returns the loader's
// path.
func unpackLibs(dir string) (string, error) {
	libs, err := debpkg.Libraries(bundle.Packages, append([]string{bundle.Loader}, bundle.Libraries...))
	if err != nil {
		return "", err
	}
	for _, name := range bundle.Libraries {
		if err := writeFile(filepath.Join(dir, name), bytes.NewReader(libs[name])); err != nil {
			return "", err
		}
	}
	return memory("ld", bytes.NewReader(libs[bundle.Loader]))
}

func loadTools() (*ffmpeg.Tools, error) {
	if !bundle.Supported {
		return nil, errors.New("this kind of computer is not supported: there is no ffmpeg build for it")
	}
	dir := filepath.Join(os.Getenv("HOLYARRS_PLUGIN_DATA"), "libs")
	// Emptied first, so an earlier build's libraries do not stay behind.
	if err := os.RemoveAll(dir); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	enc, probe, err := unpackFFmpeg(bundle.Archive, dir)
	if err != nil {
		return nil, fmt.Errorf("unpack ffmpeg: %w", err)
	}
	ld, err := unpackLibs(dir)
	if err != nil {
		return nil, fmt.Errorf("unpack the libraries: %w", err)
	}
	ffmpeg.Command = func(ctx context.Context, name string, args ...string) *exec.Cmd {
		cmd := exec.CommandContext(ctx, ld, append([]string{"--library-path", dir + ":" + bundle.SystemDirs, name}, args...)...)
		cmd.Env = ffmpeg.Env()
		return cmd
	}
	return &ffmpeg.Tools{FFmpeg: enc, FFprobe: probe}, nil
}

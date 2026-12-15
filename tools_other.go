//go:build !linux

package main

import "github.com/roormonger/holyarrs-Media-Transcoder/internal/ffmpeg"

// Away from Linux the plugin only builds for its tests, which use the
// machine's own ffmpeg.
func loadTools() (*ffmpeg.Tools, error) { return ffmpeg.FromEnv(), nil }

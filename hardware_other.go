//go:build !linux

package main

// The plugin only runs on Linux; elsewhere it is built for development.
func gpuName() string { return "" }

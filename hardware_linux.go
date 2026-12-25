package main

import (
	"fmt"
	"os"
	"strings"
)

// gpuName names the graphics card the plugin can reach, or nothing. Each
// device is opened, not just looked for: the sandbox lets a plugin see a
// device it may not use. NVIDIA goes first, being the one that encodes.
func gpuName() string {
	// /dev/dxg with nvidia-smi is an NVIDIA card under Docker Desktop on Windows.
	if canOpen("/dev/nvidiactl") || canOpen("/dev/dxg") && canOpen("/usr/lib/wsl/lib/nvidia-smi") {
		return "NVIDIA"
	}
	found := ""
	for n := 128; n < 144; n++ {
		if !canOpen(fmt.Sprintf("/dev/dri/renderD%d", n)) {
			continue
		}
		id, _ := os.ReadFile(fmt.Sprintf("/sys/class/drm/renderD%d/device/vendor", n))
		switch strings.TrimSpace(string(id)) {
		case "0x10de":
			return "NVIDIA"
		case "0x1002":
			found = "AMD"
		case "0x8086":
			if found == "" {
				found = "Intel"
			}
		}
	}
	return found
}

func canOpen(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	f.Close()
	return true
}

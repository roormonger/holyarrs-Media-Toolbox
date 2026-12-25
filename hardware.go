package main

import (
	"runtime"
	"strings"
	"sync"

	"github.com/klauspost/cpuid/v2"
)

// hardware is what the dashboard says the plugin runs on.
type hardware struct{ CPU, GPU string }

// Looked up once: a change of card or of the plugin's access restarts it.
var detected = sync.OnceValue(func() hardware {
	gpu := gpuName()
	if gpu == "" {
		gpu = "None"
	}
	return hardware{CPU: cpuName(), GPU: gpu}
})

// brand is the style a maker's name is coloured by; the rest keep the text's.
func brand(name string) string {
	switch name {
	case "Intel", "AMD", "NVIDIA", "None":
		return strings.ToLower(name)
	}
	return ""
}

// cpuName asks the processor itself, since the sandbox may hide /proc.
func cpuName() string {
	switch {
	case cpuid.CPU.VendorID == cpuid.Intel:
		return "Intel"
	case cpuid.CPU.VendorID == cpuid.AMD:
		return "AMD"
	case runtime.GOARCH == "arm64" || runtime.GOARCH == "arm":
		return "ARM"
	}
	return "Unknown"
}

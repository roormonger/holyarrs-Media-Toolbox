package main

import (
	"strconv"
	"strings"
)

// settings are the choices on HolyArrs' settings page, which are about the
// plugin as a whole. Encoding choices are in the profiles. Saving there
// restarts the plugin, so these are read once.
type settings struct {
	HoldOnFailure bool
	AtOnce        int
	KeepJobs      int
	LogSteps      bool
}

// readSettings reads HOLYARRS_PLUGIN_SETTING_<KEY>. A missing or unusable
// value falls back to its default.
func readSettings(env func(string) string) settings {
	get := func(key string) string {
		return strings.TrimSpace(env("HOLYARRS_PLUGIN_SETTING_" + strings.ToUpper(key)))
	}
	number := func(key string, fallback, low, high int) int {
		n, err := strconv.ParseFloat(get(key), 64)
		if err != nil {
			return fallback
		}
		return min(max(int(n), low), high)
	}
	return settings{
		HoldOnFailure: get("on_failure") == "hold for review",
		AtOnce:        number("at_once", 1, 1, 8),
		KeepJobs:      number("keep_jobs", keptJobs, 10, 1000),
		LogSteps:      get("log_steps") == "true",
	}
}

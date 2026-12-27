package ffmpeg

import (
	"context"
	"slices"
	"testing"
)

func TestFFmpegIsNotGivenTheKey(t *testing.T) {
	t.Setenv("HOLYARRS_PLUGIN_TOKEN", "secret")
	t.Setenv("KEPT", "yes")
	env := Command(context.Background(), "ffmpeg").Env
	if slices.Contains(env, "HOLYARRS_PLUGIN_TOKEN=secret") || !slices.Contains(env, "KEPT=yes") {
		t.Errorf("%v", env)
	}
}

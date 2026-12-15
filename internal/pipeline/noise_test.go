package pipeline

import (
	"strings"
	"testing"
)

func TestTimestampNoiseIsDroppedWithItsRepeats(t *testing.T) {
	noise := "[null @ 0x1] Application provided invalid, non monotonically increasing dts to muxer in stream 1: 5 >= 5\n"
	repeat := "    Last message repeated 1 times\n"
	if got := strings.TrimSpace(dropMuxerTimestampNoise(noise + repeat + noise + repeat)); got != "" {
		t.Fatalf("only noise: %q", got)
	}
	// a real error stays, with its repeats, also when it comes after the noise
	bad := "[h264 @ 0x2] error while decoding MB 1 2\n"
	got := strings.TrimSpace(dropMuxerTimestampNoise(noise + repeat + bad + repeat))
	if want := strings.TrimSpace(bad + repeat); got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

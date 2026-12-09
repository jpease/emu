package driver

import (
	"testing"
)

func TestSessionStartFailed(t *testing.T) {
	for rc, want := range map[int]bool{
		0: false, 1: false, 2: false, 75: false, 124: false, 126: false, 130: false, 137: false, 255: false,
		125: true, 127: true,
	} {
		if got := SessionStartFailed(rc); got != want {
			t.Errorf("sessionStartFailed(%d) = %v, want %v", rc, got, want)
		}
	}
}

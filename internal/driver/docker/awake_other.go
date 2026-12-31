//go:build !linux

package docker

import "time"

// readAwake is only for a Linux host, the one that runs sessions in its own Docker engine: there is none here, so a
// deadline is the time of day alone.
func readAwake() (boot string, up time.Duration, ok bool) { return "", 0, false }

package imageext

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

var (
	pinName  = regexp.MustCompile(`^[A-Z][A-Z0-9_]*$`)
	pinValue = regexp.MustCompile(`^[A-Za-z0-9._:/@+-]{1,256}$`)
)

// platformArgs are the build arguments BuildKit sets itself.
var platformArgs = []string{"TARGETPLATFORM", "TARGETOS", "TARGETARCH", "TARGETVARIANT",
	"BUILDPLATFORM", "BUILDOS", "BUILDARCH", "BUILDVARIANT"}

// ParsePins reads a pins record: NAME=VALUE lines, blank lines and # comments (also after a value). NAME is upper
// case; VALUE has no spaces or quotes (a version, a sha256, an image reference). name is used in errors.
func ParsePins(name, text string) ([]Pin, error) {
	var pins []Pin
	var errs []error
	for i, raw := range strings.Split(text, "\n") {
		line := pinLine(raw)
		if line == "" {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		switch {
		case !ok || !pinName.MatchString(k) || !pinValue.MatchString(v):
			errs = append(errs, fmt.Errorf("%s:%d: want NAME=VALUE (NAME of A-Z, 0-9 and _; VALUE without spaces or quotes), got %q", name, i+1, line))
		case k == BaseArg || slices.Contains(platformArgs, k):
			errs = append(errs, fmt.Errorf("%s:%d: %s is set by emu build or BuildKit, not by a pin", name, i+1, k))
		case slices.ContainsFunc(pins, func(p Pin) bool { return p.Name == k }):
			errs = append(errs, fmt.Errorf("%s:%d: %s is pinned twice", name, i+1, k))
		default:
			pins = append(pins, Pin{Name: k, Value: v})
		}
	}
	return pins, errors.Join(errs...)
}

// pinLine is raw without its comment and surrounding space; a line holding anything else after the value is kept
// whole, so it fails the value check.
func pinLine(raw string) string {
	f := strings.Fields(raw)
	switch {
	case len(f) == 0 || strings.HasPrefix(f[0], "#"):
		return ""
	case len(f) > 1 && strings.HasPrefix(f[1], "#"):
		return f[0]
	}
	return strings.TrimSpace(raw)
}

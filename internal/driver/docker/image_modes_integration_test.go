//go:build integration

package docker

import (
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/config"
)

// imageFiles lists the files of the image that match the find expression, as "<octal mode> <path>", from a throwaway
// container that only runs find (no network; as root with only DAC_READ_SEARCH, so root-only and agent-only
// directories are read rather than failing find). Mounted filesystems (/proc, /dev, /sys) are not entered.
func imageFiles(t *testing.T, expr ...string) []string {
	t.Helper()
	needDocker(t)
	image := config.EnvOr("EMU_IMAGE", "emu:latest")
	args := append([]string{"run", "--rm", "--network", "none", "--cap-drop", "ALL", "--cap-add", "DAC_READ_SEARCH",
		"--user", "0", "--entrypoint", "find", image, "/", "-xdev"}, expr...)
	args = append(args, "-printf", `%m %p\0`)
	out, err := exec.Command("docker", args...).Output()
	if err != nil {
		t.Fatalf("docker %s: %v", strings.Join(args, " "), err)
	}
	var files []string
	for f := range strings.SplitSeq(string(out), "\x00") {
		if f != "" {
			files = append(files, f)
		}
	}
	return files
}

// Nothing in the image may be writable by group or other except a sticky directory (/tmp): with --read-only the root
// is immutable for a session, but a writable toolchain file is one `--read-only` away from being replaceable by uid
// 1000, and docs/reference/session-contents.md says the toolchain stays read-only. The rust image ships its toolchain world-writable;
// image/Dockerfile's rust stage takes that off.
func TestImageHasNoWorldWritableFiles(t *testing.T) {
	files := imageFiles(t, "!", "-type", "l", "-perm", "-0002", "!", "(", "-type", "d", "-perm", "-1000", ")")
	if len(files) > 0 {
		t.Errorf("%d world-writable files outside sticky directories (rebuild the image: emu build refresh); first %d:\n%s",
			len(files), min(len(files), 20), strings.Join(files[:min(len(files), 20)], "\n"))
	}
}

// knownSetid are the setuid and setgid files of the Debian trixie base and its packages that the image installs.
// Sessions run with no capabilities and no-new-privileges, so none can act; a new entry here is a review, not a
// formality: a build that adds a setuid file (a package, an extension) must be looked at.
var knownSetid = []string{
	"/usr/bin/chage", "/usr/bin/expiry", "/usr/bin/ssh-agent", "/usr/sbin/unix_chkpwd",
	"/usr/lib/dbus-1.0/dbus-daemon-launch-helper", "/usr/bin/chfn", "/usr/bin/chsh", "/usr/bin/gpasswd",
	"/usr/bin/mount", "/usr/bin/newgrp", "/usr/bin/passwd", "/usr/bin/su", "/usr/bin/umount",
	"/usr/lib/openssh/ssh-keysign",
}

func TestImageSetuidBinariesAreKnown(t *testing.T) {
	for _, f := range imageFiles(t, "-type", "f", "(", "-perm", "-4000", "-o", "-perm", "-2000", ")") {
		mode, path, _ := strings.Cut(f, " ")
		if !slices.Contains(knownSetid, path) {
			t.Errorf("unexpected setuid or setgid file %s (mode %s); review it, then add it to knownSetid", path, mode)
		}
	}
}

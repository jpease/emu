// Package vm is the macOS VM backend (docs/design/vm-driver.md, section 4): the root-owned pf helper vm-pf, the
// sudoers rule that runs it and `emu vm install|uninstall|doctor` (host.go, command.go), the golden image (`emu vm
// golden create|provision`, golden*.go), and the driver (driver*.go, session*.go, store.go, recover.go), which
// emu.Drivers puts in Registry.MacOS for Apple-platform repos.
package vm

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
)

// The installed layout.
const (
	helperDir   = "/usr/local/libexec/emu-vm"
	helperPath  = helperDir + "/vm-pf"
	sudoersPath = "/etc/sudoers.d/emu-vm"
)

// pfTokenPath is where vm-pf keeps its pf enable reference while its rules are loaded (vm-pf's TOKEN). It is root's,
// mode 0600, in /var/run, which anyone may search: an unprivileged stat tells whether `up` ran and `down` has not.
const pfTokenPath = "/var/run/emu-vm-pf.token"

// The shipped copies, relative to the materialized assets (config.Config.Root).
const (
	shippedDir    = "vm/host"
	helperName    = "vm-pf"
	installScript = "install.sh"
)

// pfVerbs are vm-pf's only arguments. The sudoers rule grants each as a full command line and nothing else.
var pfVerbs = [...]string{"up", "down", "check", "neighbours"}

// grantedCommands are the command lines the sudoers rule names, in its order.
func grantedCommands() []string {
	out := make([]string, len(pfVerbs))
	for i, v := range pfVerbs {
		out[i] = helperPath + " " + v
	}
	return out
}

// ownerName is a macOS short name that sudoers reads as a plain user name: no quoting, '#' (uid), '%' (group),
// '+' (netgroup), whitespace or ',' that would change the rule.
var ownerName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.-]*$`)

// sudoersRule is /etc/sudoers.d/emu-vm for owner: NOPASSWD for exactly the pfVerbs command lines as root, with no
// wildcard, tag or Defaults line.
func sudoersRule(owner string) (string, error) {
	if !ownerName.MatchString(owner) || owner == "ALL" || owner == "root" {
		return "", fmt.Errorf("cannot write a sudoers rule for user %q", owner)
	}
	return "# Written by emu vm install: the vm-pf commands this user may run as root without a password.\n" +
		owner + " ALL=(root) NOPASSWD: " + strings.Join(grantedCommands(), ", ") + "\n", nil
}

// grant is one command a `sudo -l` listing allows without a password, with whether it may set environment variables.
type grant struct {
	cmd    string
	setenv bool
}

// sudoList is what doctor reads from `sudo -n -l`: the commands allowed without a password and the command-specific
// Defaults lines.
type sudoList struct {
	nopasswd []grant
	defaults []string
}

// parseSudoList reads `sudo -l` output. An entry ("    (root) NOPASSWD: /a, /b") may wrap onto indented continuation
// lines; tags (NOPASSWD:, SETENV: ...) apply to the command they precede and to the rest of the entry.
func parseSudoList(out string) sudoList {
	var l sudoList
	var entries []string
	section := ""
	for _, line := range strings.Split(out, "\n") {
		trimmed := strings.TrimSpace(line)
		switch {
		case trimmed == "":
		case !strings.HasPrefix(line, " ") && !strings.HasPrefix(line, "\t"):
			section = ""
			if strings.Contains(line, "may run the following commands") {
				section = "commands"
			} else if strings.HasPrefix(line, "Runas and Command-specific defaults") {
				section = "defaults"
			}
		case section == "defaults":
			l.defaults = append(l.defaults, trimmed)
		case section == "commands" && (strings.HasPrefix(trimmed, "(") || len(entries) == 0):
			entries = append(entries, trimmed)
		case section == "commands":
			entries[len(entries)-1] += " " + trimmed
		}
	}
	for _, e := range entries {
		l.nopasswd = append(l.nopasswd, entryGrants(e)...)
	}
	return l
}

// tag matches one leading sudoers tag such as "NOPASSWD:".
var tag = regexp.MustCompile(`^([A-Z_]+):\s*`)

// entryGrants are the commands of one entry that need no password.
func entryGrants(entry string) []grant {
	if strings.HasPrefix(entry, "(") {
		if i := strings.Index(entry, ")"); i >= 0 {
			entry = entry[i+1:]
		}
	}
	var out []grant
	nopasswd, setenv := false, false
	for _, item := range strings.Split(entry, ",") {
		item = strings.TrimSpace(item)
		for m := tag.FindStringSubmatch(item); m != nil; m = tag.FindStringSubmatch(item) {
			switch m[1] {
			case "NOPASSWD":
				nopasswd = true
			case "PASSWD":
				nopasswd = false
			case "SETENV":
				setenv = true
			case "NOSETENV":
				setenv = false
			}
			item = item[len(m[0]):]
		}
		if nopasswd && item != "" {
			out = append(out, grant{cmd: item, setenv: setenv})
		}
	}
	return out
}

// grantProblems compares the listing with sudoersRule: the passwordless commands under helperDir must be exactly the
// four vm-pf command lines, none may set environment variables, and no command-specific Defaults may name them.
func grantProblems(l sudoList) []string {
	var out, got []string
	for _, g := range l.nopasswd {
		if !strings.HasPrefix(g.cmd, helperDir+"/") {
			continue
		}
		got = append(got, g.cmd)
		if g.setenv {
			out = append(out, "sudo lets "+g.cmd+" set environment variables (SETENV)")
		}
	}
	for _, d := range l.defaults {
		if strings.Contains(d, helperDir+"/") {
			out = append(out, "a sudo Defaults line names vm-pf: "+d)
		}
	}
	for _, want := range grantedCommands() {
		if !slices.Contains(got, want) {
			out = append(out, "sudo does not allow without a password: "+want)
		}
	}
	for _, g := range got {
		if !slices.Contains(grantedCommands(), g) {
			out = append(out, "sudo allows more than the vm-pf commands without a password: "+g)
		}
	}
	return out
}

// pfVerdict reads the exit status of `sudo -n vm-pf check`: 0 rules loaded, 3 nothing loaded (no macOS VM of emu's runs).
func pfVerdict(rc int, out string) (string, error) {
	switch rc {
	case 0:
		return "vm-pf rules: loaded (an emu VM is running)", nil
	case 3:
		return "vm-pf rules: not loaded (no macOS VM of emu's is running)", nil
	}
	return "", fmt.Errorf("sudo -n %s check exited %d:\n%s", helperPath, rc, strings.TrimRight(out, "\n"))
}

// entitled reports whether `codesign -d --entitlements - --xml` output grants com.apple.security.virtualization.
func entitled(plist []byte) bool {
	return strings.Contains(strings.Join(strings.Fields(string(plist)), ""),
		"<key>com.apple.security.virtualization</key><true/>")
}

// owner is what doctor needs of a path: its owner and mode, the final symlink not followed.
type owner struct {
	uid  uint32
	mode fs.FileMode
}

type lstatFunc func(string) (owner, error)

func lstatOwner(path string) (owner, error) {
	fi, err := os.Lstat(path)
	if err != nil {
		return owner{}, err
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return owner{}, fmt.Errorf("%s: no owner information", path)
	}
	return owner{uid: st.Uid, mode: fi.Mode()}, nil
}

// rootFileProblems checks that path is a regular file owned by root with exactly perm and no setuid, setgid or sticky
// bit. With dirs, every directory above it must also be a root-owned directory that neither group nor others can
// write, so only root can replace what sudo runs.
func rootFileProblems(path string, perm fs.FileMode, dirs bool, lstat lstatFunc) []string {
	o, err := lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return []string{path + ": not installed"}
	}
	var out []string
	switch {
	case err != nil:
		out = append(out, path+": "+err.Error())
	case !o.mode.IsRegular():
		out = append(out, path+": not a regular file")
	case o.uid != 0:
		out = append(out, fmt.Sprintf("%s: owned by uid %d, not root", path, o.uid))
	case o.mode.Perm() != perm || o.mode&(fs.ModeSetuid|fs.ModeSetgid|fs.ModeSticky) != 0:
		out = append(out, fmt.Sprintf("%s: mode %v, want %v", path, o.mode, perm))
	}
	if !dirs {
		return out
	}
	for d := filepath.Dir(path); ; d = filepath.Dir(d) {
		o, err := lstat(d)
		switch {
		case err != nil:
			out = append(out, d+": "+err.Error())
		case !o.mode.IsDir():
			out = append(out, d+": not a directory")
		case o.uid != 0:
			out = append(out, fmt.Sprintf("%s: owned by uid %d, not root", d, o.uid))
		case o.mode.Perm()&0o022 != 0:
			out = append(out, fmt.Sprintf("%s: mode %v, writable by group or others", d, o.mode))
		}
		if d == filepath.Dir(d) {
			return out
		}
	}
}

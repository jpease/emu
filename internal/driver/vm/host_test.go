package vm

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	shipped "github.com/jpease/emu"
)

const wantRule = "# Written by emu vm install: the vm-pf commands this user may run as root without a password.\n" +
	"jp ALL=(root) NOPASSWD: /usr/local/libexec/emu-vm/vm-pf up, /usr/local/libexec/emu-vm/vm-pf down, " +
	"/usr/local/libexec/emu-vm/vm-pf check, /usr/local/libexec/emu-vm/vm-pf neighbours, /usr/local/libexec/emu-vm/vm-pf proxy\n"

func TestSudoersRule(t *testing.T) {
	tests := []struct {
		owner string
		want  string
		ok    bool
	}{
		{"jp", wantRule, true},
		{"first.last", strings.ReplaceAll(wantRule, "\njp ", "\nfirst.last "), true},
		{"_svc-1", strings.ReplaceAll(wantRule, "\njp ", "\n_svc-1 "), true},
		{"", "", false},
		{"root", "", false},
		{"ALL", "", false},
		{"#501", "", false},
		{"%admin", "", false},
		{"+net", "", false},
		{"1jp", "", false},
		{"-jp", "", false},
		{"jp ALL=(ALL) NOPASSWD: ALL\njp", "", false},
		{"jp,root", "", false},
		{"j p", "", false},
		{`j"p`, "", false},
	}
	for _, tc := range tests {
		got, err := sudoersRule(tc.owner)
		if (err == nil) != tc.ok || got != tc.want {
			t.Errorf("sudoersRule(%q) = %q, %v; want %q (ok %v)", tc.owner, got, err, tc.want, tc.ok)
		}
	}
}

// visudo checks a file without root; the install script runs the same check before it places the rule.
func TestSudoersRuleParses(t *testing.T) {
	visudo, err := exec.LookPath("visudo")
	if err != nil {
		t.Skip("no visudo")
	}
	p := filepath.Join(t.TempDir(), "emu-vm")
	if err := os.WriteFile(p, []byte(wantRule), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(visudo, "-cf", p).CombinedOutput(); err != nil {
		t.Errorf("visudo -cf: %v\n%s", err, out)
	}
}

// listing is `sudo -n -l` output with the vm-pf rule and the macOS route's rules installed.
const listing = `Matching Defaults entries for jp on host:
    env_reset, env_keep+=BLOCKSIZE, env_keep+="COLORFGBG COLORTERM"

Runas and Command-specific defaults for jp:
    Defaults>agent use_pty

User jp may run the following commands on host:
    (ALL) ALL
    (root) NOPASSWD: /usr/local/bin/backup-a, /usr/local/bin/backup-b
    (root) NOPASSWD: /usr/local/libexec/emu-vm/vm-pf up, /usr/local/libexec/emu-vm/vm-pf down,
        /usr/local/libexec/emu-vm/vm-pf check
`

func TestParseSudoList(t *testing.T) {
	got := parseSudoList(listing)
	want := sudoList{
		nopasswd: []grant{
			{cmd: "/usr/local/bin/backup-a"}, {cmd: "/usr/local/bin/backup-b"},
			{cmd: helperPath + " up"}, {cmd: helperPath + " down"}, {cmd: helperPath + " check"},
		},
		defaults: []string{"Defaults>agent use_pty"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("parseSudoList = %+v\nwant %+v", got, want)
	}
}

func TestEntryGrants(t *testing.T) {
	tests := []struct {
		entry string
		want  []grant
	}{
		{"(ALL) ALL", nil},
		{"(root) NOPASSWD: /a, /b x", []grant{{cmd: "/a"}, {cmd: "/b x"}}},
		{"(root) /a, NOPASSWD: /b, PASSWD: /c", []grant{{cmd: "/b"}}},
		{"(root) NOPASSWD: SETENV: /a, /b", []grant{{cmd: "/a", setenv: true}, {cmd: "/b", setenv: true}}},
		{"(root) SETENV: NOPASSWD: /a, NOSETENV: /b", []grant{{cmd: "/a", setenv: true}, {cmd: "/b"}}},
		{"(root) NOPASSWD: ALL", []grant{{cmd: "ALL"}}},
	}
	for _, tc := range tests {
		if got := entryGrants(tc.entry); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("entryGrants(%q) = %+v, want %+v", tc.entry, got, tc.want)
		}
	}
}

func TestGrantProblems(t *testing.T) {
	exact := []grant{{cmd: helperPath + " up"}, {cmd: helperPath + " down"}, {cmd: helperPath + " check"},
		{cmd: helperPath + " neighbours"}, {cmd: helperPath + " proxy"}}
	tests := []struct {
		name string
		list sudoList
		want []string
	}{
		{"exact", sudoList{nopasswd: exact}, nil},
		{"other rules are not ours to judge", sudoList{nopasswd: append([]grant{{cmd: "/usr/local/bin/backup-a"},
			{cmd: "ALL"}}, exact...)}, nil},
		{"missing", sudoList{nopasswd: exact[:3]}, []string{"sudo does not allow without a password: " + helperPath + " neighbours",
			"sudo does not allow without a password: " + helperPath + " proxy"}},
		{"none", sudoList{}, []string{
			"sudo does not allow without a password: " + helperPath + " up",
			"sudo does not allow without a password: " + helperPath + " down",
			"sudo does not allow without a password: " + helperPath + " check",
			"sudo does not allow without a password: " + helperPath + " neighbours",
			"sudo does not allow without a password: " + helperPath + " proxy",
		}},
		{"any arguments", sudoList{nopasswd: append(slices.Clone(exact), grant{cmd: helperPath})},
			[]string{"sudo allows more than the vm-pf commands without a password: " + helperPath}},
		{"wildcard", sudoList{nopasswd: append(slices.Clone(exact), grant{cmd: helperPath + " *"})},
			[]string{"sudo allows more than the vm-pf commands without a password: " + helperPath + " *"}},
		{"another file in the directory", sudoList{nopasswd: append(slices.Clone(exact), grant{cmd: helperDir + "/sh"})},
			[]string{"sudo allows more than the vm-pf commands without a password: " + helperDir + "/sh"}},
		{"setenv", sudoList{nopasswd: []grant{{cmd: helperPath + " up", setenv: true}, exact[1], exact[2], exact[3], exact[4]}},
			[]string{"sudo lets " + helperPath + " up set environment variables (SETENV)"}},
		{"command defaults", sudoList{nopasswd: exact, defaults: []string{"Defaults!" + helperPath + " up env_keep+=PATH"}},
			[]string{"a sudo Defaults line names vm-pf: Defaults!" + helperPath + " up env_keep+=PATH"}},
	}
	for _, tc := range tests {
		if got := grantProblems(tc.list); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: grantProblems = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestPfVerdict(t *testing.T) {
	for _, tc := range []struct {
		rc   int
		want string
		ok   bool
	}{
		{0, "vm-pf rules: loaded (an emu VM is running)", true},
		{3, "vm-pf rules: not loaded (no emu VM is running)", true},
		{1, "", false}, // sudo refused (a password is required) or vm-pf died
		{2, "", false},
		{4, "", false},
	} {
		got, err := pfVerdict(tc.rc, "state: bad\n")
		if got != tc.want || (err == nil) != tc.ok {
			t.Errorf("pfVerdict(%d) = %q, %v; want %q (ok %v)", tc.rc, got, err, tc.want, tc.ok)
		}
		if err != nil && !strings.Contains(err.Error(), "state: bad") {
			t.Errorf("pfVerdict(%d) error %q lacks the helper's output", tc.rc, err)
		}
	}
}

func TestEntitled(t *testing.T) {
	for _, tc := range []struct {
		plist string
		want  bool
	}{
		{`<?xml version="1.0" encoding="UTF-8"?><!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" ` +
			`"https://www.apple.com/DTDs/PropertyList-1.0.dtd"><plist version="1.0"><dict>` +
			`<key>com.apple.security.virtualization</key><true/></dict></plist>`, true},
		{"<plist><dict>\n\t<key>com.apple.security.virtualization</key>\n\t<true/>\n</dict></plist>", true},
		{"<plist><dict><key>com.apple.security.virtualization</key><false/></dict></plist>", false},
		{"<plist><dict><key>com.apple.security.hypervisor</key><true/></dict></plist>", false},
		{"", false},
	} {
		if got := entitled([]byte(tc.plist)); got != tc.want {
			t.Errorf("entitled(%q) = %v, want %v", tc.plist, got, tc.want)
		}
	}
}

func TestRootFileProblems(t *testing.T) {
	const reg, dir = fs.FileMode(0), fs.ModeDir
	gone := owner{uid: ^uint32(0)} // an override that removes the path
	tree := func(over map[string]owner) lstatFunc {
		base := map[string]owner{
			"/":                  {0, dir | 0o755},
			"/usr":               {0, dir | 0o755},
			"/usr/local":         {0, dir | 0o755},
			"/usr/local/libexec": {0, dir | 0o755},
			helperDir:            {0, dir | 0o755},
			helperPath:           {0, reg | 0o755},
		}
		for k, v := range over {
			base[k] = v
			if v == gone {
				delete(base, k)
			}
		}
		return func(p string) (owner, error) {
			o, ok := base[p]
			if !ok {
				return owner{}, &fs.PathError{Op: "lstat", Path: p, Err: fs.ErrNotExist}
			}
			return o, nil
		}
	}
	tests := []struct {
		name string
		over map[string]owner
		want []string
	}{
		{"installed", nil, nil},
		{"missing", map[string]owner{helperPath: gone}, []string{helperPath + ": not installed"}},
		{"owned by the user", map[string]owner{helperPath: {501, reg | 0o755}},
			[]string{helperPath + ": owned by uid 501, not root"}},
		{"group writable", map[string]owner{helperPath: {0, reg | 0o775}},
			[]string{helperPath + ": mode -rwxrwxr-x, want -rwxr-xr-x"}},
		{"setuid", map[string]owner{helperPath: {0, reg | fs.ModeSetuid | 0o755}},
			[]string{helperPath + ": mode urwxr-xr-x, want -rwxr-xr-x"}},
		{"symlink", map[string]owner{helperPath: {0, fs.ModeSymlink | 0o755}}, []string{helperPath + ": not a regular file"}},
		{"user-owned parent", map[string]owner{"/usr/local/libexec": {501, dir | 0o755}},
			[]string{"/usr/local/libexec: owned by uid 501, not root"}},
		{"writable parent", map[string]owner{"/usr/local": {0, dir | 0o777}},
			[]string{"/usr/local: mode drwxrwxrwx, writable by group or others"}},
		{"symlinked parent", map[string]owner{helperDir: {0, fs.ModeSymlink | 0o755}}, []string{helperDir + ": not a directory"}},
	}
	for _, tc := range tests {
		lstat := tree(tc.over)
		if got := rootFileProblems(helperPath, 0o755, true, lstat); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: rootFileProblems = %q, want %q", tc.name, got, tc.want)
		}
	}
	// Without dirs only the file is checked: /etc is a symlink on macOS, and sudo checks its own files.
	sudoers := func(p string) (owner, error) {
		if p == sudoersPath {
			return owner{0, reg | 0o440}, nil
		}
		return owner{501, fs.ModeSymlink | 0o777}, nil
	}
	if got := rootFileProblems(sudoersPath, 0o440, false, sudoers); got != nil {
		t.Errorf("sudoers file: %q", got)
	}
}

// The helper and its installer ship in the binary, and the installer's paths are the ones doctor checks.
func TestShippedHostFiles(t *testing.T) {
	helper, err := fs.ReadFile(shipped.Assets, shippedDir+"/"+helperName)
	if err != nil {
		t.Fatal(err)
	}
	install, err := fs.ReadFile(shipped.Assets, shippedDir+"/"+installScript)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"#!/bin/bash\n", helperPath, "usage: vm-pf up|down|check", "\nTOKEN=" + pfTokenPath + "\n"} {
		if !strings.Contains(string(helper), want) {
			t.Errorf("vm-pf lacks %q", want)
		}
	}
	for _, want := range []string{"#!/bin/bash\n", "\nDIR=" + helperDir + "\n", "\nHELPER=\"$DIR/" + helperName + "\"\n",
		"\nSUDOERS=" + sudoersPath + "\n"} {
		if !strings.Contains(string(install), want) {
			t.Errorf("install.sh lacks %q", want)
		}
	}
}

func TestLstatOwner(t *testing.T) {
	p := filepath.Join(t.TempDir(), "f")
	if err := os.WriteFile(p, nil, 0o640); err != nil {
		t.Fatal(err)
	}
	o, err := lstatOwner(p)
	if err != nil || o.uid != uint32(os.Getuid()) || o.mode != 0o640 {
		t.Errorf("lstatOwner = %+v, %v; want uid %d mode 0640", o, err, os.Getuid())
	}
	if _, err := lstatOwner(p + ".absent"); !os.IsNotExist(err) {
		t.Errorf("absent: %v; want not-exist", err)
	}
}

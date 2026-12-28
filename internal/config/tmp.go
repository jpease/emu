package config

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
)

// TempKind names what a temp directory holds. Directory names are <kind>-<pid>.<random>, so a sweep can tell a live
// command's directory from one left by a killed process. Kinds may contain "-"; the pid follows the last one.
type TempKind string

const (
	TempSeed       TempKind = "seed"
	TempExport     TempKind = "export"
	TempInclude    TempKind = "include"
	TempContext    TempKind = "context"
	TempGhctx      TempKind = "ghctx"
	TempKeys       TempKind = "keys" // a macOS VM session's key forwarder socket
	TempHomeSeed   TempKind = "home-seed"
	TempSync       TempKind = "sync"
	TempVMSetup    TempKind = "vm-setup"
	TempVMID       TempKind = "vm-id"       // a macOS VM boot's session identity, the VM's emu-id share
	TempVMSSH      TempKind = "vm-ssh"      // a macOS VM session's shared ssh connections (control sockets), for the workspace push
	TempVMSock     TempKind = "vm-sock"     // a Linux VM's ssh socket (emu-vm run --ssh-socket, D-565)
	TempLogin      TempKind = "login"       // a session's private login files (#181), delivered read-only
	TempMCP        TempKind = "mcp"         // a session's MCP gateway: the VM route's socket, the docker route's gemini settings
	TempHooks      TempKind = "hooks"       // a container session's git hooks (#251), mounted read-only
	TempPrecheck   TempKind = "precheck"    // a container session's import pre-check helper and policy (#281), mounted read-only
	TempVerifySeed TempKind = "verify-seed" // the history an import's verify runs start from, mounted read-only
	TempVerifyRepo TempKind = "verify-repo" // the throwaway repo a combined verify run bundles its stand-in from (#234)
	TempSecretScan TempKind = "secret-scan" // copies of the host files a session is to get, for gitleaks to read
	TempWatched    TempKind = "watched"     // a VM guest's watched config files (homewatch), read once and deleted
	TempCLIs       TempKind = "clis"        // the base image's build context with an agent CLI override's image/clis (D-556)
)

// tempKinds is every kind MkTemp is called with; the sweep recognises exactly these.
var tempKinds = []TempKind{TempSeed, TempExport, TempInclude, TempContext, TempGhctx, TempKeys, TempHomeSeed, TempSync, TempVMSetup, TempVMID, TempVMSSH, TempVMSock, TempLogin, TempMCP, TempHooks, TempPrecheck, TempVerifySeed, TempVerifyRepo, TempSecretScan, TempCLIs}

func tempPrefix(kind TempKind, pid int) string { return string(kind) + "-" + strconv.Itoa(pid) + "." }

// tempOwner extracts the pid from a name made by tempPrefix.
func tempOwner(name string) (pid int, ok bool) {
	dot := strings.Index(name, ".")
	if dot < 0 {
		return 0, false
	}
	head := name[:dot]
	dash := strings.LastIndex(head, "-")
	if dash < 0 || !slices.Contains(tempKinds, TempKind(head[:dash])) {
		return 0, false
	}
	pid, err := strconv.Atoi(head[dash+1:])
	return pid, err == nil && pid > 0
}

// staleTemps selects the names whose owning process is gone. Names not made by mkTemp are never selected.
func staleTemps(names []string, alive func(pid int) bool) []string {
	var stale []string
	for _, n := range names {
		if pid, ok := tempOwner(n); ok && !alive(pid) {
			stale = append(stale, n)
		}
	}
	return stale
}

func processAlive(pid int) bool {
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

// SweepTemp removes temp directories left by earlier commands that were killed before they could clean up.
func (c *Config) SweepTemp() {
	entries, err := os.ReadDir(c.TmpDir)
	if err != nil {
		return
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() {
			names = append(names, e.Name())
		}
	}
	for _, n := range staleTemps(names, processAlive) {
		_ = os.RemoveAll(filepath.Join(c.TmpDir, n))
	}
}

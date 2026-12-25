// Command tracereport reads emu trace files (EMU_TRACE, docs/reference/tracing.md "Tracing a run") and reports where a
// session start's time goes: per-span distributions, the critical path through session.start with each link's
// share and its wait-versus-work split, the slack of the spans off it, and a coverage check of the untraced time.
// `tracereport start` is the measurement harness behind `just trace-start`.
//
//	go run ./internal/tracereport TRACE...
//	go run ./internal/tracereport start -route container|macos [-n 20] [-label L] [-emu bin/emu]
//
// The report exits 1 when a run fails the coverage check.
package main

import (
	"fmt"
	"io"
	"os"
)

func main() { os.Exit(cli(os.Args[1:], os.Stdout, os.Stderr)) }

func cli(args []string, stdout, stderr io.Writer) int {
	if len(args) > 0 && args[0] == "start" {
		return startCmd(args[1:], stdout, stderr)
	}
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" {
		_, _ = fmt.Fprintln(stderr, "usage: tracereport TRACE...\n       tracereport start -route container|macos [-n N] [-label L] [-emu PATH]")
		return 2
	}
	rep, err := loadReport(args)
	if err == nil {
		err = rep.write(stdout)
	}
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "tracereport: error:", err)
		return 1
	}
	for _, res := range rep.results {
		if res.failed {
			return 1
		}
	}
	return 0
}

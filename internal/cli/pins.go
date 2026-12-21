package cli

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/jpease/emu/internal/clipin"
	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/tool"
)

const (
	pinsUsage = `usage: emu pins reset [TOOL...]

The agent CLI versions emu builds into the image and the goldens on this host: emu's own pins, or the override that
emu run writes when you match a tool's host version.
  reset [TOOL...]   remove the overrides of TOOL (claude, codex, gemini, omp), or of every tool
'emu pins <command> --help' describes one.

Docs: {docs}/reference/cli-match.md
`
	pinsResetUsage = `usage: emu pins reset [TOOL...]

Removes the agent CLI overrides of each TOOL (claude, codex, gemini, omp), or of every tool when none is named, with
their "stop asking" answers. Prints what to rebuild; the next emu run on each route offers that rebuild itself.

Docs: {docs}/reference/cli-match.md#undoing-a-match-emu-pins-reset
`
)

type pinsResetCommand struct{ tools []tool.Tool }

func parsePinsReset(args []string) (Command, error) {
	var o pinsResetCommand
	for _, a := range args {
		switch {
		case sys.IsHelp(a):
			return nil, sys.UsageError{Help: true}
		case strings.HasPrefix(a, "-"):
			return nil, sys.UsageError{Msg: "unknown option: " + a}
		}
		t, err := clipin.ParseTool(a)
		if err != nil {
			return nil, sys.UsageError{Msg: err.Error()}
		}
		if slices.Contains(o.tools, t) {
			return nil, sys.UsageError{Msg: a + " is named twice"}
		}
		o.tools = append(o.tools, t)
	}
	return o, nil
}

func (o pinsResetCommand) Exec(c *config.Config) error {
	store := clipin.Open(c.HostStateDir)
	if len(o.tools) == 0 {
		why, err := store.DiscardUnreadable()
		if err != nil {
			return err
		}
		if why != nil {
			fmt.Printf("removed %s, which emu could not read (%v): every override and stop-asking answer in it is gone\n", store.Path(), why)
			printRebuild()
			return nil
		}
	}
	removed, err := store.Reset(o.tools)
	if err != nil {
		return err
	}
	if len(removed) == 0 {
		fmt.Println("no agent CLI override to remove: the agent CLIs are at emu's pins")
		return nil
	}
	for _, t := range slices.Sorted(maps.Keys(removed)) {
		fmt.Printf("removed the %s override %s (emu pins %s)\n", t, removed[t].Version, removed[t].Pin)
	}
	if st, err := store.Read(); err == nil && len(st.Overrides) > 0 {
		var left []string
		for _, t := range slices.Sorted(maps.Keys(st.Overrides)) {
			left = append(left, string(t)+" "+st.Overrides[t].Version)
		}
		fmt.Printf("suspended until matched again (the next emu run of the tool offers it): %s\n", strings.Join(left, ", "))
	}
	printRebuild()
	return nil
}

// printRebuild names the rebuilds that bring the host's artifacts back to the pins in use.
func printRebuild() {
	fmt.Println("rebuild what ran the override (the next emu run on each route offers this too):")
	if macOSHost {
		fmt.Println("  Linux VM sessions: emu build refresh && emu vm golden linux")
		fmt.Println("  macOS VM sessions: emu vm golden provision")
	} else {
		fmt.Println("  container sessions: emu build refresh")
	}
}

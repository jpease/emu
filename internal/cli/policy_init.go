package cli

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	dockerdriver "github.com/jpease/emu/internal/driver/docker"
	"github.com/jpease/emu/internal/emu"
	"github.com/jpease/emu/internal/policy"
	"github.com/jpease/emu/internal/sys"
)

const policyInitUsage = `usage: emu policy init

Write a starter policy.toml in the config directory ($EMU_CONFIG, default ~/.config/emu), with each run default
commented out at its value. Refuses when policy.toml already exists.

Docs: {docs}/reference/policy-file.md
`

type policyInitCommand struct{}

// starterScalars lists the global run defaults as policy.toml literals, in file order, read from the same places
// emu run reads them. A default changed there changes the starter, and TestPolicyStarterMatchesDefaults checks it.
func starterScalars() ([]struct{ key, literal, note string }, error) {
	o, _, err := emu.ScanRunArgs(nil)
	if err != nil {
		return nil, err
	}
	def := dockerdriver.Driver{}.Defaults()
	return []struct{ key, literal, note string }{
		{"net", fmt.Sprintf("%q", o.Net), "llm | dev"},
		{"mem", fmt.Sprintf("%q", o.MemOr(def.Mem).String()), "memory and swap cap; the default is less on a Mac with under 16 GB"},
		{"shm", fmt.Sprintf("%q", o.ShmOr(def.Shm).String()), "/dev/shm size"},
		{"cpus", o.CPUs, "a number"},
		{"timeout", fmt.Sprintf("%q", o.Timeout.String()), "stop a session after this long"},
		{"idle_timeout", fmt.Sprintf("%q", driver.IdleTimeoutString(o.IdleTimeout)), `"off", or a duration such as "30m"`},
		{"min_free", fmt.Sprintf("%q", o.MinFree.String()), "stop a session when its disk has less free"},
		{"max_build", fmt.Sprintf("%q", o.MaxBuild.String()), "warn above this much build output"},
		{"max_home", fmt.Sprintf("%q", o.MaxHome.String()), "macOS VM route: warn when the stored HOME is larger; 0 is off"},
	}, nil
}

// starterPolicy is the text policy init writes: every line a comment, so the file is an empty policy until edited.
func starterPolicy() (string, error) {
	rows, err := starterScalars()
	if err != nil {
		return "", err
	}
	vmDir, err := policy.DefaultVMDir()
	if err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteString("# emu policy: the defaults of emu run. emu reads this file only from the config directory, never from a repo.\n")
	b.WriteString("# Every line below is commented out at its built-in default; uncomment one to change it.\n")
	b.WriteString("# A flag of emu run wins over the file; 'emu policy show' lists what applies and where each value comes from.\n")
	b.WriteString("# 'emu policy show --help' describes every key, the [repo] tables and the ones not listed here.\n\n")
	b.WriteString("# tool = \"claude\"        # lets 'emu run' omit the tool; no default (claude | codex | gemini | omp | shell)\n")
	for _, r := range rows {
		fmt.Fprintf(&b, "# %s = %s # %s\n", r.key, r.literal, r.note)
	}
	fmt.Fprintf(&b, "# vm_dir = %q # macOS hosts: the VM images' directory, on an APFS volume\n", vmDir)
	b.WriteString("\n# allow_dev = []        # extra hosts for every dev session; 'emu denied --allow HOST' adds one\n")
	b.WriteString("# allow_llm = []        # extra hosts for every session of both profiles\n")
	b.WriteString("\n# Per-repo values; the repo's table wins over the keys above, and the repo path is absolute:\n")
	b.WriteString("# [repo.\"/abs/path/to/repo\"]\n# tool = \"codex\"\n")
	b.WriteString("# allow_dev = []        # extra hosts for this repo's container dev sessions alone; 'emu denied --allow HOST --repo PATH' adds one\n")
	b.WriteString("# allow_presets = [\"docs\"] # documentation hosts for this repo's dev sessions\n")
	b.WriteString("# allow_dev = [\"semgrep.dev\"] # for a repo that runs 'semgrep mcp', which contacts semgrep.dev at startup\n")
	return b.String(), nil
}

func (policyInitCommand) Exec(c *config.Config) error {
	if c.ConfigDir == "" {
		return sys.Refuse("no config directory: neither EMU_CONFIG nor HOME is set", "emu policy init")
	}
	path := filepath.Join(c.ConfigDir, policy.PolicyFile)
	text, err := starterPolicy()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(c.ConfigDir, 0o700); err != nil {
		return err
	}
	// O_EXCL fails on any existing entry, a symlink (even a dangling one) included, so nothing is replaced or followed.
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, fs.ErrExist) {
		return sys.RefuseNoTry(path + " already exists; emu policy init never overwrites it (edit it, or move it away first)")
	}
	if err != nil {
		return err
	}
	_, werr := f.WriteString(text)
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		_ = os.Remove(path)
		return werr
	}
	sys.Say(os.Stdout, sys.StepLine, "wrote %s", path)
	return nil
}

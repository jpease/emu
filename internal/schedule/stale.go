package schedule

import (
	"os"
	"slices"
	"strings"

	"github.com/jpease/emu/internal/config"
)

// Effective is what emu would use now, to judge a plist's captured environment against (#235): the process
// environment and home that decide the EMU_* settings.
type Effective struct {
	Home    string
	Environ []string // KEY=VALUE, as os.Environ gives it
}

// CurrentEffective is this process's environment and home.
func CurrentEffective() Effective {
	home, _ := os.UserHomeDir()
	return Effective{Home: home, Environ: os.Environ()}
}

// emuPaths are the EMU_* settings that name a directory, which a plist's copy must still find.
var emuPaths = []string{"EMU_CONFIG", "EMU_STATE", "EMU_TMP"}

// StaleEnv names the EMU_* variables of a job's captured environment that no longer match what emu uses (cur), sorted.
// A job and the reaper run with the environment `emu schedule add` or `just install` copied. What counts is the effect,
// not the text of this shell: the captured values are compared with the ones emu resolves now (config.EmuEnv), and a
// directory the plist names must also still exist. Other captured variables are ignored.
func StaleEnv(captured map[string]string, cur Effective) []string {
	shell := map[string]string{}
	for _, kv := range cur.Environ {
		k, v, _ := strings.Cut(kv, "=")
		shell[k] = v
	}
	now := config.EmuEnv(cur.Home, func(k string) string { return shell[k] })
	then := config.EmuEnv(cur.Home, func(k string) string { return captured[k] })
	var stale []string
	for k, v := range now {
		if then[k] != v {
			stale = append(stale, k)
		}
	}
	for _, k := range emuPaths {
		if _, err := os.Stat(captured[k]); captured[k] != "" && err != nil && !slices.Contains(stale, k) {
			stale = append(stale, k)
		}
	}
	slices.Sort(stale)
	return stale
}

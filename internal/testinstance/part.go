package testinstance

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// PartEnv names the part of the integration tests a process runs. `just integration` starts one process per part on a
// Linux host, both at once, and each part is an emu instance of its own (instance). Unset, or "all", is every test.
const PartEnv = "EMU_IT_PART"

// RunDirEnv names a directory the processes of one `just integration` share, where each part that passed leaves a file
// (PartPassed).
const RunDirEnv = "EMU_IT_RUN"

const (
	partAll  = "all"
	partKeys = "keys"
	partRest = "rest"
)

// keysTest matches the docker package's tests of the key forwarder and the MCP gateway: about half of its running time,
// most of it waiting.
var keysTest = regexp.MustCompile(`^Test(KeyProxy|MCP)`)

// parts are the parts and the docker package's tests in each.
var parts = map[string]func(test string) bool{
	partKeys: keysTest.MatchString,
	partRest: func(test string) bool { return !keysTest.MatchString(test) },
}

// splitPackage is the one package a part takes some tests of. Any other package runs whole in the process it is given
// to: the proxy package's TestMCPListener belongs to no part.
const splitPackage = "internal/driver/docker"

// selectTests are the integration tests declared in dir, a package's source directory, that part runs. A part without
// any is an error: it would pass having tested nothing.
func selectTests(dir, part string) ([]string, error) {
	names, err := integrationTests(dir)
	if err != nil {
		return nil, err
	}
	if part != "" && part != partAll {
		in, ok := parts[part]
		if !ok {
			return nil, fmt.Errorf("%s=%q: want %s or one of %q", PartEnv, part, partAll, slices.Sorted(maps.Keys(parts)))
		}
		if strings.HasSuffix(filepath.ToSlash(dir), "/"+splitPackage) {
			names = slices.DeleteFunc(names, func(n string) bool { return !in(n) })
		}
	}
	if len(names) == 0 {
		return nil, fmt.Errorf("no integration test found in %s (%s=%q)", dir, PartEnv, part)
	}
	return names, nil
}

// PartPassed records that this process's part passed and reports whether every part of the run now has: true at once
// for a process that runs all tests, never for a part run alone.
func PartPassed() (all bool, err error) { return partPassed(os.Getenv(PartEnv), os.Getenv(RunDirEnv)) }

func partPassed(part, dir string) (bool, error) {
	if part == "" || part == partAll {
		return true, nil
	}
	if dir == "" {
		return false, nil
	}
	mark := func(p string) string { return filepath.Join(dir, "passed-"+p) }
	// Written before the others are looked for, so of two parts that end together at least one sees both.
	if err := os.WriteFile(mark(part), nil, 0o600); err != nil {
		return false, err
	}
	for p := range parts {
		if _, err := os.Stat(mark(p)); errors.Is(err, fs.ErrNotExist) {
			return false, nil
		} else if err != nil {
			return false, err
		}
	}
	return true, nil
}

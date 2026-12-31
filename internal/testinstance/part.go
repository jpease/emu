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
	"strconv"
	"strings"
)

// PartEnv names the part of the integration tests a process runs. `just integration` starts one process per part on a
// Linux host, both at once, and each part is an emu instance of its own (instance). Unset, or "all", is every test.
const PartEnv = "EMU_IT_PART"

// RunDirEnv names a directory the processes of one `just integration` share, where each part that passed leaves a file
// (PartPassed).
const RunDirEnv = "EMU_IT_RUN"

// ShardEnv splits the part's tests of splitPackage again, "I/N" for the I-th of N, so that CI can give each a runner.
// Unset is the whole part.
const ShardEnv = "EMU_IT_SHARD"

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

// selectTests are the integration tests declared in dir, a package's source directory, that part and shard run. A
// selection without any is an error: it would pass having tested nothing.
func selectTests(dir, part, shard string) ([]string, error) {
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
	if shard != "" {
		i, n, err := parseShard(shard)
		if err != nil {
			return nil, err
		}
		if strings.HasSuffix(filepath.ToSlash(dir), "/"+splitPackage) {
			// Every n-th test, so that tests declared together, which tend to cost alike, spread over the shards.
			var in []string
			for k := i - 1; k < len(names); k += n {
				in = append(in, names[k])
			}
			names = in
		}
	}
	if len(names) == 0 {
		return nil, fmt.Errorf("no integration test found in %s (%s=%q %s=%q)", dir, PartEnv, part, ShardEnv, shard)
	}
	return names, nil
}

// parseShard reads "I/N" with 1 <= I <= N.
func parseShard(shard string) (i, n int, err error) {
	a, b, _ := strings.Cut(shard, "/")
	i, errI := strconv.Atoi(a)
	n, errN := strconv.Atoi(b)
	if errI != nil || errN != nil || i < 1 || i > n {
		return 0, 0, fmt.Errorf("%s=%q: want I/N with 1 <= I <= N", ShardEnv, shard)
	}
	return i, n, nil
}

// PartPassed records that this process's part passed and reports whether every part of the run now has: true at once
// for a process that runs all tests, never for a part run alone or for a shard.
func PartPassed() (all bool, err error) {
	return partPassed(os.Getenv(PartEnv), os.Getenv(ShardEnv), os.Getenv(RunDirEnv))
}

func partPassed(part, shard, dir string) (bool, error) {
	if shard != "" {
		return false, nil
	}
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

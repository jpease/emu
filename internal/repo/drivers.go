package repo

import (
	"context"
	"errors"
	"os/exec"
	"strings"

	"github.com/jpease/emu/internal/sys"
)

// driverKeys matches the git config keys that define a filter or a merge driver: the commands git runs on a file
// whose attributes name them.
const driverKeys = `^(filter|merge)\..*\.(smudge|clean|process|driver)$`

// DriversOff is the git config settings that turn off every filter and merge driver repo's git config defines, in
// any scope (system, global, the repo's own, and GIT_CONFIG_* in the environment), for each git command that writes
// or hashes a landed file. A landing's .gitattributes is the session's, so it can name any of them, git-lfs's
// included: left on, a merge, read-tree -u or checkout-index would run the host's command on the session's files
// and write bytes nobody reviewed, from a URL the session chose in LFS's case. With them off git writes each file as
// its blob, and a path a merge driver would merge is a conflict (the driver becomes false). D-007's "not
// enumerable" is about the session's config; the host's git lists. A name holding "=" is refused: git -c splits a
// setting at its first "=", so no -c could name it.
func DriversOff(repo string) ([]string, error) {
	out, err := gitWith(context.Background(), repo, nil, nil, "config", "--null", "--name-only", "--get-regexp", driverKeys)
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 {
		return nil, nil // none defined
	}
	if err != nil {
		return nil, sys.Errorf("cannot list the filters and merge drivers in the git config of %s: %v", repo, err)
	}
	var off []string
	seen := map[string]bool{}
	for _, key := range strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00") {
		section, rest, _ := strings.Cut(key, ".")
		name := rest[:strings.LastIndexByte(rest, '.')]
		if seen[section+"."+name] {
			continue
		}
		seen[section+"."+name] = true
		if strings.Contains(name, "=") {
			return nil, sys.Errorf("emu cannot turn off %[2]s driver %[3]q in the git config of %[1]s\n  fix: rename it",
				repo, section, sys.SanitizeLine(name))
		}
		if section == "merge" {
			off = append(off, "merge."+name+".driver=false")
			continue
		}
		p := "filter." + name + "."
		off = append(off, p+"smudge=", p+"clean=", p+"process=", p+"required=false")
	}
	return off, nil
}

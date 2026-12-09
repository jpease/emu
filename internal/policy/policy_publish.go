package policy

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/jpease/emu/internal/driver"
)

// resolvePublish checks the repo-only publish key: ports the repo's sessions publish, each at the same port of the
// session's own loopback address, as --publish does (#108). Unlike --yolo it is allowed in policy: publishing is
// inbound only and grants the agent nothing.
func resolvePublish(ports []int, check func(key string, err error)) []int {
	for i, p := range ports {
		if err := driver.CheckPort(p); err != nil {
			check("publish", err)
		} else if slices.Contains(ports[:i], p) {
			check("publish", fmt.Errorf("%d is listed twice", p))
		}
	}
	return ports
}

// publishEffective is publish as `emu policy show` lists it: the repo's ports, then the --publish ports they lack;
// nothing when neither publishes.
func publishEffective(o *driver.RunOptions) []Effective {
	var out []Effective
	add := func(ports []int, src policySource) {
		if len(ports) == 0 {
			return
		}
		words := make([]string, len(ports))
		for i, p := range ports {
			words[i] = strconv.Itoa(p)
		}
		out = append(out, Effective{"publish", strings.Join(words, " "), src})
	}
	add(o.RepoPublish, FromRepo)
	add(slices.DeleteFunc(slices.Clone(o.Publish), func(p int) bool { return slices.Contains(o.RepoPublish, p) }), FromFlag)
	return out
}

package policy

import (
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/jpease/emu/internal/service"
)

// serviceDoc is one [repo."PATH".services.NAME] table as written (D-747).
type serviceDoc struct {
	Image *string           `toml:"image"`
	Port  *int              `toml:"port"`  // where it listens, published at the same port of 127.0.0.1
	Env   map[string]string `toml:"env"`   // literal values; no secrets
	Ready *string           `toml:"ready"` // a command that succeeds in the service's container once it is ready
}

// resolveServices checks the repo-only services tables, sorted by name: each declaration (service.Service.Check), no
// token in an environment, no port taken twice, and an engine to run them in (hasEngine).
func resolveServices(docs map[string]serviceDoc, hasEngine bool, check func(key string, err error)) []service.Service {
	if len(docs) == 0 {
		return nil
	}
	if !hasEngine {
		check("services", errors.New("needs docker = true or verify_docker = true: services run in that Docker engine, on the Linux VM route alone"))
	}
	if len(docs) > service.Max {
		check("services", fmt.Errorf("at most %d", service.Max))
	}
	var out []service.Service
	owner := map[int]string{} // port -> the service that takes it
	for _, name := range slices.Sorted(maps.Keys(docs)) {
		s, key := docs[name].declared(name), "services."+name
		check(key, s.Check())
		for _, n := range slices.Sorted(maps.Keys(docs[name].Env)) {
			if secretValueShapes.MatchString(docs[name].Env[n]) {
				check(key, fmt.Errorf("env: %s refused: the value looks like a token; secrets stay out of sessions", n))
			}
		}
		if o, taken := owner[s.Port]; taken && s.Port != 0 {
			check(key, fmt.Errorf("port %d is also services.%s's", s.Port, o))
		}
		owner[s.Port] = name
		out = append(out, s)
	}
	return out
}

// declared is the table's service, unchecked.
func (d serviceDoc) declared(name string) service.Service {
	s := service.Service{Name: name, Image: orElse(d.Image, ""), Ready: orElse(d.Ready, "")}
	if d.Port != nil {
		s.Port = *d.Port
	}
	for _, n := range slices.Sorted(maps.Keys(d.Env)) {
		s.Env = append(s.Env, n+"="+d.Env[n])
	}
	return s
}

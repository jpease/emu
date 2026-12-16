package imageext

import (
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
)

// PassedArgs are the build arguments a build VM passes every build besides Docker's predefined proxy ones (D-512): a
// dev session's settings for emu's registry proxy, which a Dockerfile takes by declaring them as ARG, without a
// default. A test in internal/driver keeps the list in step with the driver's registry settings.
var PassedArgs = []string{"GOPROXY", "npm_config_registry", "pnpm_config_registry", "npm_config_audit",
	"YARN_NPM_REGISTRY_SERVER", "YARN_UNSAFE_HTTP_WHITELIST", "BUN_CONFIG_REGISTRY", "PIP_INDEX_URL", "PIP_TRUSTED_HOST",
	"UV_DEFAULT_INDEX"}

// FromRegistries lists, sorted, the registries whose images a build of the Dockerfile text pulls: each FROM's image
// and each COPY --from or RUN --mount from= image, its ${ARG}s expanded from the ARG defaults before the first FROM
// and from args (the build arguments). Earlier stages, scratch and base (the tag of the local image the build takes,
// "" for none) pull nothing. An image without a registry host is Docker Hub's, docker.io.
func FromRegistries(text string, args map[string]string, base string) ([]string, error) {
	ins, err := instructions(text)
	if err != nil {
		return nil, err
	}
	s := fromScan{args: args, base: base, vals: map[string]string{}}
	for _, in := range ins {
		if err := s.take(in); err != nil {
			return nil, err
		}
	}
	slices.Sort(s.regs)
	return s.regs, nil
}

// PreambleArgs are the ARG defaults the Dockerfile text declares before its first FROM, which its FROM lines may use.
func PreambleArgs(text string) (map[string]string, error) {
	ins, err := instructions(text)
	if err != nil {
		return nil, err
	}
	s := fromScan{vals: map[string]string{}}
	for _, in := range ins {
		if in.cmd == "FROM" {
			break
		}
		if err := s.take(in); err != nil {
			return nil, err
		}
	}
	return s.vals, nil
}

// fromScan is FromRegistries' walk over the instructions.
type fromScan struct {
	args     map[string]string
	base     string
	vals     map[string]string // the ARG defaults before the first FROM
	names    []string          // the stages so far
	count    int               // stages started so far, for numeric --from=N
	seenFrom bool
	regs     []string
}

// take reads one instruction: an ARG default before the first FROM, a FROM, or the images a COPY or RUN reads from.
func (s *fromScan) take(in instruction) error {
	switch {
	case in.cmd == "ARG" && !s.seenFrom:
		for _, f := range strings.Fields(in.args) {
			if k, v, ok := strings.Cut(f, "="); ok {
				s.vals[k] = strings.Trim(v, `"'`)
			}
		}
	case in.cmd == "FROM":
		s.seenFrom = true
		_, ref, stage, ok := parseFrom(in.args)
		if !ok {
			return fmt.Errorf("line %d: FROM %s: want FROM [--platform=...] IMAGE [AS NAME]", in.line, in.args)
		}
		if err := s.add(in, ref); err != nil {
			return err
		}
		s.count++
		if stage != "" {
			s.names = append(s.names, stage)
		}
	default:
		for _, ref := range fromRefs(in) {
			if err := s.add(in, ref); err != nil {
				return err
			}
		}
	}
	return nil
}

// add records the registry of ref unless it names an earlier stage, scratch or the base.
func (s *fromScan) add(in instruction, ref string) error {
	if n, err := strconv.Atoi(ref); err == nil && n >= 0 && n < s.count || slices.Contains(s.names, strings.ToLower(ref)) {
		return nil
	}
	img := os.Expand(ref, func(k string) string {
		if v, ok := s.args[k]; ok {
			return v
		}
		return s.vals[k]
	})
	switch {
	case img == "scratch" || s.base != "" && img == s.base:
		return nil
	case img == "" || strings.ContainsAny(img, "$ "):
		return fmt.Errorf("line %d: %s names no image emu can tell", in.line, ref)
	}
	if r := registryOf(img); !slices.Contains(s.regs, r) {
		s.regs = append(s.regs, r)
	}
	return nil
}

// registryOf is the registry host of the image reference img: its first component when that has a dot or a port or is
// localhost, else docker.io.
func registryOf(img string) string {
	if first, _, ok := strings.Cut(img, "/"); ok && (strings.ContainsAny(first, ".:") || first == "localhost") {
		return strings.ToLower(first)
	}
	return "docker.io"
}

package imageext

import (
	"errors"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// instruction is one Dockerfile instruction with its continuation lines joined.
type instruction struct {
	line int    // 1-based line it starts on
	cmd  string // upper case
	args string
}

// heredocStart finds a BuildKit heredoc (<<EOF, <<-"EOF") but not a shell here-string (<<<).
var heredocStart = regexp.MustCompile(`(?:^|[^<])<<-?["']?([A-Za-z_][A-Za-z0-9_]*)["']?`)

// directive matches the parser directives that change how Docker reads the rest of the file (# syntax=<frontend
// image> runs that image as the builder; # escape= changes the continuation character emu assumes).
var directive = regexp.MustCompile(`(?i)^#\s*(syntax|escape)\s*=`)

// instructions splits a Dockerfile into instructions: comments and blank lines dropped, backslash continuations
// joined (comment lines inside them skipped, as Docker does) and heredoc bodies of RUN, COPY and ADD skipped. The
// error lists what emu cannot read the way Docker does: a syntax or escape parser directive, and a heredoc without
// its terminator (which would hide every later instruction). The instructions found are returned either way.
func instructions(text string) ([]instruction, error) {
	lines := strings.Split(text, "\n")
	var out []instruction
	var errs []error
	for i := 0; i < len(lines); i++ {
		t := strings.TrimSpace(lines[i])
		if t == "" {
			continue
		}
		if strings.HasPrefix(t, "#") {
			if m := directive.FindStringSubmatch(t); m != nil && len(out) == 0 {
				errs = append(errs, fmt.Errorf("line %d: the %s parser directive is not supported (it would change how the rest of the file is read or built)", i+1, strings.ToLower(m[1])))
			}
			continue
		}
		in := instruction{line: i + 1}
		for strings.HasSuffix(t, `\`) && i+1 < len(lines) {
			i++
			if n := strings.TrimSpace(lines[i]); n != "" && !strings.HasPrefix(n, "#") {
				t = strings.TrimSuffix(t, `\`) + " " + n
			}
		}
		f := strings.Fields(t)
		in.cmd, in.args = strings.ToUpper(f[0]), strings.TrimSpace(strings.TrimPrefix(t, f[0]))
		if in.cmd == "RUN" || in.cmd == "COPY" || in.cmd == "ADD" {
			var err error
			if i, err = skipHeredocs(lines, i, in.args); err != nil {
				errs = append(errs, fmt.Errorf("line %d: %w", in.line, err))
			}
		}
		out = append(out, in)
	}
	return out, errors.Join(errs...)
}

// skipHeredocs returns the index of the last line of the heredoc bodies args opens, which start after line i. A
// heredoc whose terminator never comes is an error.
func skipHeredocs(lines []string, i int, args string) (int, error) {
	for _, m := range heredocStart.FindAllStringSubmatch(args, -1) {
		closed := false
		for i+1 < len(lines) && !closed {
			i++
			closed = strings.TrimSpace(lines[i]) == m[1]
		}
		if !closed {
			return i, fmt.Errorf("heredoc <<%s has no terminator line %s before the end of the file; emu cannot tell which instructions follow it", m[1], m[1])
		}
	}
	return i, nil
}

var pinnedRef = regexp.MustCompile(`^[^@\s]+@sha256:[0-9a-f]{64}$`)

// CheckDockerfile checks an extension's Dockerfile against its pins: it declares ARG BASE (no default) before the
// first FROM, its final stage is FROM ${BASE}, every other stage starts from an earlier stage, ${BASE} or an image
// pinned by digest, the final stage keeps the base's ENTRYPOINT, every pin is a declared ARG, and every ARG without a
// default is BASE, a pin or one BuildKit sets. name is used in errors.
func CheckDockerfile(name, text string, pins []Pin) error {
	ins, perr := instructions(text)
	first := slices.IndexFunc(ins, func(in instruction) bool { return in.cmd == "FROM" })
	if first < 0 {
		return errors.Join(fmt.Errorf("%s: no FROM; an extension's final stage is FROM ${%s}", name, BaseArg), wrapAt(name, perr))
	}
	var errs []error
	if perr != nil {
		errs = append(errs, wrapAt(name, perr))
	}
	bad := func(in instruction, format string, a ...any) {
		at := name
		if in.line > 0 {
			at = fmt.Sprintf("%s:%d", name, in.line)
		}
		errs = append(errs, fmt.Errorf("%s: %s", at, fmt.Sprintf(format, a...)))
	}
	vals := checkPreamble(ins[:first], bad)
	if !slices.ContainsFunc(ins[:first], func(in instruction) bool { return in.cmd == "ARG" && argNamed(in.args, BaseArg) }) {
		bad(instruction{}, "declare ARG %s (without a default) before the first FROM; emu build passes the base image", BaseArg)
	}
	for _, p := range pins {
		vals[p.Name] = p.Value
	}
	checkStages(ins[first:], vals, bad)
	checkArgs(ins, pins, vals, bad)
	return errors.Join(errs...)
}

// wrapAt prefixes err (nil stays nil) with the Dockerfile's name.
func wrapAt(name string, err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("%s: %w", name, err)
}

// argNamed reports whether an ARG instruction's arguments declare name.
func argNamed(args, name string) bool {
	return slices.ContainsFunc(strings.Fields(args), func(f string) bool { k, _, _ := strings.Cut(f, "="); return k == name })
}

// checkPreamble checks the instructions before the first FROM (ARG only; BASE without a default) and returns the
// defaults they declare, which FROM lines may use.
func checkPreamble(pre []instruction, bad func(instruction, string, ...any)) map[string]string {
	vals := map[string]string{}
	for _, in := range pre {
		if in.cmd != "ARG" {
			bad(in, "%s before the first FROM; only ARG may come first", in.cmd)
			continue
		}
		for _, f := range strings.Fields(in.args) {
			k, v, hasDefault := strings.Cut(f, "=")
			if k == BaseArg && hasDefault {
				bad(in, "ARG %s takes no default: emu build always passes the base image", BaseArg)
			}
			if hasDefault {
				vals[k] = strings.Trim(v, `"'`)
			}
		}
	}
	return vals
}

// checkStages checks every FROM from the first one on, and that the final stage keeps the base's ENTRYPOINT.
func checkStages(stages []instruction, vals map[string]string, bad func(instruction, string, ...any)) {
	last := -1
	for i, in := range stages {
		if in.cmd == "FROM" {
			last = i
		}
	}
	var names []string
	count := 0 // stages started so far, for numeric --from=N
	for i, in := range stages {
		if in.cmd == "ENTRYPOINT" && i > last {
			bad(in, "ENTRYPOINT in the final stage: sessions run through the base image's emu-entrypoint")
		}
		if in.cmd != "FROM" {
			checkFromRefs(in, names, count, vals, bad)
			continue
		}
		count++
		flags, ref, stage, ok := parseFrom(in.args)
		switch {
		case !ok:
			bad(in, "FROM %s: want FROM [--platform=...] IMAGE [AS NAME]", in.args)
		case i == last && (!isBase(ref) || len(flags) > 0):
			bad(in, "the final stage must be FROM ${%s}, the base image emu build passes", BaseArg)
		case i != last && !stageRefOK(ref, names, vals):
			bad(in, "FROM %s: pin the image by digest (IMAGE@sha256:...), in the FROM line, an ARG default or a pin", ref)
		}
		if stage != "" {
			names = append(names, stage)
		}
	}
}

// stageRefOK reports whether an earlier stage's FROM image is the base, an earlier stage, or pinned by digest once
// its ${ARG}s are expanded from vals.
func stageRefOK(ref string, names []string, vals map[string]string) bool {
	return isBase(ref) || slices.Contains(names, strings.ToLower(ref)) ||
		pinnedRef.MatchString(os.Expand(ref, func(k string) string { return vals[k] }))
}

// fromRefs lists the images or stages a COPY (--from=REF) or RUN (--mount=...,from=REF,...) instruction reads from.
func fromRefs(in instruction) []string {
	var refs []string
	for _, f := range strings.Fields(in.args) {
		if !strings.HasPrefix(f, "--") {
			break
		}
		switch {
		case in.cmd == "COPY" && strings.HasPrefix(f, "--from="):
			refs = append(refs, strings.TrimPrefix(f, "--from="))
		case in.cmd == "RUN" && strings.HasPrefix(f, "--mount="):
			for _, kv := range strings.Split(strings.TrimPrefix(f, "--mount="), ",") {
				if k, v, ok := strings.Cut(kv, "="); ok && k == "from" {
					refs = append(refs, v)
				}
			}
		}
	}
	return refs
}

// checkFromRefs refuses the images a COPY or RUN instruction reads from that are neither an earlier stage nor pinned.
func checkFromRefs(in instruction, names []string, count int, vals map[string]string, bad func(instruction, string, ...any)) {
	for _, ref := range fromRefs(in) {
		if !fromRefOK(ref, names, count, vals) {
			bad(in, "--from=%s: name an earlier stage or pin the image by digest (IMAGE@sha256:...)", ref)
		}
	}
}

// fromRefOK is stageRefOK for a --from reference, which may also be the index of an earlier stage (count started).
func fromRefOK(ref string, names []string, count int, vals map[string]string) bool {
	if n, err := strconv.Atoi(ref); err == nil {
		return n >= 0 && n < count
	}
	return stageRefOK(ref, names, vals)
}

// parseFrom splits a FROM instruction's arguments.
func parseFrom(args string) (flags []string, ref, stage string, ok bool) {
	f := strings.Fields(args)
	for len(f) > 0 && strings.HasPrefix(f[0], "--") {
		flags, f = append(flags, f[0]), f[1:]
	}
	switch {
	case len(f) == 1:
		return flags, f[0], "", true
	case len(f) == 3 && strings.EqualFold(f[1], "AS"):
		return flags, f[0], strings.ToLower(f[2]), true
	}
	return nil, "", "", false
}

func isBase(ref string) bool { return ref == "${"+BaseArg+"}" || ref == "$"+BaseArg }

// checkArgs checks that every pin is a declared ARG (a pin nothing reads would be recorded on the image yet change
// nothing) and that every ARG without a default gets a value: a pin, a default before the first FROM (vals holds
// both), or one emu build (PassedArgs) or BuildKit sets.
func checkArgs(ins []instruction, pins []Pin, vals map[string]string, bad func(instruction, string, ...any)) {
	declared := map[string]bool{}
	for _, in := range ins {
		if in.cmd != "ARG" {
			continue
		}
		for _, f := range strings.Fields(in.args) {
			k, _, hasDefault := strings.Cut(f, "=")
			declared[k] = true
			_, known := vals[k]
			if !hasDefault && !known && k != BaseArg && !slices.Contains(platformArgs, k) && !slices.Contains(PassedArgs, k) {
				bad(in, "ARG %s has no default and no pin; add %s=VALUE to the pins file", k, k)
			}
		}
	}
	for _, p := range pins {
		if !declared[p.Name] {
			bad(instruction{}, "pin %s is not declared by any ARG, so it would be recorded on the image without being used", p.Name)
		}
	}
}

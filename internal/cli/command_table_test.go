package cli

import (
	"fmt"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jpease/emu/internal/driver/vm"
	"github.com/jpease/emu/internal/emu"
	"github.com/jpease/emu/internal/sys"
)

// leaves is every command of the table that parses arguments, with its path.
func leaves(g commandSpec, path []string) []struct {
	path []string
	spec commandSpec
} {
	var out []struct {
		path []string
		spec commandSpec
	}
	for _, c := range g.sub {
		p := append(slices.Clone(path), c.name)
		if len(c.sub) > 0 {
			out = append(out, leaves(c, p)...)
			continue
		}
		out = append(out, struct {
			path []string
			spec commandSpec
		}{p, c})
	}
	return out
}

func TestCommandTableMatchesCommandLines(t *testing.T) {
	var got, want []string
	for _, l := range leaves(commandRoot, nil) {
		got = append(got, strings.Join(l.path, " "))
	}
	for _, l := range commandLines {
		want = append(want, strings.Join(l.args, " "))
	}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("table commands %q, tested commands %q", got, want)
	}
}

func TestCommandTableShape(t *testing.T) {
	var walk func(g commandSpec)
	walk = func(g commandSpec) {
		seen := map[string]bool{}
		for _, c := range g.sub {
			if c.name == "" || c.summary == "" || c.usage == "" || seen[c.name] {
				t.Errorf("%s: bad or duplicate row %q", g.name, c.name)
			}
			seen[c.name] = true
			if (len(c.sub) > 0) == (c.parse != nil) {
				t.Errorf("%s: must be either a group or a parser", c.name)
			}
			flags := map[string]bool{"--help": true}
			for _, f := range c.flags {
				if !strings.HasPrefix(f.name, "--") || f.desc == "" || flags[f.name] {
					t.Errorf("%s: bad or duplicate flag %q", c.name, f.name)
				}
				flags[f.name] = true
			}
			for _, v := range append(valuesOf(c), c.operands...) {
				if v.kind == hintChoice && len(v.choices) == 0 {
					t.Errorf("%s: choice hint without choices", c.name)
				}
			}
			walk(c)
		}
	}
	walk(commandRoot)
}

func valuesOf(c commandSpec) []valueHint {
	var vs []valueHint
	for _, f := range c.flags {
		if f.value.kind != hintNone {
			vs = append(vs, f.value)
		}
	}
	return vs
}

// sample is an operand the parser accepts for hint v.
func sample(v valueHint) string {
	switch v.kind {
	case hintChoice:
		return v.choices[0]
	case hintText:
		return "5"
	}
	return "x"
}

// required is what a command needs besides its operands: flags, given before the operands, and a tail after them.
// gc needs a criterion; schedule add needs a timer and emu run's arguments; task start a prompt.
func required(path []string) (flags, tail []string) {
	switch strings.Join(path, " ") {
	case "gc":
		return []string{"--older-than", "30d"}, nil
	case "schedule add":
		return []string{"--every", "1h"}, []string{"--", "claude"}
	case "task start":
		return []string{"--prompt", "fix the login"}, nil
	case "task send":
		return []string{"--text", "use postgres"}, nil
	}
	return nil, nil
}

// The table is the only list the completions are generated from, so what it says must be what the parser accepts.
func TestParserAcceptsWhatTheTableDeclares(t *testing.T) {
	for _, l := range leaves(commandRoot, nil) {
		name := strings.Join(l.path, " ")
		for _, f := range l.spec.flags {
			_, err := ParseCommand(append(slices.Clone(l.path), f.name))
			msg := ""
			if ue, ok := err.(sys.UsageError); ok {
				msg = ue.Msg
			}
			needsValue := f.name + " needs a value"
			switch {
			case strings.HasPrefix(msg, "unknown "):
				t.Errorf("%s %s: parser rejects a flag the table lists: %q", name, f.name, msg)
			case f.value.kind != hintNone && msg != needsValue:
				t.Errorf("%s %s: table says it takes a value, parser says %q", name, f.name, msg)
			case f.value.kind == hintNone && msg == needsValue:
				t.Errorf("%s %s: table says it takes no value, parser wants one", name, f.name)
			}
		}
		flags, tail := required(l.path)
		args := append(slices.Clone(l.path), flags...)
		for _, o := range l.spec.operands {
			args = append(args, sample(o))
		}
		if _, err := ParseCommand(slices.Concat(args, tail)); err != nil && (len(l.spec.operands) > 0 || flags != nil) {
			t.Errorf("%q: the table's operands are refused: %v", slices.Concat(args, tail), err)
		}
		if _, err := ParseCommand(slices.Concat(args, []string{"x"}, tail)); err == nil {
			t.Errorf("%q: an operand past the table's %d is accepted", args, len(l.spec.operands))
		}
	}
}

func TestRunFlagsMatchTheTable(t *testing.T) {
	var run commandSpec
	for _, c := range commandRoot.sub {
		if c.name == "run" {
			run = c
		}
	}
	table := map[string]bool{}
	for _, f := range run.flags {
		table[f.name] = f.value.kind != hintNone
	}
	parser := map[string]bool{}
	for n, f := range emu.RunFlags {
		if n != "-h" && n != "--help" {
			parser[n] = f.Valued
		}
	}
	if !reflect.DeepEqual(table, parser) {
		t.Errorf("run flags in the table %v, in the parser %v", table, parser)
	}
}

var (
	synopsisFlags = regexp.MustCompile(`--[a-z][a-z-]*`)
	usageLines    = regexp.MustCompile(`(?m)^(usage: .*|\s+--.*)$`)
)

// Every option a usage text documents is in the table: the first line lists them all, or each has its own line.
func TestUsageFlagsMatchTheTable(t *testing.T) {
	for _, l := range leaves(commandRoot, nil) {
		inTable := map[string]bool{"--help": true}
		for _, f := range l.spec.flags {
			inTable[f.name] = true
		}
		for _, line := range usageLines.FindAllString(l.spec.usage, -1) {
			if !strings.HasPrefix(line, "usage:") {
				line = strings.Fields(line)[0]
			}
			for _, f := range synopsisFlags.FindAllString(line, -1) {
				if !inTable[f] {
					t.Errorf("%s: usage mentions %s, which the table lacks", strings.Join(l.path, " "), f)
				}
			}
		}
	}
}

func TestOverviewListsEveryCommand(t *testing.T) {
	for _, l := range leaves(commandRoot, nil) {
		want := l.path[len(l.path)-1]
		if len(l.path) > 1 {
			want = strings.Join(l.path, " ")
		}
		if !regexp.MustCompile(`(?m)(^  |\| )` + regexp.QuoteMeta(want) + `\b`).MatchString(adminUsage) {
			t.Errorf("overview does not list %q", want)
		}
	}
}

// emu help all and docs/reference/commands.md list the commands the table marks as advanced under one heading, after
// the others.
func TestAdvancedCommandsAreGrouped(t *testing.T) {
	var advanced []string
	for _, c := range commandRoot.sub {
		if c.advanced {
			advanced = append(advanced, c.name)
		}
	}
	slices.Sort(advanced)
	if want := []string{"host", "lead", "mcp", "outbox", "schedule", "task"}; !slices.Equal(advanced, want) {
		t.Fatalf("advanced commands %q, want %q", advanced, want)
	}
	doc, err := os.ReadFile("../../docs/reference/commands.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, list := range []struct{ name, text, heading, entry string }{
		{"emu help all", adminUsage, "\nAdvanced commands", "(?m)(^  |\\| )%s\\b"},
		{"docs/reference/commands.md", string(doc), "\n## Advanced commands\n", "(?m)^\\| `%s\\b"},
	} {
		common, rest, ok := strings.Cut(list.text, list.heading)
		if !ok {
			t.Errorf("%s has no %q", list.name, list.heading)
			continue
		}
		for _, c := range commandRoot.sub {
			entry := regexp.MustCompile(fmt.Sprintf(list.entry, regexp.QuoteMeta(c.name)))
			if inCommon, inRest := entry.MatchString(common), entry.MatchString(rest); inCommon == c.advanced || inRest != c.advanced {
				t.Errorf("%s: %s is listed before the heading %v, after it %v; advanced %v", list.name, c.name, inCommon, inRest, c.advanced)
			}
		}
	}
}

// emu watch is started by emu run: it parses like any command but no listing or completion offers it.
func TestHiddenWatchCommand(t *testing.T) {
	args := []string{"watch", "--pid", "7", "--pid-start", "9", "--session", "emu-shell-r-0a1b2c-7", "--deadline", "5", "--min-free", "0"}
	cmd, err := ParseCommand(args)
	if _, ok := cmd.(watchCommand); err != nil || !ok {
		t.Errorf("ParseCommand(%q) = %#v, %v; want a watch command", args, cmd, err)
	}
	for _, tc := range []struct {
		args  []string
		help  bool
		usage string
	}{{[]string{"watch", "-h"}, true, watchUsage}, {[]string{"watch"}, false, briefUsage([]string{"watch"}, watchUsage)}} {
		_, err := ParseCommand(tc.args)
		ue, ok := err.(sys.UsageError)
		if !ok || ue.Help != tc.help || ue.Usage != tc.usage {
			t.Errorf("%q: %#v; want a usage error with %q, help %v", tc.args, err, tc.usage, tc.help)
		}
	}
	for name, text := range map[string]string{
		"overview": adminUsage, "zsh": completionScript(shellZsh, commandRoot), "fish": completionScript(shellFish, commandRoot),
	} {
		if strings.Contains(text, "watch") {
			t.Errorf("%s offers the hidden watch command", name)
		}
	}
}

// Decision and issue numbers mean nothing to a user: no help text carries one.
func TestHelpTextNamesNoDecisionOrIssueNumber(t *testing.T) {
	ref := regexp.MustCompile(`\bD-[0-9]+|#[0-9]+`)
	check := func(what, text string) {
		if m := ref.FindString(text); m != "" {
			t.Errorf("%s mentions %q; say it in words, and keep the number in a comment", what, m)
		}
	}
	check("short usage", shortUsage)
	check("admin usage", adminUsage)
	check("unknown usage", unknownUsage)
	for _, l := range leaves(commandRoot, nil) {
		name := strings.Join(l.path, " ")
		check(name+" usage", l.spec.usage)
		check(name+" summary", l.spec.summary)
	}
}

// emu vm proxy serve is started by a Linux VM session: it parses, with its idle time, but no listing offers it.
func TestHiddenProxyServeCommand(t *testing.T) {
	cmd, err := ParseCommand([]string{"vm", "proxy", "serve", "--idle", "20s"})
	if c, ok := cmd.(vm.ProxyServeCommand); err != nil || !ok || c.Idle != 20*time.Second {
		t.Errorf("serve --idle 20s: %#v, %v", cmd, err)
	}
	if cmd, err := ParseCommand([]string{"vm", "proxy", "serve"}); err != nil || cmd != (vm.ProxyServeCommand{}) {
		t.Errorf("serve: %#v, %v", cmd, err)
	}
	for _, bad := range [][]string{{"vm", "proxy", "serve", "--idle", "0s"}, {"vm", "proxy", "serve", "--idle"}, {"vm", "proxy", "serve", "x"}} {
		if _, err := ParseCommand(bad); err == nil {
			t.Errorf("%q parsed", bad)
		}
	}
	for name, text := range map[string]string{"overview": adminUsage, "zsh": completionScript(shellZsh, commandRoot)} {
		if strings.Contains(text, "proxy serve") {
			t.Errorf("%s offers the hidden serve command", name)
		}
	}
}

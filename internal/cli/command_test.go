package cli

import (
	"errors"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jpease/emu/internal/driver/vm"
	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/schedule"
	"github.com/jpease/emu/internal/sys"
)

// commandLines is every emu command with the first line of its usage text.
var commandLines = []struct {
	args  []string
	usage string
}{
	{[]string{"run"}, "usage: emu run "},
	{[]string{"import"}, "usage: emu import "},
	{[]string{"sync"}, "usage: emu sync "},
	{[]string{"verify"}, "usage: emu verify "},
	{[]string{"review"}, "usage: emu review "},
	{[]string{"diff"}, "usage: emu diff "},
	{[]string{"land"}, "usage: emu land "},
	{[]string{"outbox"}, "usage: emu outbox "},
	{[]string{"build"}, "usage: emu build "},
	{[]string{"up"}, "usage: emu up\n"},
	{[]string{"down"}, "usage: emu down [--purge]\n"},
	{[]string{"reload"}, "usage: emu reload\n"},
	{[]string{"denied"}, "usage: emu denied "},
	{[]string{"allowed"}, "usage: emu allowed "},
	{[]string{"ls"}, "usage: emu ls "},
	{[]string{"disk"}, "usage: emu disk\n"},
	{[]string{"rm"}, "usage: emu rm "},
	{[]string{"gc"}, "usage: emu gc "},
	{[]string{"clean"}, "usage: emu clean "},
	{[]string{"log"}, "usage: emu log "},
	{[]string{"quarantine"}, "usage: emu quarantine "},
	{[]string{"transcripts", "ls"}, "usage: emu transcripts ls "},
	{[]string{"transcripts", "rm"}, "usage: emu transcripts rm "},
	{[]string{"secrets", "encrypt"}, "usage: emu secrets encrypt\n"},
	{[]string{"secrets", "set"}, "usage: emu secrets set "},
	{[]string{"mcp", "login"}, "usage: emu mcp login "},
	{[]string{"mcp", "logout"}, "usage: emu mcp logout "},
	{[]string{"mcp", "status"}, "usage: emu mcp status\n"},
	{[]string{"mcp", "tools"}, "usage: emu mcp tools "},
	{[]string{"mcp", "log"}, "usage: emu mcp log "},
	{[]string{"mcp", "queue"}, "usage: emu mcp queue "},
	{[]string{"mcp", "show"}, "usage: emu mcp show "},
	{[]string{"mcp", "file"}, "usage: emu mcp file "},
	{[]string{"mcp", "drop"}, "usage: emu mcp drop "},
	{[]string{"reap"}, "usage: emu reap\n"},
	{[]string{"setup"}, "usage: emu setup\n"},
	{[]string{"upgrade"}, "usage: emu upgrade [--dry-run]\n"},
	{[]string{"install"}, "usage: emu install [--dry-run]\n"},
	{[]string{"version"}, "usage: emu version\n"},
	{[]string{"doctor"}, "usage: emu doctor [--json] [--task REPO]\n"},
	{[]string{"policy", "init"}, "usage: emu policy init\n"},
	{[]string{"policy", "show"}, "usage: emu policy show "},
	{[]string{"policy", "check"}, "usage: emu policy check "},
	{[]string{"schedule", "add"}, "usage: emu schedule add "},
	{[]string{"schedule", "ls"}, "usage: emu schedule ls "},
	{[]string{"schedule", "rm"}, "usage: emu schedule rm "},
	{[]string{"schedule", "resume"}, "usage: emu schedule resume "},
	{[]string{"task", "start"}, "usage: emu task start "},
	{[]string{"task", "ls"}, "usage: emu task ls "},
	{[]string{"task", "conflicts"}, "usage: emu task conflicts "},
	{[]string{"task", "status"}, "usage: emu task status "},
	{[]string{"task", "result"}, "usage: emu task result "},
	{[]string{"task", "send"}, "usage: emu task send "},
	{[]string{"task", "cancel"}, "usage: emu task cancel "},
	{[]string{"task", "forget"}, "usage: emu task forget "},
	{[]string{"host", "serve"}, "usage: emu host serve "},
	{[]string{"host", "setup"}, "usage: emu host setup "},
	{[]string{"host", "check"}, "usage: emu host check "},
	{[]string{"pins", "reset"}, "usage: emu pins reset "},
	{[]string{"lead"}, "usage: emu lead "},
	{[]string{"login", "add"}, "usage: emu login add "},
	{[]string{"login", "ls"}, "usage: emu login ls "},
	{[]string{"login", "rm"}, "usage: emu login rm "},
	{[]string{"completion"}, "usage: emu completion "},
	{[]string{"vm", "install"}, "usage: emu vm install\n"},
	{[]string{"vm", "uninstall"}, "usage: emu vm uninstall\n"},
	{[]string{"vm", "doctor"}, "usage: emu vm doctor\n"},
	{[]string{"vm", "open"}, "usage: emu vm open [--allow-host HOST]... [--admin] [--share DIR] [--mem SIZE] [--cpus N]\n"},
	{[]string{"vm", "proxy", "status"}, "usage: emu vm proxy status\n"},
	{[]string{"vm", "proxy", "stop"}, "usage: emu vm proxy stop\n"},
	{[]string{"vm", "golden", "create"}, "usage: emu vm golden create "},
	{[]string{"vm", "golden", "provision"}, "usage: emu vm golden provision "},
	{[]string{"vm", "golden", "rm"}, "usage: emu vm golden rm "},
	{[]string{"vm", "golden", "ls"}, "usage: emu vm golden ls\n"},
	{[]string{"vm", "golden", "linux"}, "usage: emu vm golden linux "},
}

// Parsing is pure, so a nil Command with a help UsageError means nothing ran: main prints the usage before it
// loads the config, and Exec is never reached.
func TestParseCommandHelp(t *testing.T) {
	for _, l := range commandLines {
		for _, flag := range []string{"-h", "--help"} {
			args := append(append([]string{}, l.args...), flag)
			cmd, err := ParseCommand(args)
			var ue sys.UsageError
			if !errors.As(err, &ue) || !ue.Help || cmd != nil {
				t.Errorf("%q: = %v, %v; want a help UsageError and no command", args, cmd, err)
				continue
			}
			if !strings.HasPrefix(ue.Usage, l.usage) {
				t.Errorf("%q: usage %q does not start with %q", args, ue.Usage, l.usage)
			}
		}
	}
}

func TestParseCommandRejectsUnknownOption(t *testing.T) {
	for _, l := range commandLines {
		args := append(append([]string{}, l.args...), "--bogus")
		cmd, err := ParseCommand(args)
		var ue sys.UsageError
		if !errors.As(err, &ue) || ue.Help || ue.Msg == "" || cmd != nil {
			t.Errorf("%q: = %v, %v; want a usage error and no command", args, cmd, err)
			continue
		}
		if strings.HasPrefix(ue.Msg, "unknown option") {
			if want := "\n  try: emu " + strings.Join(l.args, " ") + " --help"; ue.Usage != "" || !strings.HasSuffix(ue.Msg, want) {
				t.Errorf("%q: error %q, usage %q; want the error and a pointer to %q with no usage", args, ue.Msg, ue.Usage, want)
			}
		} else if !strings.HasPrefix(ue.Usage, l.usage) {
			t.Errorf("%q: usage %q does not start with %q", args, ue.Usage, l.usage)
		}
	}
}

func TestParseCommandRejectsExtraOperand(t *testing.T) {
	for _, args := range [][]string{
		{"build", "all", "x"}, {"up", "x"}, {"down", "x"}, {"down", "--purge", "x"}, {"reload", "x"}, {"ls", "x"}, {"disk", "x"}, {"reap", "x"}, {"doctor", "x"}, {"doctor", "--task"}, {"doctor", "--task", "r", "x"},
		{"denied", "5", "6"}, {"allowed", "5", "6"}, {"denied", "five"}, {"allowed", "0"},
		{"rm", "a", "b"}, {"clean", "a", "b"}, {"sync", "a", "b"}, {"verify", "a", "b"}, {"import", "a", "b"}, {"log", "a", "b"}, {"quarantine", "a", "b"},
		{"quarantine", "--lift", "a", "b"}, {"transcripts", "ls", "a", "b"}, {"transcripts", "rm"}, {"transcripts", "rm", "a", "b"},
		{"secrets", "encrypt", "x"}, {"secrets", "set"}, {"secrets", "set", "a", "b"},
		{"vm", "install", "x"}, {"vm", "uninstall", "x"}, {"vm", "doctor", "x"}, {"vm", "install", "--user"},
		{"vm", "open", "x"}, {"vm", "open", "--share"}, {"vm", "open", "--allow-host", ""}, {"vm", "open", "--mem", "lots"}, {"vm", "open", "--gui"},
		{"vm", "golden", "create", "a", "b"}, {"vm", "golden", "provision", "x"}, {"vm", "golden", "ls", "x"},
		{"vm", "golden", "create", "--ui-automation"}, {"vm", "golden", "create", "--ui-automation", "/x/m.ipsw"},
		{"schedule", "ls", "x"}, {"schedule", "rm", "a", "b"}, {"schedule", "rm"}, {"schedule", "rm", "Bad"},
		{"login", "add"}, {"login", "add", "claude"}, {"login", "add", "codex", "x"}, {"login", "ls", "x"}, {"login", "rm"},
		{"schedule", "add", "n", "--every", "5m", "--", "claude"}, {"schedule", "add", "n", "--every", "1h"},
		{"task", "start", "t"}, {"task", "start", "t", "--prompt"}, {"task", "start", "--prompt", "p"},
		{"task", "start", "t", "--prompt", "p", "a", "b"}, {"task", "start", "Bad", "--prompt", "p"},
		{"task", "start", "t", "--prompt", "p", "--net", "dev"}, {"task", "start", "t", "--prompt", "p", "--yolo"},
		{"task", "start", "t", "--prompt", "p", "--", "--yolo"}, {"task", "cancel"}, {"task", "cancel", "t", "a", "b"},
		{"task", "send", "t"}, {"task", "send", "--text", "hi"}, {"task", "send", "t", "--text"}, {"task", "send", "t", "--text", "hi", "a", "b"},
		{"task", "send", "t", "--text", "hi", "--net", "dev"}, {"task", "send", "Bad", "--text", "hi"},
		{"task", "send", "t", "--text", "hi", "--base"}, {"task", "send", "t", "--text", "hi", "--base", "a..b"},
		{"host", "serve", "a", "b"}, {"host", "serve", "--net", "dev"},
		{"host", "setup"}, {"host", "setup", "gemini"}, {"host", "setup", "claude", "a", "b"}, {"host", "setup", "claude", "--domain"},
		{"host", "setup", "claude", "--refresh", "--web"}, {"host", "setup", "claude", "--domain", "bad host"},
		{"host", "check", "a", "b"}, {"host", "check", "--json"}, {"lead"}, {"lead", "gemini"}, {"lead", "claude", "a", "b"},
		{"completion", "zsh", "fish"}, {"completion", "tcsh"},
	} {
		cmd, err := ParseCommand(args)
		var ue sys.UsageError
		if !errors.As(err, &ue) || ue.Help || cmd != nil {
			t.Errorf("%q: = %v, %v; want a usage error and no command", args, cmd, err)
		} else if strings.HasPrefix(ue.Msg, "unknown option") {
			if ue.Usage != "" {
				t.Errorf("%q: unknown option printed usage %q; want only the pointer", args, ue.Usage)
			}
		} else if ue.Usage == "" || ue.Usage == adminUsage || strings.Contains(ue.Usage, "\n\n") || !strings.HasSuffix(ue.Usage, " --help\n") {
			t.Errorf("%q: = %v, %v; want a usage error with the command's synopsis and a pointer to its help", args, cmd, err)
		}
	}
}

// A usage error is the error, the command's synopsis and a pointer to --help, not the whole usage text.
func TestUsageErrorIsBrief(t *testing.T) {
	_, err := ParseCommand([]string{"land", "--push"})
	ue, ok := err.(sys.UsageError)
	want := "usage: emu land [--json] [--new-branch] [[--workspace NAME | --task NAME] --branch NAME ...] [--apply] [repo]\n" +
		"       emu land --import [--workspace NAME] [--new-branch] [repo]\n" +
		"       emu land [--json] --push [--workspace NAME | --task NAME] --branch NAME [repo]\n" +
		"       emu land --abort [repo]\n" +
		"  try: emu land --help\n"
	if !ok || ue.Help || ue.Msg != "--push takes a single --branch: a series lands locally" || ue.Usage != want {
		t.Errorf("emu land --push: %#v; want the missing --branch, the synopsis and the pointer", err)
	}
	_, err = ParseCommand([]string{"land", "--help"})
	if ue, ok := err.(sys.UsageError); !ok || !ue.Help || !strings.HasPrefix(ue.Usage, strings.TrimSuffix(want, "  try: emu land --help\n")+"\n") {
		t.Errorf("emu land --help: %#v; want the whole usage", err)
	}
}

func TestParseCommandAdminUsage(t *testing.T) {
	_, err := ParseCommand(nil)
	if ue, ok := err.(sys.UsageError); !ok || ue.Help || ue.Usage != shortUsage {
		t.Errorf("no command: %#v; want the short help on stderr", err)
	}
	for _, a := range []string{"-h", "--help", "help"} {
		_, err = ParseCommand([]string{a})
		if ue, ok := err.(sys.UsageError); !ok || !ue.Help || ue.Usage != shortUsage {
			t.Errorf("%s: %#v; want the short help on stdout", a, err)
		}
	}
	_, err = ParseCommand([]string{"help", "all"})
	if ue, ok := err.(sys.UsageError); !ok || !ue.Help || ue.Usage != adminUsage {
		t.Errorf("help all: %#v; want the full listing on stdout", err)
	}
	if !strings.HasPrefix(adminUsage, "emu - enclosing mechanism for untrusted agents.\n") {
		t.Errorf("overview does not open with the name: %q", adminUsage)
	}
	for _, l := range commandLines {
		name := strings.Join(l.args, " ")
		entry := regexp.MustCompile(`(?m)(^  |\| )` + regexp.QuoteMeta(name) + `(\s|$)`)
		if !slices.Contains([]string{"vm", "schedule", "secrets", "mcp", "task", "host"}, l.args[0]) && !entry.MatchString(adminUsage) {
			t.Errorf("overview does not list %s as an entry", name)
		}
	}
	for _, name := range []string{"install", "uninstall", "doctor", "golden create", "golden provision", "golden rm", "golden ls"} {
		if !strings.Contains(adminUsage, "  vm "+name) || !strings.Contains(vmUsage, strings.Fields(name)[0]) {
			t.Errorf("vm %s missing from a listing", name)
		}
	}
	for _, name := range []string{"create", "provision", "ls", "rm"} {
		if !strings.Contains(vmGoldenUsage, name) {
			t.Errorf("vm golden %s missing from the golden listing", name)
		}
	}
	_, err = ParseCommand([]string{"vm", "golden"})
	if ue, ok := err.(sys.UsageError); !ok || ue.Help || ue.Usage != vmGoldenUsage {
		t.Errorf("vm golden: %#v; want the golden list on stderr", err)
	}
	_, err = ParseCommand([]string{"vm"})
	if ue, ok := err.(sys.UsageError); !ok || ue.Help || ue.Usage != vmUsage {
		t.Errorf("vm: %#v; want the vm list on stderr", err)
	}
}

func TestParseCommand(t *testing.T) {
	wantMem := sys.Mem(8 * sys.GiB)
	open, err := ParseCommand([]string{"vm", "open", "--admin", "--allow-host", "a.example", "--share", "d", "--allow-host", "b.example", "--mem", "8g", "--cpus", "6"})
	if want := (vm.OpenCommand{Admin: true, AllowHosts: []string{"a.example", "b.example"}, Share: "d", Mem: &wantMem, CPUs: "6"}); err != nil || !reflect.DeepEqual(open, want) {
		t.Errorf("vm open: %#v, %v", open, err)
	}
	for _, tc := range []struct {
		args []string
		want Command
	}{
		{[]string{"down"}, downCommand{}},
		{[]string{"down", "--purge"}, purgeCommand{}},
		{[]string{"doctor"}, doctorCommand{}},
		{[]string{"denied"}, proxyLogCommand{kind: "TCP_DENIED", lines: 40, hideBackground: true}},
		{[]string{"allowed", "5"}, proxyLogCommand{kind: "TCP_TUNNEL", lines: 5}},
		{[]string{"ls"}, lsCommand{}},
		{[]string{"rm", "--force", "r"}, rmCommand{Target: "r", Force: true}},
		{[]string{"import", "--accept-risky"}, importCommand{RepoArg: ".", Accept: importer.Overrides{Risky: true}}},
		{[]string{"import", "r"}, importCommand{RepoArg: "r"}},
		{[]string{"completion", "zsh"}, completionCommand{shellZsh}},
		{[]string{"completion", "fish"}, completionCommand{shellFish}},
		{[]string{"vm", "install"}, vm.InstallCommand{}},
		{[]string{"vm", "uninstall"}, vm.UninstallCommand{}},
		{[]string{"vm", "doctor"}, vm.DoctorCommand{}},
		{[]string{"vm", "golden", "create"}, vm.GoldenCreateCommand{}},
		{[]string{"vm", "golden", "create", "/x/m.ipsw"}, vm.GoldenCreateCommand{IPSW: "/x/m.ipsw"}},
		{[]string{"vm", "golden", "create", "--manual", "/x/m.ipsw"}, vm.GoldenCreateCommand{IPSW: "/x/m.ipsw", Manual: true}},
		{[]string{"vm", "golden", "create", "--ui-automation", "on", "/x/m.ipsw"}, vm.GoldenCreateCommand{IPSW: "/x/m.ipsw", UIAutomation: vm.UIAutomationOn}},
		{[]string{"vm", "golden", "create", "/x/m.ipsw", "--ui-automation", "off"}, vm.GoldenCreateCommand{IPSW: "/x/m.ipsw", UIAutomation: vm.UIAutomationOff}},
		{[]string{"vm", "golden", "provision"}, vm.GoldenProvisionCommand{}},
		{[]string{"vm", "golden", "ls"}, vm.GoldenLsCommand{}},
		{[]string{"schedule", "ls", "--json"}, scheduleLsCommand{json: true}},
		{[]string{"schedule", "rm", "nightly"}, scheduleRmCommand{name: "nightly"}},
		{[]string{"login", "add", "codex"}, loginAddCommand{tool: "codex"}},
		{[]string{"login", "add", "--force", "codex"}, loginAddCommand{tool: "codex", force: true}},
		{[]string{"login", "ls", "--json"}, loginLsCommand{json: true}},
		{[]string{"login", "rm", "codex", "--force"}, loginRmCommand{tool: "codex", force: true}},
		{[]string{"schedule", "add", "nightly", "--every", "6h", "--", "claude"}, scheduleAddCommand{Name: "nightly",
			When: schedule.When{Every: sys.Timeout(6 * time.Hour)}, RepoArg: ".", RunArgs: []string{"--net", "llm", "claude"}, Net: "llm"}},
	} {
		got, err := ParseCommand(tc.args)
		if err != nil || !reflect.DeepEqual(got, tc.want) {
			t.Errorf("ParseCommand(%q) = %#v, %v; want %#v", tc.args, got, err, tc.want)
		}
	}
	args := []string{"run", "claude", "--", "--help"}
	cmd, err := ParseCommand(args)
	rc, ok := cmd.(runCommand)
	if err != nil || !ok || rc.Tool != "claude" || !reflect.DeepEqual(rc.Extra, []string{"--help"}) {
		t.Errorf("%q = %#v, %v; want claude with --help passed to the tool", args, cmd, err)
	}
}

// emu vm golden linux takes an optional --file and a --disk-gb within linux-create's sizes, and no operand.
func TestParseGoldenLinuxArgs(t *testing.T) {
	cmd, err := ParseCommand([]string{"vm", "golden", "linux", "--disk-gb", "16", "--file", "out/disk.tar.xz"})
	if err != nil || cmd != (vm.GoldenLinuxCommand{File: "out/disk.tar.xz", DiskGB: 16}) {
		t.Errorf("linux --disk-gb --file: %v, %v", cmd, err)
	}
	if cmd, err = ParseCommand([]string{"vm", "golden", "linux"}); err != nil || cmd != (vm.GoldenLinuxCommand{}) {
		t.Errorf("linux: %v, %v", cmd, err)
	}
	for _, args := range [][]string{
		{"--file"}, {"--disk-gb"}, {"--disk-gb", "3"}, {"--disk-gb", "2049"}, {"--disk-gb", "8g"}, {"extra"},
	} {
		if cmd, err := ParseCommand(append([]string{"vm", "golden", "linux"}, args...)); err == nil {
			t.Errorf("%v parsed as %v", args, cmd)
		}
	}
}

// emu vm golden provision takes one optional --trial NAME, a safe path element; rm takes exactly one name.
func TestParseGoldenTrialArgs(t *testing.T) {
	cmd, err := ParseCommand([]string{"vm", "golden", "provision", "--trial", "xcode-27"})
	if err != nil || cmd != (vm.GoldenProvisionCommand{Trial: "xcode-27"}) {
		t.Errorf("provision --trial: %v, %v", cmd, err)
	}
	if cmd, err = ParseCommand([]string{"vm", "golden", "provision"}); err != nil || cmd != (vm.GoldenProvisionCommand{}) {
		t.Errorf("provision: %v, %v", cmd, err)
	}
	for _, args := range [][]string{
		{"provision", "--trial"}, {"provision", "--trial", "../x"}, {"provision", "--trial", "A"}, {"provision", "extra"},
		{"rm"}, {"rm", "a", "b"},
	} {
		if cmd, err := ParseCommand(append([]string{"vm", "golden"}, args...)); err == nil {
			t.Errorf("%v parsed as %v", args, cmd)
		}
	}
	if cmd, err = ParseCommand([]string{"vm", "golden", "rm", "xcode-27"}); err != nil || cmd != (vm.GoldenRmCommand{Name: "xcode-27"}) {
		t.Errorf("rm: %v, %v", cmd, err)
	}
}

func TestShortHelp(t *testing.T) {
	if n := strings.Count(shortUsage, "\n"); n > 20 {
		t.Errorf("short help is %d lines; want one screen", n)
	}
	for _, name := range []string{"run", "import", "review", "land", "help all", "--help"} {
		if !strings.Contains(shortUsage, name) {
			t.Errorf("short help lacks %q", name)
		}
	}
	for _, l := range strings.Split(shortUsage, "\n") {
		if strings.HasPrefix(l, "  ") && !strings.HasPrefix(l, "  emu ") {
			if _, ok := commandRoot.find(strings.Fields(l)[0]); !ok {
				t.Errorf("short help lists %q, which is not a command", l)
			}
		}
	}
}

func TestUnknownCommandSuggestion(t *testing.T) {
	for _, tc := range []struct{ arg, want string }{
		{"rnu", "run"}, {"imort", "import"}, {"lnad", "land"}, {"reveiw", "review"}, {"zzzzzz", ""}, {"x", ""},
	} {
		_, err := ParseCommand([]string{tc.arg})
		ue, ok := err.(sys.UsageError)
		if !ok || ue.Help || ue.Usage != "" || !strings.HasPrefix(ue.Msg, "unknown command: "+tc.arg+"\n") || !strings.Contains(ue.Msg, unknownUsage) {
			t.Errorf("%s: %#v; want the error and the one-line usage only", tc.arg, err)
			continue
		}
		if got := strings.Contains(ue.Msg, "did you mean"); got != (tc.want != "") {
			t.Errorf("%s: %q; suggestion wanted %q", tc.arg, ue.Msg, tc.want)
		}
		if tc.want != "" && !strings.HasSuffix(ue.Msg, "did you mean: "+tc.want+"?") {
			t.Errorf("%s: %q does not end with the suggestion %q", tc.arg, ue.Msg, tc.want)
		}
	}
	_, err := ParseCommand([]string{"vm", "instal"})
	if ue, ok := err.(sys.UsageError); !ok || ue.Usage != vmUsage || !strings.HasSuffix(ue.Msg, "did you mean: install?") {
		t.Errorf("vm instal: %#v; want the group's usage and a suggestion", err)
	}
}

func TestHelpCommandIsCommandHelp(t *testing.T) {
	for _, args := range [][]string{{"run"}, {"land"}, {"vm"}, {"vm", "golden"}, {"vm", "golden", "ls"}, {"mcp", "tools"}, {"denied"}} {
		_, want := ParseCommand(append(slices.Clone(args), "--help"))
		_, got := ParseCommand(append([]string{"help"}, args...))
		if wue, ok := want.(sys.UsageError); !ok || !wue.Help || wue.Usage == "" || !reflect.DeepEqual(got, want) {
			t.Errorf("help %v = %#v; want %#v", args, got, want)
		}
	}
	_, err := ParseCommand([]string{"help", "rnu"})
	if ue, ok := err.(sys.UsageError); !ok || ue.Help || !strings.HasSuffix(ue.Msg, "did you mean: run?") {
		t.Errorf("help rnu: %#v; want the unknown-command error", err)
	}
}

func TestVersionFlag(t *testing.T) {
	cmd, err := ParseCommand([]string{"--version"})
	if _, ok := cmd.(versionCommand); err != nil || !ok {
		t.Errorf("--version = %#v, %v; want the version command", cmd, err)
	}
	if _, err := ParseCommand([]string{"--version", "x"}); err == nil {
		t.Error("--version with an operand was accepted")
	}
}

// A typo'd option prints its error and one line naming the command's help, not the command's whole usage.
func TestParseCommandUnknownOptionPointsAtHelp(t *testing.T) {
	for _, args := range [][]string{{"run", "--bogus"}, {"ls", "--bogus"}, {"vm", "doctor", "--bogus"}} {
		cmd, err := ParseCommand(args)
		ue, ok := err.(sys.UsageError)
		want := "unknown option: --bogus\n  try: emu " + strings.Join(args[:len(args)-1], " ") + " --help"
		if !ok || cmd != nil || ue.Msg != want || ue.Usage != "" {
			t.Errorf("%q: %v, %#v; want error %q with no usage", args, cmd, err, want)
		}
	}
}

func TestRefuseRootBeforeConfig(t *testing.T) {
	if err := refuseRoot(vm.InstallCommand{}, 0); err == nil || !strings.Contains(err.Error(), "as yourself") {
		t.Errorf("root run of vm install: %v", err)
	}
	if err := refuseRoot(vm.InstallCommand{}, 501); err != nil {
		t.Errorf("user run refused: %v", err)
	}
	if err := refuseRoot(vm.DoctorCommand{}, 0); err != nil {
		t.Errorf("a command not marked userOnly refused: %v", err)
	}
}

// Only an import of the repo's own workspace deals with what a schedule's import refused.
func TestResumesSchedules(t *testing.T) {
	if !resumesSchedules(importCommand{}) {
		t.Error("an import of the repo's workspace does not resume its schedules")
	}
	if resumesSchedules(importCommand{Task: &repo.TaskName{}}) {
		t.Error("an import of a task resumes the repo's schedules")
	}
}

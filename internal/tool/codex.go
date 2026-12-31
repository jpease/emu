package tool

import (
	"slices"
	"strings"
)

// codexFullAccess is codex's sandbox mode, and built-in permission profile with a ":" before it, that runs commands
// with no sandbox.
const codexFullAccess = "danger-full-access"

// codexValueFlags are codex 0.173.0's flags that take the next argument as their value, so that the value is read
// neither as the subcommand nor as a flag (codex-rs utils/cli, cli/src/main.rs, tui/src/cli.rs, exec/src/cli.rs).
var codexValueFlags = []string{
	"-c", "--config", "-s", "--sandbox", "-a", "--ask-for-approval", "-m", "--model", "-p", "--profile", "-C", "--cd",
	"-i", "--image", "-o", "--output-last-message", "--add-dir", "--enable", "--disable", "--remote",
	"--remote-auth-token-env", "--local-provider", "--thread-source", "--cyber-access-program", "--output-schema",
	"--color", "--base", "--commit", "--title",
}

// codexLine is what a codex command line says about asking for approval and about its sandbox.
type codexLine struct {
	sub                    string // the first positional: a subcommand, or an interactive session's prompt
	sandboxFlag, sandbox   string // -s, else -c sandbox_mode
	approvalFlag, approval string // -a, else -c approval_policy
	profile, reviewer      string // -c default_permissions and approvals_reviewer
	approveForMe, harmless bool   // harmless: it prints help or a version, or it drops the sandbox outright
}

// CodexCannotAsk reports whether codex 0.173.0, run with args and without --yolo, has approval "never" and nothing in
// args that lets a command run without its sandbox. `codex exec` and `codex review` are never whatever -a and
// approval_policy say, unless approvals go to the automatic reviewer (codex-rs exec/src/lib.rs); any other invocation
// is never only when -a or -c approval_policy says so. A config.toml is never opened.
func CodexCannotAsk(args []string) bool {
	l := readCodexLine(args)
	switch {
	case l.harmless, l.approveForMe:
		return false
	case l.sandboxFlag == codexFullAccess:
		return false
	case l.sandboxFlag == "" && (l.sandbox == codexFullAccess || l.profile == ":"+codexFullAccess):
		return false
	}
	switch l.sub {
	case "exec", "e", "review":
		auto := l.reviewer == "auto_review" || l.reviewer == "guardian_subagent"
		return !auto || l.approval == "never"
	case "app-server", "mcp-server": // the client chooses the approval policy
		return false
	}
	if l.approvalFlag != "" {
		return l.approvalFlag == "never"
	}
	return l.approval == "never"
}

// readCodexLine reads args up to "--", after which everything is prompt text.
func readCodexLine(args []string) codexLine {
	var l codexLine
	for i := 0; i < len(args) && args[i] != "--"; i++ {
		a := args[i]
		if len(a) < 2 || a[0] != '-' {
			if l.sub == "" {
				l.sub = a
			}
			continue
		}
		name, val, attached := splitCodexFlag(a)
		if !attached && i+1 < len(args) && slices.Contains(codexValueFlags, name) {
			i++
			val = args[i]
			// --image takes every argument up to the next flag, a subcommand's name included.
			for (name == "-i" || name == "--image") && i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
				i++
			}
		}
		l.set(name, val)
	}
	return l
}

// splitCodexFlag is the flag a, apart from a value attached to it: --name=value, -nvalue or -n=value.
func splitCodexFlag(a string) (name, val string, attached bool) {
	if strings.HasPrefix(a, "--") {
		return strings.Cut(a, "=")
	}
	return a[:2], strings.TrimPrefix(a[2:], "="), len(a) > 2
}

// set records flag name with value val; a later one wins, as in codex.
func (l *codexLine) set(name, val string) {
	switch name {
	case "-h", "--help", "-V", "--version", "--dangerously-bypass-approvals-and-sandbox", "--yolo":
		l.harmless = true
	case "--approve-for-me", "--not-so-yolo":
		l.approveForMe = true
	case "-s", "--sandbox":
		l.sandboxFlag = val
	case "-a", "--ask-for-approval":
		l.approvalFlag = val
	case "-c", "--config":
		key, v, _ := strings.Cut(val, "=")
		v = strings.Trim(strings.TrimSpace(v), `"'`)
		switch strings.TrimSpace(key) {
		case "sandbox_mode":
			l.sandbox = v
		case "approval_policy":
			l.approval = v
		case "default_permissions":
			l.profile = v
		case "approvals_reviewer":
			l.reviewer = v
		}
	}
}

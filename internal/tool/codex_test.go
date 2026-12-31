package tool

import (
	"strings"
	"testing"
)

// CodexCannotAsk reads codex's own command line: what forces approval "never" (exec, review, -a never) and what takes
// the sandbox away or gives approvals a reviewer. The arguments are split on spaces.
func TestCodexCannotAsk(t *testing.T) {
	t.Parallel()
	for args, want := range map[string]bool{
		"":                                       false,
		"fix the exec bug":                       false,
		"exec --json -- fix it":                  true,
		"e fix":                                  true,
		"review --uncommitted":                   true,
		"exec resume ID --json text":             true,
		"-m gpt -c k=v exec fix":                 true,
		"-C exec fix":                            false, // the directory named exec
		"--cd=/work/repo exec fix":               true,
		"-i a.png exec":                          false, // codex reads exec as a second image
		"--image=a.png exec":                     true,
		"-- exec":                                false, // a prompt
		"resume exec":                            false,
		"exec -- --yolo":                         true, // prompt text, not a flag
		"-a never":                               true,
		"--ask-for-approval=never fix":           true,
		"-anever":                                true,
		"resume --last -a never":                 true,
		"-c approval_policy=\"never\"":           true,
		"--config=approval_policy=never":         true,
		"-a on-request":                          false,
		"-a never -c approval_policy=on-request": true,
		"-a on-request exec fix":                 true, // exec ignores -a
		"-c approval_policy=on-request exec fix": true,
		"app-server -c approval_policy=never":    false,
		"exec --help":                            false,
		"exec --dangerously-bypass-approvals-and-sandbox fix": false,
		"--yolo exec fix":                                                     false,
		"exec -s danger-full-access fix":                                      false,
		"--sandbox=danger-full-access exec fix":                               false,
		"-sdanger-full-access -a never":                                       false,
		"exec -s workspace-write fix":                                         true,
		"exec -c sandbox_mode=danger-full-access fix":                         false,
		"exec -c sandbox_mode=danger-full-access -s read-only fix":            true, // the flag wins
		"exec -c default_permissions=\":danger-full-access\" fix":             false,
		"exec --approve-for-me fix":                                           false,
		"--approve-for-me review":                                             false,
		"exec -c approvals_reviewer=auto_review fix":                          false,
		"exec -c approvals_reviewer=auto_review -c approval_policy=never fix": true,
		"-a never -c approvals_reviewer=auto_review":                          true,
	} {
		if got := CodexCannotAsk(strings.Fields(args)); got != want {
			t.Errorf("CodexCannotAsk(%q) = %v, want %v", args, got, want)
		}
	}
	// A prompt is one argument: one that begins with the word exec is not the subcommand.
	if CodexCannotAsk([]string{"exec the plan"}) {
		t.Error("a prompt that says exec was read as codex exec")
	}
}

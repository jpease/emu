package driver

import (
	"slices"
	"strconv"
	"testing"

	"github.com/jpease/emu/internal/guide"
	"github.com/jpease/emu/internal/tool"
)

func TestToolArgs(t *testing.T) {
	codexInstr := "developer_instructions=" + strconv.Quote(guide.Prompt)
	for _, tc := range []struct {
		name string
		o    RunOptions
		want []string
	}{
		{"shell", RunOptions{Tool: tool.ToolShell, Yolo: true}, nil},
		{"claude args", RunOptions{Tool: tool.ToolClaude, Extra: []string{"-p", "hi"}}, []string{"--append-system-prompt", guide.Prompt, "-p", "hi"}},
		{"claude yolo", RunOptions{Tool: tool.ToolClaude, Yolo: true, Extra: []string{"x"}}, []string{"--append-system-prompt", guide.Prompt, "--dangerously-skip-permissions", "x"}},
		{"claude attribution", RunOptions{Tool: tool.ToolClaude, Yolo: true, ClaudeSettings: `{"includeCoAuthoredBy":false}`},
			[]string{"--append-system-prompt", guide.Prompt, "--settings", `{"includeCoAuthoredBy":false}`, "--dangerously-skip-permissions"}},
		{"omp", RunOptions{Tool: tool.ToolOmp, Yolo: true}, []string{"--append-system-prompt", guide.Prompt, "--auto-approve"}},
		{"codex", RunOptions{Tool: tool.ToolCodex}, []string{"--no-daemon", "-c", codexInstr}},
		{"codex yolo", RunOptions{Tool: tool.ToolCodex, Yolo: true, Extra: []string{"x"}},
			[]string{"--no-daemon", "-c", codexInstr, "--dangerously-bypass-approvals-and-sandbox", "x"}},
	} {
		if got := ToolArgs(&tc.o, false); !slices.Equal(got, tc.want) {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}

// Where codex's sandbox cannot start, a session that asks for approval is told to ask at once; --yolo, which runs no
// sandbox, and the other tools are not.
func TestToolArgsNoCodexSandbox(t *testing.T) {
	told := "developer_instructions=" + strconv.Quote(guide.Prompt+guide.CodexNoSandbox)
	plain := "developer_instructions=" + strconv.Quote(guide.Prompt)
	for _, tc := range []struct {
		name string
		o    RunOptions
		want []string
	}{
		{"codex", RunOptions{Tool: tool.ToolCodex}, []string{"--no-daemon", "-c", told}},
		{"codex yolo", RunOptions{Tool: tool.ToolCodex, Yolo: true},
			[]string{"--no-daemon", "-c", plain, "--dangerously-bypass-approvals-and-sandbox"}},
		{"claude", RunOptions{Tool: tool.ToolClaude}, []string{"--append-system-prompt", guide.Prompt}},
	} {
		if got := ToolArgs(&tc.o, true); !slices.Equal(got, tc.want) {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}

package tool

import (
	"bytes"
	"slices"
	"strings"
	"testing"
)

const testID = "01a23847-d94f-7631-8ed8-264fea168fcd"

// The resume command line of each tool is the one that was run (docs/design/host-tasks.md section 13.1), with the
// structured output the next resume reads its id from; gemini and shell are refused.
func TestResumeArgsPerTool(t *testing.T) {
	for _, tc := range []struct {
		tool Tool
		want []string
	}{
		{ToolClaude, []string{"-p", "--resume", testID, "use postgres", "--output-format", "stream-json", "--verbose"}},
		{ToolCodex, []string{"exec", "resume", testID, "--json", "use postgres"}},
		{ToolOmp, []string{"-p", "--mode", "json", "-r", testID, "--", "use postgres"}},
	} {
		got, err := ResumeArgs(tc.tool, testID, "use postgres", "")
		if err != nil || !slices.Equal(got, tc.want) || !CanResume(tc.tool) {
			t.Errorf("%s: %q, %v; want %q", tc.tool, got, err, tc.want)
		}
	}
	for _, tl := range []Tool{ToolGemini, ToolShell} {
		if _, err := ResumeArgs(tl, testID, "hi", ""); err == nil || CanResume(tl) {
			t.Errorf("%s: resume offered (%v)", tl, err)
		}
	}
	if err := NoResume(ToolGemini); !strings.Contains(err.Error(), "never run") {
		t.Errorf("the gemini refusal %q does not say it was never run", err)
	}
}

// An id the tool printed is text: only a UUID is ever put on a command line, and text that a tool would read as a
// flag is refused.
func TestResumeArgsRefuseWhatIsNotAnIDOrText(t *testing.T) {
	for _, id := range []string{"", "--dangerously-skip-permissions", testID + " --yolo", strings.ToUpper(testID), testID[:30], "../" + testID, testID + "\n"} {
		if _, err := ResumeArgs(ToolClaude, id, "hi", ""); err == nil {
			t.Errorf("id %q accepted", id)
		}
	}
	if _, err := ResumeArgs(ToolClaude, testID, "--yolo", ""); err == nil || !strings.Contains(err.Error(), "flag") {
		t.Errorf("text that is a flag: %v", err)
	}
}

// omp reads a leading @ as a file to attach and codex exec a subcommand's name as that subcommand, so their text
// follows "--", after every option.
func TestTaskTextIsNeverAnOption(t *testing.T) {
	for _, text := range []string{"@README.md summarise it", "review", "help"} {
		for _, model := range []string{"", "m1"} {
			for _, tc := range []struct {
				name string
				args func() ([]string, error)
			}{
				{"omp", func() ([]string, error) { return PromptArgs(ToolOmp, text, model) }},
				{"codex", func() ([]string, error) { return PromptArgs(ToolCodex, text, model) }},
				{"omp resume", func() ([]string, error) { return ResumeArgs(ToolOmp, testID, text, model) }},
			} {
				got, err := tc.args()
				if err != nil || len(got) < 2 || !slices.Equal(got[len(got)-2:], []string{"--", text}) {
					t.Errorf("%s %q model %q: %q, %v; want the text last, after --", tc.name, text, model, got, err)
					continue
				}
				if i := slices.Index(got, "--model"); model != "" && (i < 0 || i > len(got)-4) {
					t.Errorf("%s %q: --model not before --: %q", tc.name, text, got)
				}
			}
		}
	}
	for _, tl := range []Tool{ToolClaude, ToolCodex, ToolGemini, ToolOmp} {
		if _, err := PromptArgs(tl, "-x", ""); err == nil {
			t.Errorf("%s: a prompt starting with - is taken", tl)
		}
		if _, err := ResumeArgs(tl, testID, "-x", ""); err == nil {
			t.Errorf("%s: a text starting with - is taken", tl)
		}
	}
}

// The first run asks each tool for the structured output its id is read from, and gemini keeps its plain prompt.
func TestPromptArgsAskForStructuredOutput(t *testing.T) {
	for _, tc := range []struct {
		tool Tool
		want []string
	}{
		{ToolClaude, []string{"-p", "fix it", "--output-format", "stream-json", "--verbose"}},
		{ToolCodex, []string{"exec", "--json", "--", "fix it"}},
		{ToolOmp, []string{"-p", "--mode", "json", "--", "fix it"}},
		{ToolGemini, []string{"-p", "fix it"}},
	} {
		if got, err := PromptArgs(tc.tool, "fix it", ""); err != nil || !slices.Equal(got, tc.want) {
			t.Errorf("%s: %q, %v; want %q", tc.tool, got, err, tc.want)
		}
	}
	if _, err := PromptArgs(ToolShell, "fix it", ""); err == nil {
		t.Error("the shell tool takes a prompt")
	}
}

// The id is read from each tool's own output (their real shapes), through any chunking of the stream, and the
// output reaches the destination unchanged.
func TestCaptureReadsEachToolsOutput(t *testing.T) {
	claude := `{"duration_api_ms":1051,"stop_reason":"end_turn","session_id":"` + testID + `","total_cost_usd":0.07,"result":"OK-1"}` + "\n"
	claudeArray := `[{"type":"system","session_id":"11111111-1111-4111-8111-111111111111"},{"type":"result","session_id":"` + testID + `"}]` + "\n"
	codex := `{"type":"thread.started","thread_id":"` + testID + `"}` + "\n" + `{"type":"turn.started"}` + "\n"
	omp := `{"type":"session","version":3,"id":"` + testID + `","cwd":"/work/repo"}` + "\n" + `{"type":"agent_start"}` + "\n"
	for _, tc := range []struct {
		name string
		tool Tool
		out  string
		want string
	}{
		{"claude", ToolClaude, claude, testID},
		{"claude array", ToolClaude, claudeArray, testID},
		{"claude without a final newline", ToolClaude, strings.TrimSuffix(claude, "\n"), testID},
		{"codex", ToolCodex, codex, testID},
		{"omp", ToolOmp, omp, testID},
		{"claude's shape on codex", ToolCodex, claude, ""},
		{"codex's shape on omp", ToolOmp, codex, ""},
		{"an id that is not one", ToolCodex, `{"type":"thread.started","thread_id":"--yolo"}` + "\n", ""},
		{"plain text", ToolClaude, "hello\nworld\n", ""},
		{"a nested event is not the first line's", ToolCodex, `{"type":"item.completed","item":{"type":"thread.started","thread_id":"` + testID + `"}}` + "\n", ""},
	} {
		for _, chunk := range []int{len(tc.out) + 1, 7, 1} {
			var dst bytes.Buffer
			c := NewCapture(tc.tool, &dst)
			for rest := []byte(tc.out); len(rest) > 0; {
				n := min(chunk, len(rest))
				if w, err := c.Write(rest[:n]); err != nil || w != n {
					t.Fatalf("%s: write %d, %v", tc.name, w, err)
				}
				rest = rest[n:]
			}
			if got := c.ID(); got != tc.want || dst.String() != tc.out {
				t.Errorf("%s (chunks of %d): id %q, relayed %d of %d bytes; want id %q and everything relayed", tc.name, chunk, got, dst.Len(), len(tc.out), tc.want)
			}
		}
	}
}

// The first id wins: a later line that looks like the tool's own event cannot replace it, and a line past the cap is
// skipped without stopping the lines after it.
func TestCaptureFirstIDWinsAndLongLinesAreSkipped(t *testing.T) {
	c := NewCapture(ToolOmp, nil)
	_, _ = c.Write([]byte(`{"type":"session","id":"` + testID + `"}` + "\n" + `{"type":"session","id":"22222222-2222-4222-8222-222222222222"}` + "\n"))
	if c.ID() != testID {
		t.Errorf("id %q; want the first", c.ID())
	}
	long := NewCapture(ToolCodex, nil)
	_, _ = long.Write([]byte(`{"type":"x","pad":"`))
	_, _ = long.Write(bytes.Repeat([]byte("a"), maxCaptureLine))
	_, _ = long.Write([]byte("\"}\n" + `{"type":"thread.started","thread_id":"` + testID + `"}` + "\n"))
	if long.ID() != testID {
		t.Errorf("id %q after a line past the cap; want the id on the next line", long.ID())
	}
}

// A model reaches each tool through its own flag, as one argument before the prompt where the tool reads options
// there, on a first run and on a resume; a tool emu knows no model flag of refuses it, and nothing that is not a short
// identifier is ever put on a command line.
func TestModelArgsPerTool(t *testing.T) {
	for _, tc := range []struct {
		tool           Tool
		prompt, resume []string
	}{
		{ToolClaude, []string{"-p", "fix it", "--output-format", "stream-json", "--verbose", "--model", "opus"},
			[]string{"-p", "--resume", testID, "fix it", "--output-format", "stream-json", "--verbose", "--model", "opus"}},
		{ToolCodex, []string{"exec", "--json", "--model", "opus", "--", "fix it"},
			[]string{"exec", "resume", testID, "--json", "--model", "opus", "fix it"}},
		{ToolOmp, []string{"-p", "--mode", "json", "--model", "opus", "--", "fix it"},
			[]string{"-p", "--mode", "json", "-r", testID, "--model", "opus", "--", "fix it"}},
	} {
		if got, err := PromptArgs(tc.tool, "fix it", "opus"); err != nil || !slices.Equal(got, tc.prompt) {
			t.Errorf("%s prompt: %q, %v; want %q", tc.tool, got, err, tc.prompt)
		}
		if got, err := ResumeArgs(tc.tool, testID, "fix it", "opus"); err != nil || !slices.Equal(got, tc.resume) {
			t.Errorf("%s resume: %q, %v; want %q", tc.tool, got, err, tc.resume)
		}
	}
	if _, err := PromptArgs(ToolGemini, "fix it", "pro"); err == nil || !strings.Contains(err.Error(), "no model") {
		t.Errorf("gemini with a model: %v", err)
	}
	for _, m := range []string{"--yolo", "-m", "a b", "opus;rm", "$(id)", "a\nb", "opus\"", "", strings.Repeat("a", 65), ".hidden"} {
		if _, err := ParseModel(m); err == nil {
			t.Errorf("model %q accepted", m)
		}
	}
	for _, m := range []string{"opus", "claude-opus-4-5", "gpt-5.2", "openai/gpt-5.2", "o3:high"} {
		if _, err := ParseModel(m); err != nil {
			t.Errorf("model %q refused: %v", m, err)
		}
	}
	if _, err := PromptArgs(ToolClaude, "fix it", "--yolo"); err == nil {
		t.Error("a flag-shaped model reached the arguments")
	}
}

package tool

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/jpease/emu/internal/sys"
)

// Lines of real runs, cut to the fields around what is read (claude 2.1.352, codex 0.179.0, omp 19.8.10): a message,
// a shell call and its output, a last message.
const (
	claudeRun = `{"type":"system","subtype":"hook_started","hook_name":"SessionStart:startup","session_id":"` + testID + `"}
{"type":"system","subtype":"init","cwd":"/work/repo","session_id":"` + testID + `","tools":["Task","Bash"]}
{"type":"assistant","message":{"role":"assistant","content":[{"type":"thinking","thinking":"","signature":"CAQS"}]},"parent_tool_use_id":null,"session_id":"` + testID + `"}
{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"Reading it now."}]},"session_id":"` + testID + `"}
{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","id":"toolu_01","name":"Bash","input":{"command":"cat a.txt"}}]},"session_id":"` + testID + `"}
{"type":"rate_limit_event","rate_limit_info":{"status":"allowed"},"session_id":"` + testID + `"}
{"type":"user","message":{"role":"user","content":[{"tool_use_id":"toolu_01","type":"tool_result","content":"SECRET OUTPUT","is_error":true}]},"session_id":"` + testID + `"}
{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"Done."}]},"session_id":"` + testID + `"}
`
	codexRun = `{"type":"thread.started","thread_id":"` + testID + `"}
{"type":"item.completed","item":{"id":"item_0","type":"error","message":"deprecated"}}
{"type":"turn.started"}
{"type":"item.completed","item":{"id":"item_2","type":"agent_message","text":"Reading it now."}}
{"type":"item.started","item":{"id":"item_3","type":"tool_call","tool":"exec"}}
{"type":"item.started","item":{"id":"item_4","type":"command_execution","command":"cat a.txt","aggregated_output":"","exit_code":null,"status":"in_progress"}}
{"type":"item.completed","item":{"id":"item_4","type":"command_execution","command":"cat a.txt","aggregated_output":"SECRET OUTPUT","exit_code":0,"status":"completed"}}
{"type":"item.completed","item":{"id":"item_3","type":"tool_call","tool":"exec"}}
{"type":"item.completed","item":{"id":"item_7","type":"agent_message","text":"Done."}}
`
	ompRun = `{"type":"session","version":3,"id":"` + testID + `","cwd":"/work/repo"}
{"type":"message_end","message":{"role":"user","content":[{"type":"text","text":"the prompt"}]}}
{"type":"message_update","assistantMessageEvent":{"type":"text_delta","contentIndex":0,"delta":"Read"}}
{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"Reading it now."},{"type":"toolCall","id":"toolu_01","name":"bash","arguments":{"command":"cat a.txt"}}],"stopReason":"toolUse"}}
{"type":"tool_execution_start","toolCallId":"toolu_01","toolName":"bash","args":{"command":"cat a.txt"}}
{"type":"tool_execution_end","toolCallId":"toolu_01","toolName":"bash","result":{"content":[{"type":"text","text":"SECRET OUTPUT"}]}}
{"type":"message_end","message":{"role":"toolResult","toolName":"bash","content":[{"type":"text","text":"SECRET OUTPUT"}]}}
{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"Done."}],"stopReason":"stop"}}
`
)

// Each tool's messages and tool calls are read in order, once each, without thinking, the prompt or a call's output.
func TestCaptureActivityReadsMessagesAndToolCalls(t *testing.T) {
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		tool             Tool
		out, name, input string
	}{
		{ToolClaude, claudeRun, "Bash", `{"command":"cat a.txt"}`},
		{ToolCodex, codexRun, "command_execution", "cat a.txt"},
		{ToolOmp, ompRun, "bash", `{"command":"cat a.txt"}`},
	} {
		c := NewCapture(tc.tool, nil)
		c.now = func() time.Time { return now }
		_, _ = c.Write([]byte(tc.out))
		got, seen := c.Activity()
		want := []string{"message||Reading it now.", "tool|" + tc.name + "|" + tc.input, "message||Done."}
		if len(got) != len(want) || seen != len(want) {
			t.Fatalf("%s: %d events of %d seen: %+v; want %q", tc.tool, len(got), seen, got, want)
		}
		for i, e := range got {
			if s := e.Kind + "|" + e.Tool + "|" + e.Text; s != want[i] || e.Truncated || !e.At.Equal(now) {
				t.Errorf("%s event %d: %+v; want %q at %v", tc.tool, i, e, want[i], now)
			}
		}
	}
}

// The other codex tool items name their tool and what it was asked, and one that prints only its end is kept.
func TestCaptureActivityOfCodexItems(t *testing.T) {
	c := NewCapture(ToolCodex, nil)
	_, _ = c.Write([]byte(`{"type":"item.completed","item":{"id":"1","type":"file_change","changes":[{"path":"a.go","kind":"add"}]}}
{"type":"item.started","item":{"id":"2","type":"mcp_tool_call","server":"docs","tool":"search","arguments":{"q":"x"}}}
{"type":"item.started","item":{"id":"3","type":"web_search","query":"go flock"}}
{"type":"item.completed","item":{"id":"4","type":"reasoning","text":"hmm"}}
`))
	got, _ := c.Activity()
	want := []string{`file_change [{"path":"a.go","kind":"add"}]`, `docs/search {"q":"x"}`, "web_search go flock"}
	if len(got) != len(want) {
		t.Fatalf("%+v; want %q", got, want)
	}
	for i, e := range got {
		if e.Tool+" "+e.Text != want[i] {
			t.Errorf("event %d: %+v; want %q", i, e, want[i])
		}
	}
}

// The bounds hold against one very large event, many events, and characters that are written out longer than they are.
func TestCaptureActivityIsBoundedAndSanitized(t *testing.T) {
	message := func(text string) string {
		b, _ := json.Marshal(text)
		return `{"type":"assistant","message":{"content":[{"type":"text","text":` + string(b) + `}]}}` + "\n"
	}
	c := NewCapture(ToolClaude, nil)
	_, _ = c.Write([]byte(message("a\x1b[31mred\x00\nb\u200bc\u202ed\u009b")))
	if got, _ := c.Activity(); len(got) != 1 || got[0].Text != `a[31mred\nb<U+200B>c<U+202E>d<U+009B>` {
		t.Errorf("sanitized %+v", got)
	}
	_, _ = c.Write([]byte(message(strings.Repeat("é", 1<<20)) + message(strings.Repeat("\u200b", MaxEventText))))
	_, _ = c.Write([]byte(`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"` + strings.Repeat("N", 1<<20) + `","input":{"x":"` + strings.Repeat("y", 1<<20) + `"}}]}}` + "\n"))
	got, _ := c.Activity()
	if len(got) != 4 {
		t.Fatalf("%d events; want 4", len(got))
	}
	for _, e := range got[1:] {
		if !e.Truncated || len(e.Text) > MaxEventText || len(e.Text) < MaxEventText-1 || len(e.Tool) > MaxEventTool || !utf8.ValidString(e.Text) {
			t.Errorf("a large event kept %d bytes of text and %d of a name, truncated %v", len(e.Text), len(e.Tool), e.Truncated)
		}
	}
	for i := range 3 * MaxEvents {
		_, _ = c.Write([]byte(message(fmt.Sprint("m", i))))
	}
	got, seen := c.Activity()
	if len(got) != MaxEvents || got[MaxEvents-1].Text != fmt.Sprint("m", 3*MaxEvents-1) || seen != 4+3*MaxEvents {
		t.Errorf("%d events of %d, the last %q; want the latest %d", len(got), seen, got[len(got)-1].Text, MaxEvents)
	}
	// A line past maxCaptureLine is skipped whole, and the next one is read.
	_, _ = c.Write([]byte(message(strings.Repeat("z", maxCaptureLine)) + message("after")))
	if got, _ := c.Activity(); got[MaxEvents-1].Text != "after" || got[MaxEvents-2].Text != fmt.Sprint("m", 3*MaxEvents-1) {
		t.Errorf("after an oversized line the tail ends %+v", got[MaxEvents-2:])
	}
}

// The id is handed over once, from the first event, before the turn ends. The result a stream ends with gives the same
// id and cause as the one object of claude's json format did, and a tool's own is_error is no provider error.
func TestCaptureHandsOverTheIDFromTheFirstEvent(t *testing.T) {
	for _, tc := range []struct {
		tool Tool
		out  string
	}{{ToolClaude, claudeRun}, {ToolCodex, codexRun}, {ToolOmp, ompRun}} {
		c := NewCapture(tc.tool, nil)
		var ids []string
		c.OnID = func(id string) { ids = append(ids, id) }
		first, rest, _ := strings.Cut(tc.out, "\n")
		_, _ = c.Write([]byte(first + "\n"))
		if len(ids) != 1 || ids[0] != testID {
			t.Errorf("%s: after the first event the ids handed over are %q; want %s", tc.tool, ids, testID)
		}
		_, _ = c.Write([]byte(rest))
		if len(ids) != 1 || c.ID() != testID || c.Failure() != (Failure{}) {
			t.Errorf("%s: at the end ids %q, id %q, failure %+v", tc.tool, ids, c.ID(), c.Failure())
		}
	}
	c := NewCapture(ToolClaude, nil)
	_, _ = c.Write([]byte(claudeRun + `{"type":"system","subtype":"api_retry","session_id":"` + testID + `"}
{"type":"assistant","message":{"content":[{"type":"text","text":"API Error: Request rejected (429)"}]},"session_id":"` + testID + `"}
{"type":"result","subtype":"success","is_error":true,"api_error_status":429,"result":"API Error: Request rejected (429) · slow down","session_id":"` + testID + `"}
`))
	if c.ID() != testID || c.Failure() != (Failure{Cause: CauseRateLimit}) {
		t.Errorf("a stream that ended on a 429: id %q, failure %+v", c.ID(), c.Failure())
	}
}

// FuzzActivity: whatever a session prints, its activity stays within the bounds and holds no character Sanitize drops
// or writes out.
func FuzzActivity(f *testing.F) {
	for _, s := range []string{claudeRun, codexRun, ompRun, "{", "[]", "null", `{"type":"assistant","message":{"content":"x"}}`,
		"{\"type\":\"tool_execution_start\",\"toolName\":\"\x1b\u202e\",\"args\":\"\xff\u200b\"}"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, out string) {
		for _, tl := range []Tool{ToolClaude, ToolCodex, ToolOmp} {
			c := NewCapture(tl, nil)
			_, _ = c.Write([]byte(out + "\n"))
			events, _ := c.Activity()
			if len(events) > MaxEvents {
				t.Errorf("%s: %d events", tl, len(events))
			}
			for _, e := range events {
				if len(e.Text) > MaxEventText || len(e.Tool) > MaxEventTool || sys.SanitizeLine(e.Text) != e.Text || sys.SanitizeLine(e.Tool) != e.Tool {
					t.Errorf("%s: unbounded or unsanitized event %+v", tl, e)
				}
			}
		}
	})
}

package tool

import (
	"testing"
	"time"
)

// The provider error a session ended on is read from each tool's own output (their real shapes), through any chunking
// of the stream: the last error wins, an event that shows the session went on past it clears it, and an error that is
// not a provider's rate limit or failure is no cause.
func TestCaptureReadsTheProviderErrorASessionEndedOn(t *testing.T) {
	now := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	const (
		omp429 = `{"type":"message_end","message":{"role":"assistant","stopReason":"error","errorMessage":"429 {\"type\":\"error\",\"error\":{\"type\":\"rate_limit_error\"}}"}}` + "\n"
		ompEnd = `{"type":"auto_retry_end","success":false,"attempt":0,"finalError":"Provider requested 7952000ms wait, exceeds retry.maxDelayMs (300000ms). Original error: 429 rate_limit_error"}` + "\n"
		ompOK  = `{"type":"message_end","message":{"role":"assistant","stopReason":"stop","content":[{"type":"text","text":"done, no \"stopReason\":\"error\" here"}]}}` + "\n"
	)
	for _, tc := range []struct {
		name string
		tool Tool
		out  string
		want Failure
	}{
		{"omp: the failed turn, then the retry's end with the wait", ToolOmp, omp429 + ompEnd,
			Failure{CauseRateLimit, now.Add(7952 * time.Second)}},
		{"omp: the retry's end first", ToolOmp, ompEnd + omp429, Failure{CauseRateLimit, now.Add(7952 * time.Second)}},
		{"omp: a retry that succeeded", ToolOmp, omp429 + `{"type":"auto_retry_end","success":true,"attempt":1}` + "\n" + ompOK, Failure{}},
		{"omp: a later turn that did not fail", ToolOmp, omp429 + ompOK, Failure{}},
		{"omp: overloaded", ToolOmp, `{"type":"message_end","message":{"role":"assistant","stopReason":"error","errorMessage":"529 overloaded_error: Overloaded"}}` + "\n",
			Failure{Cause: CauseProvider}},
		{"omp: the last error is not a provider's", ToolOmp, omp429 + `{"type":"message_end","message":{"role":"assistant","stopReason":"error","errorMessage":"tool runner crashed"}}` + "\n",
			Failure{}},
		{"omp: a user message is not the assistant's", ToolOmp, omp429 + `{"type":"message_end","message":{"role":"user","content":"hi"}}` + "\n",
			Failure{Cause: CauseRateLimit}},
		{"claude: a 429 result", ToolClaude, `{"type":"result","subtype":"success","is_error":true,"api_error_status":429,"result":"API Error: Request rejected (429)","session_id":"` + testID + `"}` + "\n",
			Failure{Cause: CauseRateLimit}},
		{"claude: the usage limit with its reset", ToolClaude, `{"type":"result","subtype":"success","is_error":true,"result":"Claude AI usage limit reached|1797253200"}` + "\n",
			Failure{CauseRateLimit, time.Unix(1797253200, 0).UTC()}},
		{"claude: overloaded", ToolClaude, `{"type":"result","is_error":true,"api_error_status":529,"result":"API Error: Repeated 529 Overloaded errors"}` + "\n",
			Failure{Cause: CauseProvider}},
		{"claude: an array of events", ToolClaude, `[{"type":"system"},{"type":"result","is_error":true,"api_error_status":429,"result":"x"}]` + "\n",
			Failure{Cause: CauseRateLimit}},
		{"claude: a result that is no error", ToolClaude, `{"type":"result","is_error":false,"result":"the rate limit code is done"}` + "\n", Failure{}},
		{"claude: an error that is not a provider's", ToolClaude, `{"type":"result","subtype":"error_max_turns","is_error":true}` + "\n", Failure{}},
		{"codex: the usage limit", ToolCodex, `{"type":"thread.started","thread_id":"` + testID + `"}` + "\n" +
			`{"type":"turn.failed","error":{"message":"You've hit your usage limit. Upgrade to Pro, or try again at 3:04 PM."}}` + "\n",
			Failure{Cause: CauseRateLimit}},
		{"codex: retries exhausted on a 503, with a wait", ToolCodex, `{"type":"error","message":"exceeded retry limit, last status: 503 Service Unavailable; try again in 20s"}` + "\n",
			Failure{CauseProvider, now.Add(20 * time.Second)}},
		{"codex: a turn that completed after an error", ToolCodex, `{"type":"error","message":"stream error: 429 Too Many Requests"}` + "\n" + `{"type":"turn.completed","usage":{}}` + "\n",
			Failure{}},
		{"codex: an item that failed is not the turn", ToolCodex, `{"type":"item.completed","item":{"type":"error","message":"429"}}` + "\n", Failure{}},
		{"gemini prints nothing emu reads", ToolGemini, omp429, Failure{}},
	} {
		for _, chunk := range []int{len(tc.out) + 1, 5, 1} {
			c := NewCapture(tc.tool, nil)
			c.now = func() time.Time { return now }
			for rest := []byte(tc.out); len(rest) > 0; {
				n := min(chunk, len(rest))
				_, _ = c.Write(rest[:n])
				rest = rest[n:]
			}
			if got := c.Failure(); got != tc.want {
				t.Errorf("%s (chunks of %d): %+v; want %+v", tc.name, chunk, got, tc.want)
			}
		}
	}
}

// The id and the failure are read from the same stream: the failure is still read after the id is found, and the id
// still found on a line the failure reading decodes.
func TestCaptureReadsTheIDAndTheFailureTogether(t *testing.T) {
	c := NewCapture(ToolClaude, nil)
	_, _ = c.Write([]byte(`{"type":"result","is_error":true,"api_error_status":429,"result":"x","session_id":"` + testID + `"}`))
	if c.ID() != testID || c.Failure().Cause != CauseRateLimit {
		t.Errorf("id %q, failure %+v; want both from the one result line without a newline", c.ID(), c.Failure())
	}
}

// A retry time is kept only when the text gives one within a week of now, rounded up to the second; a reset in the
// past, a wait past a week, or a number that is not a wait gives none.
func TestRetryTime(t *testing.T) {
	now := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		text string
		want time.Time
	}{
		{"Provider requested 1500ms wait, exceeds retry.maxDelayMs", now.Add(2 * time.Second)},
		{"Retry requires 600000ms wait", now.Add(10 * time.Minute)},
		{"Provider requested 999999999999ms wait", time.Time{}},
		{"usage limit reached|" + "1797253200", time.Unix(1797253200, 0).UTC()},
		{"usage limit reached|1700000000", time.Time{}},
		{"Please try again in 1.5 minutes", now.Add(90 * time.Second)},
		{"retry after 2 hours", now.Add(2 * time.Hour)},
		{"try again in 9999 hours", time.Time{}},
		{`{"retry_after": 30}`, now.Add(30 * time.Second)},
		{"Retry-After: 45", now.Add(45 * time.Second)},
		{"rate limited; try again at 3:04 PM", time.Time{}},
		{"429 Too Many Requests", time.Time{}},
	} {
		if got := retryTime(tc.text, now); !got.Equal(tc.want) {
			t.Errorf("retryTime(%q) = %v; want %v", tc.text, got, tc.want)
		}
	}
}

// The causes: a provider's rate or usage limit, or its failure or overload; nothing else, and a status code only as a
// number of its own.
func TestClassify(t *testing.T) {
	now := time.Now()
	for _, tc := range []struct{ text, want string }{
		{"429 rate_limit_error", CauseRateLimit},
		{"You've hit your usage limit.", CauseRateLimit},
		{"RESOURCE_EXHAUSTED: quota", CauseRateLimit},
		{"Too Many Requests", CauseRateLimit},
		{"529 overloaded_error", CauseProvider},
		{"502 Bad Gateway", CauseProvider},
		{"We're currently experiencing high demand", CauseProvider},
		{"read 4290 bytes", ""},
		{"the file has 500 lines, 429 of them tests", ""},
		{"API Error: Request rejected (429)", CauseRateLimit},
		{"upstream returned status: 503", CauseProvider},
		{`{"error":{"code":503}}`, CauseProvider},
		{"exit status 1", ""},
		{"Invalid API key", ""},
		{"context window exceeded", ""},
	} {
		if got := classify(tc.text, now).Cause; got != tc.want {
			t.Errorf("classify(%q) = %q; want %q", tc.text, got, tc.want)
		}
	}
}

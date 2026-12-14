package tool

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// The causes a Failure names: the model provider refused the session's requests for its rate or usage limit
// (HTTP 429), or it failed or was overloaded (HTTP 500, 502, 503, 504 or 529).
const (
	CauseRateLimit = "rate-limit"
	CauseProvider  = "provider-error"
)

// Failure is the model provider's error a session's structured output ended on (DECISIONS D-281): Cause is
// CauseRateLimit or CauseProvider, "" for none, and RetryAt is when the output said the provider takes requests again,
// in UTC to the second; zero when it did not say. It is read from text the session printed, so a session can forge
// it: it names a cause and nothing decides on it.
type Failure struct {
	Cause   string
	RetryAt time.Time
}

// maxRetryWait bounds the retry time a Failure keeps: a provider's longest usage window is a week. A time past it,
// or before the output was read, is not kept.
const maxRetryWait = 7 * 24 * time.Hour

// The provider's words for its rate or usage limit, and for a failure or overload on its side. A status code counts
// only where a status stands: at the start of the text, in parentheses, or after "status", "http", "error" or "code"
// (so "the file has 500 lines" is no provider error).
var (
	rateLimitText = regexp.MustCompile(`(?i)rate[ _-]?limit|too many requests|usage[ _-]?limit|resource[ _-]?exhausted|` + statusAt + `429\b`)
	providerText  = regexp.MustCompile(`(?i)overloaded|internal server error|service unavailable|bad gateway|gateway timeout|high demand|\bapi_error\b|` + statusAt + `(?:500|502|503|504|529)\b`)
)

// statusAt is where a bare status code counts in rateLimitText and providerText.
const statusAt = `(?:^\s*|\(|\b(?:status|http|error|code)[\s:=_"]*)`

// The retry times the tools print. omp's fail-fast end of a retry: "Provider requested 7952000ms wait, exceeds
// retry.maxDelayMs (300000ms)" ("Retry requires" when the wait is its own backoff). claude's usage limit: "usage limit
// reached|1767225600" (Unix seconds). A provider's message: "try again in 20s", "retry after 1.5 minutes",
// "retry_after": 30 (seconds).
var (
	ompWait       = regexp.MustCompile(`(?i)(?:provider requested|retry requires) (\d{1,15}) ?ms wait`)
	claudeResetAt = regexp.MustCompile(`(?i)usage limit reached\|(\d{9,11})\b`)
	retryIn       = regexp.MustCompile(`(?i)(?:try again|retry) (?:in|after) (\d{1,9}(?:\.\d{1,3})?) ?(ms|milliseconds?|s|secs?|seconds?|m|mins?|minutes?|h|hrs?|hours?)\b`)
	retryAfter    = regexp.MustCompile(`(?i)retry[-_ ]after\W{1,4}(\d{1,9})\b`)
)

// unitOf is the duration of one of retryIn's units.
func unitOf(u string) time.Duration {
	switch u = strings.ToLower(u); {
	case u == "ms" || strings.HasPrefix(u, "milli"):
		return time.Millisecond
	case strings.HasPrefix(u, "s"):
		return time.Second
	case strings.HasPrefix(u, "m"):
		return time.Minute
	}
	return time.Hour
}

// classify is the Failure error text names at now: its cause, "" when the text is not a provider's rate limit or
// failure, and the retry time it gives.
func classify(text string, now time.Time) Failure {
	var f Failure
	switch {
	case rateLimitText.MatchString(text):
		f.Cause = CauseRateLimit
	case providerText.MatchString(text):
		f.Cause = CauseProvider
	default:
		return f
	}
	f.RetryAt = retryTime(text, now)
	return f
}

// classifyStatus is the Failure of an HTTP status the tool reported with error text, the status taking precedence.
func classifyStatus(status int, text string, now time.Time) Failure {
	f := classify(text, now)
	switch status {
	case 429:
		f.Cause = CauseRateLimit
	case 500, 502, 503, 504, 529:
		f.Cause = CauseProvider
	}
	if f.Cause != "" && f.RetryAt.IsZero() {
		f.RetryAt = retryTime(text, now)
	}
	return f
}

// retryTime is when text says to retry, counted from now; zero when it says nothing, or names a time before now or
// past maxRetryWait.
func retryTime(text string, now time.Time) time.Time {
	var at time.Time
	if m := ompWait.FindStringSubmatch(text); m != nil {
		ms, _ := strconv.ParseInt(m[1], 10, 64)
		at = now.Add(time.Duration(min(ms, int64(maxRetryWait/time.Millisecond)+1)) * time.Millisecond)
	} else if m := claudeResetAt.FindStringSubmatch(text); m != nil {
		sec, _ := strconv.ParseInt(m[1], 10, 64)
		at = time.Unix(sec, 0)
	} else if m := retryIn.FindStringSubmatch(text); m != nil {
		n, _ := strconv.ParseFloat(m[1], 64)
		if d := n * float64(unitOf(m[2])); d <= float64(maxRetryWait) {
			at = now.Add(time.Duration(d))
		}
	} else if m := retryAfter.FindStringSubmatch(text); m != nil {
		sec, _ := strconv.ParseInt(m[1], 10, 64)
		at = now.Add(time.Duration(sec) * time.Second)
	}
	if at.IsZero() || at.Before(now) || at.Sub(now) > maxRetryWait {
		return time.Time{}
	}
	// Round up: a retry a moment early is refused again.
	if r := at.Truncate(time.Second); !r.Equal(at) {
		at = r.Add(time.Second)
	}
	return at.UTC()
}

// The markers a line must hold for parseFailure to decode it, per tool: most lines are none of these events, and some
// (a message's whole text) are long.
var (
	claudeMarker    = []byte(`"is_error"`)
	codexMarkers    = [][]byte{[]byte(`"turn.failed"`), []byte(`"turn.completed"`), []byte(`"error"`)}
	ompRetryEnd     = []byte(`"auto_retry_end"`)
	ompMessageEnd   = []byte(`"message_end"`)
	ompErrorStopped = []byte(`"stopReason":"error"`)
)

// parseFailure reads one line of t's output for the provider's error the session ended on: the last such error wins,
// and an event that shows the session went on past it (a later result, turn or retry that succeeded) clears it.
//   - claude prints one result (`--output-format json`): with is_error, its api_error_status and result text.
//   - codex prints `turn.failed` (error.message) and `error` (message) events; `turn.completed` clears.
//   - omp prints `auto_retry_end` (success, finalError, which carries a fail-fast wait) and `message_end` of the
//     assistant (stopReason error, errorMessage); a retry that succeeded or an assistant message that did not fail
//     clears.
func (c *Capture) parseFailure(line []byte) {
	var (
		f  Failure
		ok bool
	)
	switch c.tool {
	case ToolClaude:
		f, ok = claudeFailure(line, c.now())
	case ToolCodex:
		f, ok = codexFailure(line, c.now())
	case ToolOmp:
		f, ok = ompFailure(line, c.now(), c.failure)
	}
	if ok {
		c.failure = f
	}
}

// claudeFailure is the failure claude's result line records at now; ok false for a line that is not its result.
func claudeFailure(line []byte, now time.Time) (Failure, bool) {
	if !bytes.Contains(line, claudeMarker) {
		return Failure{}, false
	}
	r, ok := claudeResult(line)
	if !ok || !r.IsError {
		return Failure{}, ok
	}
	return classifyStatus(r.APIErrorStatus, r.Result, now), true
}

// codexFailure is the failure a codex event records at now; ok false for a line that is no turn's end or error.
func codexFailure(line []byte, now time.Time) (Failure, bool) {
	if !containsAny(line, codexMarkers) {
		return Failure{}, false
	}
	var ev struct {
		Type    string `json:"type"`
		Message string `json:"message"`
		Error   struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(line, &ev) != nil {
		return Failure{}, false
	}
	switch ev.Type {
	case "turn.completed":
		return Failure{}, true
	case "turn.failed":
		return classify(ev.Error.Message, now), true
	case "error":
		return classify(ev.Message, now), true
	}
	return Failure{}, false
}

// ompFailure is the failure an omp event records at now, prev being the one recorded before it; ok false for a line
// that is no retry's end or assistant message's end.
func ompFailure(line []byte, now time.Time, prev Failure) (Failure, bool) {
	retryEnd := bytes.Contains(line, ompRetryEnd)
	if !retryEnd && !bytes.Contains(line, ompMessageEnd) {
		return Failure{}, false
	}
	if !retryEnd && !bytes.Contains(line, ompErrorStopped) {
		return Failure{}, ompAssistantEnd(line)
	}
	var ev struct {
		Type       string `json:"type"`
		Success    bool   `json:"success"`
		FinalError string `json:"finalError"`
		Message    struct {
			Role         string `json:"role"`
			StopReason   string `json:"stopReason"`
			ErrorMessage string `json:"errorMessage"`
		} `json:"message"`
	}
	switch {
	case json.Unmarshal(line, &ev) != nil:
		return Failure{}, false
	case ev.Type == "auto_retry_end" && ev.Success:
		return Failure{}, true
	case ev.Type == "auto_retry_end":
		return classify(ev.FinalError, now), true
	case ev.Type != "message_end" || ev.Message.Role != "assistant":
		return Failure{}, false
	case ev.Message.StopReason != "error":
		return Failure{}, true
	}
	f := classify(ev.Message.ErrorMessage, now)
	// The failed turn's message and the retry's end name the same error, in either order; only the end carries the
	// wait.
	if f.Cause != "" && f.Cause == prev.Cause && f.RetryAt.IsZero() {
		f.RetryAt = prev.RetryAt
	}
	return f, true
}

// ompAssistantEnd reports whether line is the end of an assistant message, decoding only its type and role, not its
// text.
func ompAssistantEnd(line []byte) bool {
	var head struct {
		Type    string `json:"type"`
		Message struct {
			Role string `json:"role"`
		} `json:"message"`
	}
	return json.Unmarshal(line, &head) == nil && head.Type == "message_end" && head.Message.Role == "assistant"
}

// claudeEvent is the part of claude's result parseFailure reads.
type claudeEvent struct {
	Type           string `json:"type"`
	IsError        bool   `json:"is_error"`
	APIErrorStatus int    `json:"api_error_status"`
	Result         string `json:"result"`
}

// claudeResult is claude's result: the one object it prints, or the result event of an array of events.
func claudeResult(line []byte) (claudeEvent, bool) {
	if line[0] == '{' {
		var ev claudeEvent
		return ev, json.Unmarshal(line, &ev) == nil && (ev.Type == "" || ev.Type == "result")
	}
	var evs []claudeEvent
	if json.Unmarshal(line, &evs) != nil {
		return claudeEvent{}, false
	}
	for i := len(evs) - 1; i >= 0; i-- {
		if evs[i].Type == "result" {
			return evs[i], true
		}
	}
	return claudeEvent{}, false
}

func containsAny(b []byte, subs [][]byte) bool {
	for _, s := range subs {
		if bytes.Contains(b, s) {
			return true
		}
	}
	return false
}

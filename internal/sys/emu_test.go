package sys

import (
	"testing"
	"time"
)

func TestParseTimeout(t *testing.T) {
	ok := []struct {
		in   string
		want time.Duration
	}{
		{"90m", 90 * time.Minute}, {"8h", 8 * time.Hour}, {"30s", 30 * time.Second}, {"45", 45 * time.Second}, {"1s", time.Second},
	}
	for _, c := range ok {
		if got, err := ParseTimeout(c.in); err != nil || got.Duration() != c.want {
			t.Errorf("ParseTimeout(%q) = %v, %v; want %v", c.in, got, err, c.want)
		}
	}
	for _, bad := range []string{"", "h", "0", "0s", "0m", "00h", "1d", "-5m", "1.5h", "soon", "9999999999999999h"} {
		if got, err := ParseTimeout(bad); err == nil {
			t.Errorf("ParseTimeout(%q) = %v; want an error", bad, got)
		}
	}
}

func TestTimeoutString(t *testing.T) {
	for in, want := range map[string]string{"8h": "8h", "90m": "90m", "120m": "2h", "45": "45s", "90s": "90s", "60s": "1m"} {
		if got, _ := ParseTimeout(in); got.String() != want {
			t.Errorf("ParseTimeout(%q).String() = %q, want %q", in, got, want)
		}
	}
}

func TestParseMem(t *testing.T) {
	ok := []struct {
		in     string
		mib    int64
		docker string
	}{
		{"8g", 8192, "8192m"}, {"6144m", 6144, "6144m"}, {"10G", 10240, "10240m"}, {"512", 512, "512m"}, {"1t", 1 << 20, "1048576m"},
	}
	for _, c := range ok {
		got, err := ParseMem(c.in)
		if err != nil || got.MiB() != c.mib || got.Docker() != c.docker {
			t.Errorf("ParseMem(%q) = %v, %v; want %d MiB, %q", c.in, got, err, c.mib, c.docker)
		}
	}
	for _, bad := range []string{"", "0", "0g", "00m", "lots", "1.5g", "-1g", "g", "9999999999t"} {
		if got, err := ParseMem(bad); err == nil {
			t.Errorf("ParseMem(%q) = %v; want an error", bad, got)
		}
	}
}

// Text from the sandbox (commit subjects, file names) is untrusted: terminal escapes must not survive.
func TestSanitizeStripsEscapes(t *testing.T) {
	in := "ok\ttab\nline\x1b[31mred\x07\x00\x7f\r"
	if got, want := Sanitize(in), "ok\ttab\nline[31mred"; got != want {
		t.Errorf("sanitize = %q, want %q", got, want)
	}
}

func TestSanitizeAndSanitizeLine(t *testing.T) {
	for _, tc := range []struct{ name, in, line, block string }{
		{"plain", "a b", "a b", "a b"},
		{"newline tab", "a\nb\tc", `a\nb\tc`, "a\nb\tc"},
		{"carriage return", "a\rb", `a\rb`, "ab"},
		{"controls", "a\x00\x1b\x7fb", "ab", "ab"},
		{"C1", "a\u0085b", "a<U+0085>b", "a<U+0085>b"},
		{"zero-width", "a\u200b\u200c\u200d\u2060\u2064b", "a<U+200B><U+200C><U+200D><U+2060><U+2064>b", ""},
		{"BOM", "\ufeffa", "<U+FEFF>a", ""},
		{"soft hyphen", "a\u00adb", "a<U+00AD>b", ""},
		{"bidi", "a\u202eb\u2066", "a<U+202E>b<U+2066>", ""},
		{"line and paragraph separators", "a\u2028b\u2029", "a<U+2028>b<U+2029>", ""},
		{"tag block", "a\U000E0001\U000E0041\U000E007Fb", "a<U+E0001><U+E0041><U+E007F>b", ""},
		{"variation selectors", "a\ufe0f\U000E0100b", "a<U+FE0F><U+E0100>b", ""},
		{"fillers", "\u115f\u1160\u3164\uffa0", "<U+115F><U+1160><U+3164><U+FFA0>", ""},
		{"combining grapheme joiner and mongolian vowel separator", "\u034f\u180e", "<U+034F><U+180E>", ""},
		{"noncharacters", "\ufdd0\ufdef\ufffe\uffff\U0001FFFF\U0010FFFE", "<U+FDD0><U+FDEF><U+FFFE><U+FFFF><U+1FFFF><U+10FFFE>", ""},
		{"ordinary non-ASCII", "héllo 日本 😀 \u00a0", "héllo 日本 😀 \u00a0", "héllo 日本 😀 \u00a0"},
	} {
		if got := SanitizeLine(tc.in); got != tc.line {
			t.Errorf("%s: SanitizeLine = %q, want %q", tc.name, got, tc.line)
		}
		block := tc.block
		if block == "" {
			block = tc.line
		}
		if got := Sanitize(tc.in); got != block {
			t.Errorf("%s: Sanitize = %q, want %q", tc.name, got, block)
		}
	}
}

// C1 controls (U+009B is an 8-bit CSI) act like ESC sequences on some terminals; bidi overrides make a diff read
// differently from what it does (Trojan Source). Both are shown, not obeyed.
func TestSanitizeShowsC1AndBidi(t *testing.T) {
	in := "a\u009b31mb\u202ec\u2066d"
	if got, want := Sanitize(in), "a<U+009B>31mb<U+202E>c<U+2066>d"; got != want {
		t.Errorf("sanitize = %q, want %q", got, want)
	}
}

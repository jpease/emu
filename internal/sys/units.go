package sys

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
)

var Digits = regexp.MustCompile(`^[0-9]+$`)

// Timeout is a session time limit, always positive.
type Timeout time.Duration

// ParseTimeout parses 90m, 8h, 30s or a bare number of seconds, and rejects zero.
func ParseTimeout(s string) (Timeout, error) {
	unit, num := time.Second, s
	switch {
	case strings.HasSuffix(s, "h"):
		unit, num = time.Hour, strings.TrimSuffix(s, "h")
	case strings.HasSuffix(s, "m"):
		unit, num = time.Minute, strings.TrimSuffix(s, "m")
	case strings.HasSuffix(s, "s"):
		num = strings.TrimSuffix(s, "s")
	}
	n, err := strconv.ParseInt(num, 10, 64)
	if !Digits.MatchString(num) || err != nil || n == 0 || n > int64(math.MaxInt64/unit) {
		return 0, Errorf("bad duration: %s (use e.g. 90m, 8h)", s)
	}
	return Timeout(time.Duration(n) * unit), nil
}

// Duration is the limit as a time.Duration.
func (t Timeout) Duration() time.Duration { return time.Duration(t) }

// Seconds is the limit in whole seconds, rounded down.
func (t Timeout) Seconds() int64 { return int64(time.Duration(t) / time.Second) }

// String formats whole hours as "8h", whole minutes as "90m" and anything else in seconds.
func (t Timeout) String() string {
	switch d := time.Duration(t); {
	case d%time.Hour == 0:
		return fmt.Sprintf("%dh", d/time.Hour)
	case d%time.Minute == 0:
		return fmt.Sprintf("%dm", d/time.Minute)
	default:
		return fmt.Sprintf("%ds", d/time.Second)
	}
}

// Age is how long ago a workspace was last used, always positive.
type Age time.Duration

// ParseAge parses 30d, or anything ParseTimeout accepts (12h, 90m).
func ParseAge(s string) (Age, error) {
	bad := Errorf("bad age: %s (use e.g. 30d, 12h)", s)
	if num, ok := strings.CutSuffix(s, "d"); ok {
		const day = 24 * time.Hour
		n, err := strconv.ParseInt(num, 10, 64)
		if !Digits.MatchString(num) || err != nil || n == 0 || n > int64(math.MaxInt64/day) {
			return 0, bad
		}
		return Age(time.Duration(n) * day), nil
	}
	t, err := ParseTimeout(s)
	if err != nil {
		return 0, bad
	}
	return Age(t), nil
}

// Size is a byte count.
type Size int64

const (
	MiB Size = 1 << 20
	GiB Size = 1 << 30
	TiB Size = 1 << 40
)

// ParseSize parses 8g, 6144m, 2t or a bare number of MiB, and rejects zero.
func ParseSize(s string) (Size, error) {
	unit, num := MiB, s
	if n := len(s); n > 0 {
		switch s[n-1] {
		case 'm', 'M':
			num = s[:n-1]
		case 'g', 'G':
			unit, num = GiB, s[:n-1]
		case 't', 'T':
			unit, num = TiB, s[:n-1]
		}
	}
	n, err := strconv.ParseInt(num, 10, 64)
	if !Digits.MatchString(num) || err != nil || n == 0 || n > int64(math.MaxInt64/unit) {
		return 0, Errorf("bad size: %s (use e.g. 8g, 6144m)", s)
	}
	return Size(n) * unit, nil
}

// ParseSizeOrOff is ParseSize that also accepts zero ("0", "0g", "0m"), which a limit reads as off.
func ParseSizeOrOff(s string) (Size, error) {
	if n := len(s); n > 0 && (s[:n-1] == "0" && strings.ContainsRune("mMgGtT", rune(s[n-1])) || s == "0") {
		return 0, nil
	}
	return ParseSize(s)
}

// String formats whole GiB as "10g" and anything else in whole MiB, rounded down ("9871m").
func (z Size) String() string {
	if z%GiB == 0 {
		return fmt.Sprintf("%dg", z/GiB)
	}
	return fmt.Sprintf("%dm", z/MiB)
}

// Short is String for display, with KiB below 1 MiB, rounded up so that a non-empty size never reads as zero
// ("812k"). It is not accepted by ParseSize.
func (z Size) Short() string {
	if z >= MiB {
		return z.String()
	}
	const kib = 1 << 10
	return fmt.Sprintf("%dk", (z+kib-1)/kib)
}

// Mem is a memory cap, always positive and a whole number of MiB.
type Mem Size

// ParseMem parses a size (see ParseSize) as a memory cap.
func ParseMem(s string) (Mem, error) {
	z, err := ParseSize(s)
	if err != nil {
		return 0, Errorf("bad --mem: %s (use e.g. 8g, 6144m)", s)
	}
	return Mem(z), nil
}

// MiB is the cap in whole MiB.
func (m Mem) MiB() int64 { return int64(Size(m) / MiB) }

// Docker is the cap as a `docker run --memory` value, in MiB so a bare number can't be read as bytes.
func (m Mem) Docker() string { return fmt.Sprintf("%dm", m.MiB()) }

func (m Mem) String() string { return Size(m).String() }

// Sanitize drops control characters except tab and newline, so sandbox-controlled text (commit subjects, file
// names, diffs) can't smuggle terminal escapes into the owner's terminal. Characters a terminal does not draw, or
// draws as something else, are written out as <U+XXXX> instead: see ShownAsCodePoint. Use SanitizeLine for text
// that belongs on one line.
func Sanitize(s string) string {
	return sanitize(s, false)
}

// SanitizeLine is Sanitize for a single-line field (a path, a branch name, a rule id): newline, carriage return and
// tab are shown as \n, \r and \t, so the text cannot start a line that reads like part of the report.
func SanitizeLine(s string) string {
	return sanitize(s, true)
}

func sanitize(s string, oneLine bool) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch {
		case oneLine && r == '\n':
			b.WriteString(`\n`)
		case oneLine && r == '\r':
			b.WriteString(`\r`)
		case oneLine && r == '\t':
			b.WriteString(`\t`)
		case (r >= 0 && r <= 8) || (r >= 11 && r <= 31) || r == 127:
		case ShownAsCodePoint(r):
			fmt.Fprintf(&b, "<U+%04X>", r)
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// TOMLString is s as a TOML basic string, quotes included, that reads back as s. Every character Sanitize drops or
// writes as <U+XXXX> is escaped, so the line is safe to print and to paste. A byte that is not UTF-8, which TOML
// cannot hold, becomes U+FFFD.
func TOMLString(s string) string {
	var b strings.Builder
	b.Grow(len(s) + 2)
	b.WriteByte('"')
	for _, r := range s {
		switch {
		case r == '"' || r == '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		case r > 0xffff && ShownAsCodePoint(r):
			fmt.Fprintf(&b, `\U%08X`, r)
		case r < 0x20 || r == 0x7f || ShownAsCodePoint(r):
			fmt.Fprintf(&b, `\u%04X`, r)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

// ShownAsCodePoint reports the runes Sanitize writes as <U+XXXX>: C1 controls, every format character (Unicode
// category Cf: bidi controls, zero-width characters, soft hyphen, BOM, the tag block), the line and paragraph
// separators, variation selectors, the fillers that draw as blank, U+034F, U+180E and noncharacters.
func ShownAsCodePoint(r rune) bool {
	switch {
	case r >= 0x80 && r <= 0x9f, unicode.Is(unicode.Cf, r), r == 0x2028, r == 0x2029, IsTagRune(r),
		r >= 0xfe00 && r <= 0xfe0f, r >= 0xe0100 && r <= 0xe01ef, IsFillerRune(r), r == 0x034f, r == 0x180e,
		IsNoncharacter(r):
		return true
	}
	return false
}

// IsTagRune reports the Unicode tag block U+E0000-U+E007F, which carries text no terminal draws.
func IsTagRune(r rune) bool { return r >= 0xe0000 && r <= 0xe007f }

// IsFillerRune reports the Hangul and half-width fillers, which draw as blanks.
func IsFillerRune(r rune) bool { return r == 0x115f || r == 0x1160 || r == 0x3164 || r == 0xffa0 }

// IsNoncharacter reports U+FDD0-U+FDEF and the last two code points of every plane.
func IsNoncharacter(r rune) bool {
	return (r >= 0xfdd0 && r <= 0xfdef) || (r <= 0x10ffff && r&0xfffe == 0xfffe)
}

package importer

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"path"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/jpease/emu/internal/sys"
)

// ReportMax is the most bytes of a test report that leave the verify container (D-148): a larger
// file is not parsed, and a run with such a report is never compared with its base.
const ReportMax = 4 << 20

const (
	reportMaxTests = 20000 // distinct tests kept from one report; more is not parsed
	reportMaxName  = 512   // bytes of one test's identity; a longer one is shortened (shortName)
	reportListMax  = 20    // names per category in the text report; --json carries all of them
)

// The statuses of a test in a report.
const (
	TestPassed  = "passed"
	TestFailed  = "failed"
	TestSkipped = "skipped"
)

// ReportSpec is the repo's verify_report policy key: the format of the test report the verify command writes and
// where it writes it, relative to the checkout's root. The zero value is no report, so no comparison with the base.
type ReportSpec struct {
	Format string // a key of reportParsers
	Path   string // clean, relative, never leaves the checkout
}

// IsZero reports whether the repo sets no verify_report.
func (s ReportSpec) IsZero() bool { return s.Format == "" }

// String is s as the policy key states it, "" for none.
func (s ReportSpec) String() string {
	if s.IsZero() {
		return ""
	}
	return s.Format + ":" + s.Path
}

// reportParsers are the report formats emu reads, by the name the policy key gives them. A new format is one entry
// here: it returns the tests of the report (parseJUnit), or why the bytes are not one.
var reportParsers = map[string]func([]byte) ([]ReportTest, error){"junit": parseJUnit}

// ReportFormats are the format names verify_report accepts, in order.
func ReportFormats() []string {
	out := make([]string, 0, len(reportParsers))
	for f := range reportParsers {
		out = append(out, f)
	}
	slices.Sort(out)
	return out
}

// ParseReportSpec checks v, a verify_report value: FORMAT:PATH, with PATH relative to the checkout, free of control
// characters and ".." elements, so it names a file inside the checkout.
func ParseReportSpec(v string) (ReportSpec, error) {
	format, p, ok := strings.Cut(v, ":")
	if !ok || format == "" || p == "" {
		return ReportSpec{}, fmt.Errorf("must be FORMAT:PATH, such as junit:build/junit.xml (formats: %s)", strings.Join(ReportFormats(), ", "))
	}
	if _, known := reportParsers[format]; !known {
		return ReportSpec{}, fmt.Errorf("unknown report format %q (formats: %s)", format, strings.Join(ReportFormats(), ", "))
	}
	if strings.ContainsFunc(p, unicode.IsControl) {
		return ReportSpec{}, errors.New("the path must not contain control characters")
	}
	if strings.HasSuffix(p, "/") {
		return ReportSpec{}, errors.New("the path must name a file, not a directory")
	}
	if path.IsAbs(p) {
		return ReportSpec{}, errors.New("the path must be relative to the repo's root")
	}
	if slices.Contains(strings.Split(p, "/"), "..") {
		return ReportSpec{}, errors.New("the path must not contain a .. element")
	}
	clean := path.Clean(p)
	if clean == "." {
		return ReportSpec{}, errors.New("the path must name a file inside the repo")
	}
	return ReportSpec{Format: format, Path: clean}, nil
}

// ReportTest is one test of a report: its identity (sanitized, one line) and its status.
type ReportTest struct {
	Name   string `json:"name"`
	Status string `json:"status"`
}

// TestReport is what a verify run's report held, or why it could not be used. It is the session's own text: the
// command wrote it, so every name is untrusted and shown sanitized and fenced. Tests are sorted by name.
type TestReport struct {
	Format  string       `json:"format"`
	Problem string       `json:"problem,omitempty"` // why the report is not usable; one line, sanitized
	Tests   []ReportTest `json:"tests,omitempty"`
}

func (t *TestReport) usable() bool { return t != nil && t.Problem == "" }

func (t *TestReport) count(status string) int {
	n := 0
	for _, x := range t.Tests {
		if x.Status == status {
			n++
		}
	}
	return n
}

// ReadReport is the report a run produced: data is what left the container for spec, found whether the command left a
// file there. A missing, oversized, empty or malformed file is a TestReport with a Problem, never a partial result:
// nothing of it is compared.
func ReadReport(spec ReportSpec, data []byte, found bool) *TestReport {
	bad := func(format string, a ...any) *TestReport {
		return &TestReport{Format: spec.Format, Problem: sys.SanitizeLine(fmt.Sprintf(format, a...))}
	}
	switch {
	case !found:
		return bad("the command left no report file at %s", spec.Path)
	case len(data) > ReportMax:
		return bad("the report at %s is larger than %s, so it is not read", spec.Path, sys.Mem(ReportMax))
	}
	tests, err := reportParsers[spec.Format](data)
	if err != nil {
		return bad("the report at %s is not valid %s: %v", spec.Path, spec.Format, err)
	}
	return &TestReport{Format: spec.Format, Tests: tests}
}

// parseJUnit reads JUnit XML (<testsuites> or <testsuite> as the root, <testcase> elements at any depth). A test is
// failed with a <failure> or <error> child, skipped with a <skipped> child, else passed. A test that appears more than
// once (reruns, duplicate names) keeps its worst status: failed, then passed, then skipped.
func parseJUnit(data []byte) ([]ReportTest, error) {
	d := xml.NewDecoder(bytes.NewReader(data))
	status := map[string]string{}
	rooted := false
	for {
		tok, err := d.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		se, ok := tok.(xml.StartElement)
		switch {
		case !ok:
		case !rooted:
			if se.Name.Local != "testsuites" && se.Name.Local != "testsuite" {
				return nil, fmt.Errorf("the root element is <%s>, not <testsuites> or <testsuite>", sys.SanitizeLine(se.Name.Local))
			}
			rooted = true
		case se.Name.Local == "testcase":
			if err := junitRecord(d, se, status); err != nil {
				return nil, err
			}
		}
	}
	if !rooted {
		return nil, errors.New("no XML element")
	}
	out := make([]ReportTest, 0, len(status))
	for n, s := range status {
		out = append(out, ReportTest{n, s})
	}
	slices.SortFunc(out, func(a, b ReportTest) int { return strings.Compare(a.Name, b.Name) })
	return out, nil
}

// junitRecord reads the <testcase> element se opened, to its end, into status under the test's sanitized identity.
func junitRecord(d *xml.Decoder, se xml.StartElement, status map[string]string) error {
	var name, class string
	for _, a := range se.Attr {
		switch a.Name.Local {
		case "name":
			name = a.Value
		case "classname":
			class = a.Value
		}
	}
	id := name
	if class != "" {
		id = class + "::" + name
	}
	if id == "" {
		id = "(unnamed)"
	}
	st, err := junitCaseStatus(d)
	if err != nil {
		return err
	}
	if len(id) > reportMaxName {
		id = shortName(id)
	} else {
		id = sys.SanitizeLine(id)
	}
	if old, seen := status[id]; seen {
		st = worse(old, st)
	} else if len(status) >= reportMaxTests {
		return fmt.Errorf("more than %d tests", reportMaxTests)
	}
	status[id] = st
	return nil
}

// shortName is the identity of a test whose raw identity id is over reportMaxName: the start of it, sanitized and cut
// between runes, then the SHA-256 of all of id, so tests that differ only past the cut stay separate. The result is at
// most reportMaxName bytes.
func shortName(id string) string {
	sum := sha256.Sum256([]byte(id))
	suffix := " [...sha256:" + hex.EncodeToString(sum[:16]) + "]"
	s := sys.SanitizeLine(id)
	n := min(len(s), reportMaxName-len(suffix))
	for n < len(s) && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n] + suffix
}

// refusedLongName reports whether t is a stored report that an older emu refused for a test name over reportMaxName.
// Such a name is now shortened, so the run that left it is not kept (VerifyResult.reusable).
func (t *TestReport) refusedLongName() bool {
	return t != nil && strings.HasSuffix(t.Problem, ": a test name is longer than 512 bytes")
}

// junitCaseStatus consumes the rest of a <testcase> element and returns its status from its direct children.
func junitCaseStatus(d *xml.Decoder) (string, error) {
	st, depth := TestPassed, 1
	for depth > 0 {
		tok, err := d.Token()
		if err != nil {
			return "", err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			depth++
			if depth != 2 {
				break
			}
			switch t.Name.Local {
			case "failure", "error":
				st = TestFailed
			case "skipped":
				if st != TestFailed {
					st = TestSkipped
				}
			}
		case xml.EndElement:
			depth--
		}
	}
	return st, nil
}

// worse is the worse of two statuses of one test: failed, then passed, then skipped.
func worse(a, b string) string {
	if a == TestFailed || b == TestFailed {
		return TestFailed
	}
	if a == TestPassed || b == TestPassed {
		return TestPassed
	}
	return TestSkipped
}

// Comparison is a branch's report set against its base's: the failures that are new, fixed and unchanged, and the
// tests the base failed that the branch no longer runs (absent or skipped), which read as a failure that went away
// but are not one. Why is set, and the lists empty, when no comparison was made.
type Comparison struct {
	New, Fixed, Unchanged, Disappeared []string
	BranchTests, BaseTests             int
	Why                                string // one line, sanitized
}

// Made reports whether the two reports were compared.
func (c *Comparison) Made() bool { return c != nil && c.Why == "" }

// Regressed reports whether a made comparison found a new failure or a failing test of the base that disappeared. Only
// a comparison that was made and did not regress may remove a flag.
func (c *Comparison) Regressed() bool { return len(c.New)+len(c.Disappeared) > 0 }

// baseline is r's comparison with its base, or nil when the repo's policy names no report (r has none). A comparison
// is made only for a run that finished and has a usable report, set against a base run that finished and has one too,
// each listing at least one test, and, for a failing exit status, a report that lists a failing test: an exit status
// the report does not explain is a failure the report does not show.
func (r VerifyResult) baseline() *Comparison {
	if !r.Executed() || r.Report == nil {
		return nil
	}
	if why := r.noComparison(); why != "" {
		return &Comparison{Why: sys.SanitizeLine(why)}
	}
	branch, base := statusMap(r.Report), statusMap(r.Base.Report)
	c := &Comparison{BranchTests: len(r.Report.Tests), BaseTests: len(r.Base.Report.Tests), New: []string{}, Fixed: []string{}, Unchanged: []string{}, Disappeared: []string{}}
	for _, t := range r.Report.Tests {
		switch {
		case t.Status != TestFailed:
		case base[t.Name] == TestFailed:
			c.Unchanged = append(c.Unchanged, t.Name)
		default:
			c.New = append(c.New, t.Name)
		}
	}
	for _, t := range r.Base.Report.Tests {
		if t.Status != TestFailed {
			continue
		}
		switch branch[t.Name] {
		case TestPassed:
			c.Fixed = append(c.Fixed, t.Name)
		case "", TestSkipped:
			c.Disappeared = append(c.Disappeared, t.Name)
		}
	}
	return c
}

// noComparison is why r (a run that finished, with a report) cannot be compared with its base; "" when it can.
func (r VerifyResult) noComparison() string {
	switch {
	case r.TimedOut:
		return "the run timed out"
	case !r.Report.usable():
		return "the branch's report is not usable: " + r.Report.Problem
	case len(r.Report.Tests) == 0:
		return "the branch's report lists no tests"
	case r.Exit != 0 && r.Report.count(TestFailed) == 0:
		return fmt.Sprintf("the command exited %d but its report lists no failing test", r.Exit)
	}
	b := r.Base
	switch {
	case b == nil || !b.Ran:
		if b != nil && b.Reason != "" {
			return "the base was not run: " + b.Reason
		}
		return "the base was not run"
	case b.NotStarted:
		return "the base run could not start"
	case b.TimedOut:
		return "the base run timed out"
	case b.Report == nil:
		return "the base's run has no report"
	case !b.Report.usable():
		return "the base's report is not usable: " + b.Report.Problem
	case len(b.Report.Tests) == 0:
		return "the base's report lists no tests"
	}
	return ""
}

func statusMap(t *TestReport) map[string]string {
	m := make(map[string]string, len(t.Tests))
	for _, x := range t.Tests {
		m[x.Name] = x.Status
	}
	return m
}

// baselineText is the summary of r's comparison with its base: counts, then the names, fenced and marked as the
// session's text. Nothing when the repo's policy names no report.
func (r VerifyResult) baselineText() string {
	c := r.baseline()
	if c == nil {
		return ""
	}
	if !c.Made() {
		note := ""
		if r.Flags() {
			note = "; the branch stays flagged"
		}
		return fmt.Sprintf("   baseline: no comparison with the base: %s%s\n", c.Why, note)
	}
	var head string
	switch {
	case c.Regressed():
		head = fmt.Sprintf("   BASELINE: %d new, %d failing tests of the base disappeared, %d fixed, %d unchanged (flagged)", len(c.New), len(c.Disappeared), len(c.Fixed), len(c.Unchanged))
	default:
		head = fmt.Sprintf("   baseline: no new failures: %d fixed, %d unchanged, none disappeared", len(c.Fixed), len(c.Unchanged))
		if r.Exit != 0 {
			head += "; not flagged: the base fails the same way"
		}
	}
	head += fmt.Sprintf(" (%s report, branch %d tests, base %d; the test names are the session's text, untrusted)\n", sys.SanitizeLine(r.Report.Format), c.BranchTests, c.BaseTests)
	var b strings.Builder
	for _, l := range []struct {
		label string
		names []string
	}{{"new", c.New}, {"disappeared", c.Disappeared}, {"fixed", c.Fixed}, {"unchanged", c.Unchanged}} {
		for _, n := range l.names[:min(len(l.names), reportListMax)] {
			b.WriteString("     | " + l.label + ": " + sys.SanitizeLine(n) + "\n")
		}
		if over := len(l.names) - reportListMax; over > 0 {
			fmt.Fprintf(&b, "     | %s: ... and %d more\n", l.label, over)
		}
	}
	if b.Len() == 0 {
		return head
	}
	return head + sys.OutputFence().Wrap("VERIFY REPORT", b.String())
}

// BaselineDoc is r's comparison with its base as JSON. Reason is why none was made. The names are the session's text
// (Untrusted), sanitized. A made comparison decides the flag: Regressed false removes a failing exit status.
type BaselineDoc struct {
	Format      string   `json:"format"`
	Compared    bool     `json:"compared"`
	Reason      string   `json:"reason,omitempty"`
	Regressed   bool     `json:"regressed"`
	New         []string `json:"new"`
	Fixed       []string `json:"fixed"`
	Unchanged   []string `json:"unchanged"`
	Disappeared []string `json:"disappeared"`
	BranchTests int      `json:"branch_tests"`
	BaseTests   int      `json:"base_tests"`
	Untrusted   bool     `json:"untrusted"`
}

// baselineDoc is r's comparison as JSON; nil when the repo's policy names no report.
func (r VerifyResult) baselineDoc() *BaselineDoc {
	c := r.baseline()
	if c == nil {
		return nil
	}
	d := &BaselineDoc{Format: sys.SanitizeLine(r.Report.Format), Reason: c.Why, New: []string{}, Fixed: []string{}, Unchanged: []string{}, Disappeared: []string{}, Untrusted: true}
	if c.Made() {
		d.Compared, d.Regressed, d.BranchTests, d.BaseTests = true, c.Regressed(), c.BranchTests, c.BaseTests
		d.New, d.Fixed, d.Unchanged, d.Disappeared = c.New, c.Fixed, c.Unchanged, c.Disappeared
	}
	return d
}

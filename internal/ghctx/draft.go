package ghctx

import (
	"archive/tar"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/jpease/emu/internal/sys"
)

// Draft is one operation from a session's outbox: a Markdown file whose front matter names the operation and its
// fields, and whose rest is the body. Without an op key a draft creates an issue:
//
//	---
//	title: Task: add the export check
//	labels: [type:task, priority:P2]
//	repo: owner/name
//	---
//	## Description
//	...
//
// The other ops act on an existing issue of the issues_repo, named by number:
//
//	---
//	op: add-label
//	issue: 12
//	labels: [status:in-progress]
//	---
type Draft struct {
	File   string // the draft's file name, checked by CheckName
	Op     Verb   // Create when the draft has no op key
	Issue  int    // the target issue's number; 0 for Create
	Title  string
	Labels []string
	Repo   *Repo // nil: the issues_repo
	Body   string
	Sum    string // sha256 of the file, which the host's filed record keys on
}

// Verb is an outbox operation. The list is fixed: anything else refuses the draft.
type Verb string

// The outbox operations, each one gh issue subcommand against the issues_repo.
const (
	Create      Verb = "create"
	Comment     Verb = "comment"
	AddLabel    Verb = "add-label"
	RemoveLabel Verb = "remove-label"
	Close       Verb = "close"
)

// Verbs lists the operations in the order they are documented.
var Verbs = []Verb{Create, Comment, AddLabel, RemoveLabel, Close}

// bodyRule is whether an op needs, allows or refuses a body after the front matter.
type bodyRule int

const (
	bodyRequired bodyRule = iota
	bodyOptional
	bodyNone
)

// opSpec is what an op takes besides op and repo: the keys it needs, the keys it allows, and its body.
type opSpec struct {
	need, may []string
	body      bodyRule
}

var ops = map[Verb]opSpec{
	Create:      {need: []string{"title"}, may: []string{"labels"}, body: bodyRequired},
	Comment:     {need: []string{"issue"}, body: bodyRequired},
	AddLabel:    {need: []string{"issue", "labels"}, body: bodyNone},
	RemoveLabel: {need: []string{"issue", "labels"}, body: bodyNone},
	Close:       {need: []string{"issue"}, body: bodyOptional},
}

// takes describes the spec for an error message.
func (s opSpec) takes() string {
	keys := append(append(slices.Clone(s.need), s.may...), "repo")
	body := map[bodyRule]string{bodyRequired: "a body", bodyOptional: "an optional body", bodyNone: "no body"}[s.body]
	return strings.Join(keys, ", ") + " and " + body
}

func verbList() string {
	names := make([]string, len(Verbs))
	for i, v := range Verbs {
		names[i] = string(v)
	}
	return strings.Join(names, ", ")
}

// Draft limits, GitHub's own: a body of at most 65,536 characters, a title of 256, a label name of 50.
const (
	MaxDraftBytes = 64 << 10
	maxTitle      = 256
	maxLabel      = 50
	maxLabels     = 20
	// MaxDrafts is how many drafts one emu outbox reads.
	MaxDrafts = 200
)

var draftName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,99}\.md$`)

// CheckName refuses a draft file name that is not a plain name.md: no directory, no leading dot or dash, nothing
// but letters, digits, dot, dash and underscore. The name is agent-written; it is shown only quoted and sanitized.
func CheckName(name string) error {
	if !draftName.MatchString(name) {
		return fmt.Errorf("unsafe draft name %q (allowed: letters, digits, '.', '-', '_', ending in .md)", sys.SanitizeLine(name))
	}
	return nil
}

// unsafeRune reports the characters a draft may not carry. A title, label or key may carry none that Sanitize
// would drop or write as a code point. A body may also carry tab, newline, the joiners U+200D and U+200C (emoji and
// several scripts need them) and the other invisible format characters, which the preview shows as <U+XXXX>; it may
// not carry controls, C1, bidi controls, the tag block, noncharacters or the blank fillers.
func unsafeRune(r rune, body bool) bool {
	if !body {
		return r < 0x20 || r == 0x7f || sys.ShownAsCodePoint(r)
	}
	switch {
	case r == '\n' || r == '\t':
		return false
	case r < 0x20, r == 0x7f, r >= 0x80 && r <= 0x9f, sys.IsTagRune(r), sys.IsNoncharacter(r), sys.IsFillerRune(r):
		return true
	}
	return isBidi(r)
}

func isBidi(r rune) bool {
	return r == 0x061c || r == 0x200e || r == 0x200f || (r >= 0x202a && r <= 0x202e) || (r >= 0x2066 && r <= 0x2069)
}

func checkText(what, s string, body bool) error {
	if !utf8.ValidString(s) {
		return fmt.Errorf("%s is not valid UTF-8", what)
	}
	for i, r := range s {
		if unsafeRune(r, body) {
			return fmt.Errorf("%s has control character U+%04X at byte %d", what, r, i)
		}
	}
	return nil
}

// ParseDraft reads one draft. Only the keys op, title, labels, issue and repo are accepted, each once, and each op
// takes exactly its own (see ops); an unknown op or key, a key the op does not take, a missing field, a body where
// the op takes none or none where it needs one, and control characters refuse the draft rather than send it
// half-formed.
func ParseDraft(name string, raw []byte) (Draft, error) {
	if err := CheckName(name); err != nil {
		return Draft{}, err
	}
	if len(raw) > MaxDraftBytes {
		return Draft{}, fmt.Errorf("larger than %d bytes", MaxDraftBytes)
	}
	sum := sha256.Sum256(raw)
	d := Draft{File: name, Sum: hex.EncodeToString(sum[:])}
	text := strings.ReplaceAll(string(raw), "\r\n", "\n")
	front, body, err := splitFrontMatter(text)
	if err != nil {
		return Draft{}, err
	}
	if err := d.setKeys(front); err != nil {
		return Draft{}, err
	}
	d.Body = strings.Trim(body, "\n")
	empty := strings.TrimSpace(d.Body) == ""
	switch ops[d.Op].body {
	case bodyRequired:
		if empty {
			return Draft{}, errors.New("empty body")
		}
	case bodyNone:
		if !empty {
			return Draft{}, fmt.Errorf("op %s takes no body", d.Op)
		}
		d.Body = ""
	case bodyOptional:
		if empty {
			d.Body = ""
		}
	}
	return d, checkText("body", d.Body, true)
}

// splitFrontMatter separates the lines between the opening and closing "---" from the body after them.
func splitFrontMatter(text string) ([]string, string, error) {
	rest, ok := strings.CutPrefix(text, "---\n")
	if !ok {
		return nil, "", errors.New(`no front matter: the file must start with a "---" line`)
	}
	front, body, ok := strings.Cut(rest, "\n---\n")
	if !ok {
		if front, ok = strings.CutSuffix(rest, "\n---"); !ok {
			return nil, "", errors.New(`front matter not closed by a "---" line`)
		}
	}
	return strings.Split(front, "\n"), body, nil
}

// setKeys applies the front matter's key: value lines to d, then checks them against d's op.
func (d *Draft) setKeys(lines []string) error {
	seen := map[string]bool{}
	for i, l := range lines {
		if strings.TrimSpace(l) == "" {
			continue
		}
		k, v, ok := strings.Cut(l, ":")
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		if k != "labels" {
			v = unquote(v) // parseLabels unquotes each label itself
		}
		if !ok || seen[k] {
			return fmt.Errorf("front matter line %d: want one key: value per key", i+2)
		}
		seen[k] = true
		if err := d.setKey(k, v); err != nil {
			return fmt.Errorf("front matter line %d: %w", i+2, err)
		}
	}
	return d.checkOp(seen)
}

// checkOp refuses a key d's op does not take and a field it needs but lacks; no op is Create.
func (d *Draft) checkOp(seen map[string]bool) error {
	if d.Op == "" {
		d.Op = Create
	}
	spec := ops[d.Op]
	for _, k := range slices.Sorted(maps.Keys(seen)) {
		if k != "op" && k != "repo" && !slices.Contains(spec.need, k) && !slices.Contains(spec.may, k) {
			return fmt.Errorf("op %s does not take %s (it takes %s)", d.Op, quoteKey(k), spec.takes())
		}
	}
	for _, k := range spec.need {
		switch {
		case k == "title" && !seen[k]:
			return errors.New("no title in the front matter")
		case !seen[k]:
			return fmt.Errorf("op %s needs %s (it takes %s)", d.Op, k, spec.takes())
		case k == "labels" && len(d.Labels) == 0:
			return fmt.Errorf("op %s needs at least one label", d.Op)
		}
	}
	return nil
}

func (d *Draft) setKey(k, v string) error {
	if err := checkText(sys.SanitizeLine(k), v, false); err != nil {
		return err
	}
	switch k {
	case "title":
		if v == "" || utf8.RuneCountInString(v) > maxTitle {
			return fmt.Errorf("title must be 1 to %d characters", maxTitle)
		}
		d.Title = v
	case "labels":
		labels, err := parseLabels(v)
		d.Labels = labels
		return err
	case "repo":
		r, err := ParseRepo(v)
		d.Repo = &r
		return err
	case "op":
		if !slices.Contains(Verbs, Verb(v)) {
			return fmt.Errorf("unknown op %q (allowed: %s)", v, verbList())
		}
		d.Op = Verb(v)
	case "issue":
		n, err := strconv.ParseUint(v, 10, 31)
		if err != nil || n == 0 {
			return fmt.Errorf("issue must be an issue number of the issues_repo, got %q", v)
		}
		d.Issue = int(n)
	default:
		return fmt.Errorf("unknown key %s (allowed: op, title, labels, issue, repo)", quoteKey(k))
	}
	return nil
}

// parseLabels reads "[a, b]" or "a, b". Commas cannot be part of a label: gh splits --label values on them.
func parseLabels(v string) ([]string, error) {
	// One pair of quotes around the whole value goes only when no quote of that kind is inside: "a", "b" is two labels.
	if u := unquote(v); u != v && !strings.Contains(u, v[:1]) {
		v = u
	}
	if inner, ok := strings.CutPrefix(v, "["); ok {
		if v, ok = strings.CutSuffix(inner, "]"); !ok {
			return nil, errors.New("labels: unclosed [")
		}
	}
	var out []string
	for f := range strings.SplitSeq(v, ",") {
		l := unquote(strings.TrimSpace(f))
		switch {
		case l == "" && strings.TrimSpace(v) == "":
			continue
		case l == "" || utf8.RuneCountInString(l) > maxLabel:
			return nil, fmt.Errorf("labels: each label must be 1 to %d characters", maxLabel)
		}
		out = append(out, l)
	}
	if len(out) > maxLabels {
		return nil, fmt.Errorf("labels: more than %d", maxLabels)
	}
	return out, nil
}

// unquote strips one pair of matching double or single quotes.
func unquote(s string) string {
	if len(s) >= 2 && (s[0] == '"' || s[0] == '\'') && s[len(s)-1] == s[0] {
		return s[1 : len(s)-1]
	}
	return s
}

// CheckRepo refuses a draft that names a repository other than target, the repo's issues_repo.
func (d Draft) CheckRepo(target Repo) error {
	if d.Repo != nil && !d.Repo.Same(target) {
		return fmt.Errorf("names repo %s, but this repo's issues_repo is %s; a draft is filed only there", d.Repo, target)
	}
	return nil
}

// Subject is what d acts on, for the listing: the quoted title of a new issue, or #N.
func (d Draft) Subject() string {
	if d.Op == Create {
		return strconv.Quote(d.Title)
	}
	return "#" + strconv.Itoa(d.Issue)
}

// Action is d's operation in words, for the confirmation question: File NAME <Action>?
func (d Draft) Action(target Repo) string {
	issue := fmt.Sprintf("%s#%d", target, d.Issue)
	labels := strings.Join(d.Labels, ", ")
	switch d.Op {
	case Comment:
		return "as a comment on " + issue
	case AddLabel:
		return "adding label(s) " + labels + " to " + issue
	case RemoveLabel:
		return "removing label(s) " + labels + " from " + issue
	case Close:
		if d.Body != "" {
			return "closing " + issue + " with a comment"
		}
		return "closing " + issue
	}
	return "as a new issue in " + target.String()
}

// closesWithComment reports the one op gh carries out as two requests: the comment, then the close.
func (d Draft) closesWithComment() bool { return d.Op == Close && d.Body != "" }

// commentLost reports that gh would drop d's comment: gh issue close on a closed issue exits 0 without posting it.
func (d Draft) commentLost(cur *Issue) bool {
	return d.closesWithComment() && strings.EqualFold(cur.State, "CLOSED")
}

// MayHaveDone is what an earlier send of d that recorded no outcome may have done in target, and where to look.
func (d Draft) MayHaveDone(target Repo) (did, look string) {
	issue := fmt.Sprintf("%s#%d", target, d.Issue)
	switch d.Op {
	case Comment:
		return "commented on " + issue, issue
	case AddLabel, RemoveLabel:
		return "changed the labels of " + issue, issue
	case Close:
		if d.Body != "" {
			return "commented on or closed " + issue, issue
		}
		return "closed " + issue, issue
	}
	return "created an issue in " + target.String(), "the issue list of " + target.String()
}

// ghArgs are the gh arguments and standard input that carry d out in target. Every value is one argument of its
// own (as --flag=value, so none reads as an option) or the body on standard input; nothing passes through a shell.
// gh issue close takes its comment only as an argument.
func (d Draft) ghArgs(target Repo) ([]string, []byte) {
	r, n := target.String(), strconv.Itoa(d.Issue)
	switch d.Op {
	case Comment:
		return []string{"issue", "comment", n, "-R", r, "--body-file=-"}, []byte(d.Body + "\n")
	case AddLabel, RemoveLabel:
		flag := map[Verb]string{AddLabel: "--add-label=", RemoveLabel: "--remove-label="}[d.Op]
		args := []string{"issue", "edit", n, "-R", r}
		for _, l := range d.Labels {
			args = append(args, flag+l)
		}
		return args, nil
	case Close:
		args := []string{"issue", "close", n, "-R", r}
		if d.Body != "" {
			args = append(args, "--comment="+d.Body)
		}
		return args, nil
	}
	args := []string{"issue", "create", "-R", r, "--title=" + d.Title, "--body-file=-"}
	for _, l := range d.Labels {
		args = append(args, "--label="+l)
	}
	return args, []byte(d.Body + "\n")
}

// Refused is a draft that cannot be filed and why; Name is sanitized for display.
type Refused struct{ Name, Reason string }

// ReadDrafts reads the outbox archive the export container wrote (regular *.md files of the outbox directory, one
// level, each at most MaxDraftBytes). Names and contents are agent-written: anything but a regular file with a plain
// name is refused, and nothing is written to disk. A name that occurs in more than one entry (a tar can hold the same
// name twice, and the VM route's archive is written by the agent's own account) refuses every one of its entries as
// "duplicate name": there is no telling which of them the owner read.
func ReadDrafts(archive []byte) ([]Draft, []Refused, error) {
	type entry struct {
		name   string
		draft  Draft
		reason string
	}
	var entries []entry
	count := map[string]int{}
	tr := tar.NewReader(bytes.NewReader(archive))
	for n := 0; ; n++ {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		// An unsafe name comes with its header (GODEBUG tarinsecurepath=0); CheckName refuses the entry below.
		if err != nil && (h == nil || !errors.Is(err, tar.ErrInsecurePath)) {
			return nil, nil, sys.Errorf("unreadable outbox archive: %v", err)
		}
		if n >= MaxDrafts {
			return nil, nil, sys.Errorf("the outbox holds more than %d drafts", MaxDrafts)
		}
		name := strings.TrimPrefix(h.Name, "./")
		count[name]++
		e := entry{name: name}
		if d, err := readDraft(tr, h, name); err != nil {
			e.reason = err.Error()
		} else {
			e.draft = d
		}
		entries = append(entries, e)
	}
	var drafts []Draft
	var refused []Refused
	for _, e := range entries {
		if count[e.name] > 1 {
			e.reason = "duplicate name"
		}
		if e.reason != "" {
			refused = append(refused, Refused{Name: strconv.Quote(sys.SanitizeLine(e.name)), Reason: e.reason})
			continue
		}
		drafts = append(drafts, e.draft)
	}
	return drafts, refused, nil
}

// ReviewDigest is one digest over the (name, sum) pairs of drafts, sorted by name: what emu outbox prints as the
// reviewed set and --file --yes takes back as --reviewed.
func ReviewDigest(drafts []Draft) string {
	pairs := make([]string, len(drafts))
	for i, d := range drafts {
		pairs[i] = d.File + "\x00" + d.Sum + "\n"
	}
	slices.Sort(pairs)
	h := sha256.New()
	for _, p := range pairs {
		_, _ = io.WriteString(h, p)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func readDraft(tr *tar.Reader, h *tar.Header, name string) (Draft, error) {
	if h.Typeflag != tar.TypeReg {
		return Draft{}, errors.New("not a regular file")
	}
	if err := CheckName(name); err != nil {
		return Draft{}, err
	}
	raw, err := io.ReadAll(io.LimitReader(tr, MaxDraftBytes+1))
	if err != nil {
		return Draft{}, err
	}
	return ParseDraft(name, raw)
}

// maxKeyShown is how many runes of a front-matter key an error echoes; a key may be 64 KiB.
const maxKeyShown = 40

// quoteKey is a front-matter key as an error shows it: cut to maxKeyShown runes and quoted, so it cannot pass for
// the rest of the message or for another row.
func quoteKey(k string) string {
	if r := []rune(k); len(r) > maxKeyShown {
		k = string(r[:maxKeyShown]) + "..."
	}
	return strconv.Quote(k)
}

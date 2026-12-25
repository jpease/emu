package ghctx

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/sys"
)

// Filed is the host's record of the drafts emu outbox sent: draft checksum to the URL gh reported (the new issue, the
// comment, or the issue acted on), for every op. The host keeps it, not the session's HOME, so a session can neither
// hide that a draft was sent nor make emu send it twice by editing a record; an edited draft is a new draft.
//
// The same file holds the write-ahead mark of a send in progress: the key "sending:" plus the checksum, with the time
// the send began. It is written and synced before gh runs and removed when the filed entry replaces it or gh fails
// without sending; a failed close with a comment keeps it, since the comment may be posted. A mark still there means an
// earlier send was interrupted and may have reached GitHub. Checksums
// are hex, so a mark never collides with a draft's key; an emu without mark support keeps them when it
// rewrites the file, and one with it reads a file without marks as having no interrupted send.
type Filed map[string]string

const sendingPrefix = "sending:"

// SendingKey is the key of the write-ahead mark of the draft with checksum sum.
func SendingKey(sum string) string { return sendingPrefix + sum }

// Sending is when an earlier send of the draft with checksum sum began and recorded no outcome, "" when none did.
func (f Filed) Sending(sum string) string { return f[SendingKey(sum)] }

// LoadFiled reads the record at path; none yet is empty.
func LoadFiled(path string) (Filed, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return Filed{}, nil
	}
	if err != nil {
		return nil, err
	}
	f := Filed{}
	if err := json.Unmarshal(b, &f); err != nil {
		return nil, sys.Errorf("%s: %v", path, err)
	}
	return f, nil
}

// Save writes the record to path, replacing it whole.
func (f Filed) Save(path string) error {
	b, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return config.WriteAtomic(path, append(b, '\n'), 0o600)
}

// ErrNoConfirmation refuses filing without a way to confirm each draft.
var ErrNoConfirmation = errors.New("emu outbox --file confirms every draft: run it in a terminal, or pass --yes after reading the drafts\n" +
	sys.TryLine("emu outbox --show"))

// Filer carries out drafts in Repo with the host's gh.
type Filer struct {
	GH   Runner
	Repo Repo
	Host string // the GitHub host of Repo; "" is DefaultHost
	// Confirm shows a draft to the owner and reports whether to send it; cur is the target issue as gh reports it now,
	// nil for Create. nil refuses all filing.
	Confirm func(d Draft, cur *Issue) (bool, error)
	// Save persists the filed record after each draft is sent.
	Save func(Filed) error
	Log  io.Writer
	// Scan checks a draft's title and body for secrets before it is confirmed; nil does not scan. A finding, or a scan
	// that failed, refuses the draft unless its file is in AcceptSecret.
	Scan         func(text string) ScanResult
	AcceptSecret map[string]bool
	// Interrupted decides on a draft whose earlier send began (since, as the mark records it) and never recorded an
	// outcome, after the owner confirmed the draft itself. nil, or Hold, leaves it unsent.
	Interrupted func(d Draft, since string) (Resolution, error)
}

// Resolution is the owner's answer about a draft whose earlier send was interrupted. The zero value sends nothing.
type Resolution int

const (
	Hold      Resolution = iota // no answer could be had: nothing is sent, and File's caller is told
	Skip                        // the owner declined: nothing is sent and the mark stays, so the next --file asks again
	MarkFiled                   // the owner found the issue: the draft is recorded as filed without sending
	SendAgain                   // the owner found no issue: send it
)

// ScanResult is a secret scan of one text. Skipped: the scanner is not installed. Failure: the scan did not run.
// Findings never hold the secret.
type ScanResult struct {
	Skipped  bool
	Failure  string
	Findings []ScanFinding
}

// ScanFinding is a rule that matched and the line it matched on; line 1 is the title, the body starts at line 2.
type ScanFinding struct {
	Rule string
	Line int
}

// refusal words what stops the draft, by rule and place, never by value; "" when the scan allows it.
func (r ScanResult) refusal() string {
	if r.Failure != "" {
		return "secret scan failed: " + sys.SanitizeLine(r.Failure)
	}
	var parts []string
	for _, f := range r.Findings {
		at := "title"
		if f.Line > 1 {
			at = fmt.Sprintf("body line %d", f.Line-1)
		}
		parts = append(parts, fmt.Sprintf("%s at %s", sys.SanitizeLine(f.Rule), at))
	}
	if len(parts) == 0 {
		return ""
	}
	return "secret scan found " + strings.Join(parts, ", ") + " (values not shown); remove the secret from the draft"
}

// RepoVisibility is gh's word for whether repo is PUBLIC, PRIVATE or INTERNAL; "" when gh cannot say.
func RepoVisibility(ctx context.Context, gh Runner, repo Repo) string {
	raw, err := gh.Run(ctx, nil, "repo", "view", repo.String(), "--json", "visibility")
	if err != nil {
		return ""
	}
	var v struct{ Visibility string }
	if json.Unmarshal(raw, &v) != nil {
		return ""
	}
	return strings.ToUpper(strings.TrimSpace(sys.SanitizeLine(v.Visibility)))
}

// TargetLabel is repo as the owner reads it: with PUBLIC in capitals, since everyone can read what is filed there.
func TargetLabel(repo Repo, visibility string) string {
	switch visibility {
	case "":
		return repo.String() + " (visibility unknown)"
	case "PUBLIC":
		return repo.String() + " (PUBLIC)"
	}
	return repo.String() + " (" + strings.ToLower(visibility) + ")"
}

// Issue is a target issue as the host's gh reports it before an op on it is confirmed.
type Issue struct {
	Number            int
	Title, State, URL string
	Labels            []struct{ Name string }
}

const issueLookupFields = "number,title,state,url,labels"

// Outcome is what File did with one draft.
type Outcome struct{ File, Status, Detail string }

// File sends each draft that is not in filed and names no other repository, after checking it against Repo (labels
// exist there; the issue an op acts on exists there and is an issue, not a pull request) and after the owner
// confirms it. Bodies go to gh on stdin (gh issue close takes its comment as an argument) and every value is an
// argument, never through a shell. It stops at the first gh or record failure while sending; drafts sent before it
// stay recorded. A draft whose checksum an earlier draft of the same call recorded (the same bytes under another
// name) is skipped, not asked about and not sent again. File does not lock filed: a caller that can run beside
// another File on the same record holds a lock around the call and loads filed under it.
func (f Filer) File(ctx context.Context, drafts []Draft, filed Filed) ([]Outcome, error) {
	if f.Confirm == nil {
		return nil, ErrNoConfirmation
	}
	var out []Outcome
	var pending []Draft
	for _, d := range drafts {
		switch err := d.CheckRepo(f.Repo); {
		case filed[d.Sum] != "":
			out = append(out, Outcome{d.File, "skipped", "already filed " + filed[d.Sum]})
		case err != nil:
			out = append(out, Outcome{d.File, "refused", err.Error()})
		default:
			pending = append(pending, d)
		}
	}
	if len(pending) == 0 {
		return out, nil
	}
	known := f.labels(ctx)
	for _, d := range pending {
		o, err := f.fileOne(ctx, d, known, filed)
		out = append(out, o)
		if err != nil {
			return out, err
		}
	}
	return out, nil
}

// labels is Repo's label set, or nil when gh cannot list it; gh issue create and gh issue edit then refuse an unknown
// label themselves.
func (f Filer) labels(ctx context.Context) map[string]bool {
	raw, err := f.GH.Run(ctx, nil, "label", "list", "-R", f.Repo.String(), "--limit", "1000", "--json", "name")
	var ls []struct{ Name string }
	if err == nil {
		err = json.Unmarshal(raw, &ls)
	}
	if err != nil {
		sys.Say(f.Log, sys.WarnLine, "cannot list the labels of %s (%v); gh refuses an unknown label when filing", f.Repo, err)
		return nil
	}
	known := make(map[string]bool, len(ls))
	for _, l := range ls {
		known[strings.ToLower(l.Name)] = true
	}
	return known
}

// unknownLabels are d's labels missing from known; none when known is nil (not listed). GitHub matches without case.
func unknownLabels(d Draft, known map[string]bool) []string {
	if known == nil {
		return nil
	}
	var bad []string
	for _, l := range d.Labels {
		if !known[strings.ToLower(l)] {
			bad = append(bad, l)
		}
	}
	return bad
}

// issue reads issue n of f.Repo, refusing a number gh cannot read there, a pull request, and an issue gh reports
// at another repository (a transferred issue): an op acts only on an issue of the issues_repo.
func (f Filer) issue(ctx context.Context, n int) (*Issue, error) {
	raw, err := f.GH.Run(ctx, nil, "issue", "view", strconv.Itoa(n), "-R", f.Repo.String(), "--json", issueLookupFields)
	if err != nil {
		return nil, fmt.Errorf("issue #%d cannot be read in %s: %v", n, f.Repo, err)
	}
	var it Issue
	if err := json.Unmarshal(raw, &it); err != nil {
		return nil, fmt.Errorf("unexpected gh issue view output for #%d: %v", n, err)
	}
	// gh issue view answers for a pull request number too; only the URL tells them apart.
	// The whole prefix is compared, host included: a URL on another host is not this repo's issue.
	host := f.Host
	if host == "" {
		host = DefaultHost
	}
	prefix, num := "https://"+strings.ToLower(host)+"/"+strings.ToLower(f.Repo.String())+"/", strconv.Itoa(n)
	switch u := strings.ToLower(it.URL); u {
	case prefix + "issues/" + num:
		return &it, nil
	case prefix + "pull/" + num:
		return nil, fmt.Errorf("#%d in %s is a pull request; the outbox acts on issues only (pull requests stay host-only)", n, f.Repo)
	}
	return nil, fmt.Errorf("gh reports #%d at %q, not as an issue of %s", n, line(it.URL), f.Repo)
}

func (f Filer) fileOne(ctx context.Context, d Draft, known map[string]bool, filed Filed) (Outcome, error) {
	// File checked filed when it built its list; an earlier draft of this call may have recorded d's checksum since.
	if prior := filed[d.Sum]; prior != "" {
		return Outcome{d.File, "skipped", "already filed " + prior}, nil
	}
	if bad := unknownLabels(d, known); len(bad) > 0 {
		return Outcome{d.File, "refused", fmt.Sprintf("label(s) %s do not exist in %s; create them there or fix the draft",
			strings.Join(bad, ", "), f.Repo)}, nil
	}
	var cur *Issue
	if d.Op != Create {
		var err error
		if cur, err = f.issue(ctx, d.Issue); err != nil {
			return Outcome{d.File, "refused", err.Error()}, nil
		}
		// With a mark, the closed state may be the earlier send's own doing: resolveInterrupted asks first.
		if d.commentLost(cur) && filed.Sending(d.Sum) == "" {
			return closedOutcome(d), nil
		}
	}
	if o, stop := f.scan(d); stop {
		return o, nil
	}
	ok, err := f.Confirm(d, cur)
	if err != nil {
		return Outcome{d.File, "not filed", err.Error()}, err
	}
	if !ok {
		return Outcome{d.File, "skipped", "not confirmed"}, nil
	}
	if o, err, stop := f.resolveInterrupted(d, filed); stop {
		return o, err
	}
	if d.closesWithComment() {
		// The owner may have read the preview for minutes: look again, so a close in between does not drop the comment.
		if cur, err = f.issue(ctx, d.Issue); err != nil {
			return Outcome{d.File, "refused", err.Error()}, nil
		}
		if d.commentLost(cur) {
			return closedOutcome(d), nil
		}
	}
	return f.send(ctx, d, cur, filed)
}

func closedOutcome(d Draft) Outcome {
	return Outcome{d.File, "refused", fmt.Sprintf("#%d is already closed, and gh would drop the comment; send it with op: comment", d.Issue)}
}

// send runs gh for d, marking the send in the record first and replacing the mark with the filed entry after.
func (f Filer) send(ctx context.Context, d Draft, cur *Issue, filed Filed) (Outcome, error) {
	mark := SendingKey(d.Sum)
	// Write ahead: a kill after gh created the issue and before the record below leaves this mark, which the next
	// --file asks about instead of sending the draft again. A mark that cannot be written stops the send.
	filed[mark] = time.Now().UTC().Format(time.RFC3339)
	if err := f.Save(filed); err != nil {
		delete(filed, mark)
		return Outcome{d.File, "not filed", err.Error()}, sys.Errorf("not sending %s: could not record that it is being sent: %v", d.File, err)
	}
	args, stdin := d.ghArgs(f.Repo)
	raw, err := f.GH.Run(ctx, stdin, args...)
	if err != nil {
		// gh reported a failure: nothing was created, so the mark goes. A cancelled call may have got as far as
		// GitHub, and a commented close may have posted its comment, so their marks stay.
		if ctx.Err() == nil && !d.closesWithComment() {
			delete(filed, mark)
			if serr := f.Save(filed); serr != nil {
				sys.Say(f.Log, sys.WarnLine, "could not clear the sending mark of %s (%v); the next --file will ask about it", d.File, serr)
			}
		}
		return Outcome{d.File, "not filed", err.Error()}, err
	}
	url := strings.TrimSpace(sys.Sanitize(lastLine(string(raw))))
	if cur != nil && !strings.HasPrefix(url, "https://") {
		// gh issue close prints nothing on standard output; record the issue it closed.
		url = cmp.Or(line(cur.URL), fmt.Sprintf("%s#%d", f.Repo, d.Issue))
	}
	filed[d.Sum] = url
	delete(filed, mark)
	if err := f.Save(filed); err != nil {
		return Outcome{d.File, "filed", url}, sys.Errorf("sent %s as %s but could not record it: %v", d.File, url, err)
	}
	return Outcome{d.File, "filed", url}, nil
}

// resolveInterrupted settles a draft whose earlier send left its mark in filed: stop is false when the owner chose to
// send it again (or it has no mark), true with the outcome when it is not to be sent.
func (f Filer) resolveInterrupted(d Draft, filed Filed) (o Outcome, err error, stop bool) {
	mark := SendingKey(d.Sum)
	since := filed[mark]
	if since == "" {
		return o, nil, false
	}
	res := Hold
	if f.Interrupted != nil {
		if res, err = f.Interrupted(d, since); err != nil {
			return Outcome{d.File, "not filed", err.Error()}, err, true
		}
	}
	switch res {
	case SendAgain:
		return o, nil, false
	case MarkFiled:
		filed[d.Sum] = "marked as filed by you; not sent by emu"
		delete(filed, mark)
		if err := f.Save(filed); err != nil {
			return Outcome{d.File, "not filed", err.Error()}, sys.Errorf("could not record %s as filed: %v", d.File, err), true
		}
		return Outcome{d.File, "marked", "recorded as filed, not sent"}, nil, true
	case Skip:
		return Outcome{d.File, "skipped", "an earlier send was interrupted; not sent again"}, nil, true
	}
	did, look := d.MayHaveDone(f.Repo)
	return Outcome{d.File, "held", fmt.Sprintf("an earlier send was interrupted (%s) and may have %s: "+
		"check %s, then answer at a terminal\n%s", since, did, look, sys.TryLine("emu outbox --file"))}, nil, true
}

// Scan states of AssessScan.
const (
	ScanClean   = "clean"   // nothing found, or nothing to scan
	ScanFlagged = "flagged" // a rule matched
	ScanFailed  = "failed"  // the scan did not run
	ScanSkipped = "skipped" // gitleaks is not installed
)

// AssessScan runs scan over d's title and body (nil scan, or a draft with neither, is clean) and says what it found:
// one of the Scan states and, for flagged and failed, the refusal text (rules and places, never values).
func AssessScan(scan func(text string) ScanResult, d Draft) (state, why string) {
	if scan == nil || (d.Title == "" && d.Body == "") {
		return ScanClean, ""
	}
	res := scan(d.Title + "\n" + d.Body)
	switch {
	case res.Skipped:
		return ScanSkipped, "secret scan skipped: gitleaks not installed"
	case res.Failure != "":
		return ScanFailed, res.refusal()
	}
	if why := res.refusal(); why != "" {
		return ScanFlagged, why
	}
	return ScanClean, ""
}

// scan checks d for secrets; stop reports a refusal the owner has not overridden for this draft.
func (f Filer) scan(d Draft) (Outcome, bool) {
	state, why := AssessScan(f.Scan, d)
	if state == ScanSkipped {
		sys.Say(f.Log, sys.NoteLine, "%s: %s", d.File, why)
		return Outcome{}, false
	}
	if why == "" {
		return Outcome{}, false
	}
	if f.AcceptSecret[d.File] {
		sys.Say(f.Log, sys.WarnLine, "%s: %s; sending anyway (--accept-secret)", d.File, why)
		return Outcome{}, false
	}
	return Outcome{d.File, "refused", why}, true
}

func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	return lines[len(lines)-1]
}

// ShowDraft prints d as the owner confirms it: op, target, title or issue, labels, then the body between markers.
// cur is the target issue as gh reports it now (nil: not fetched, or Create). Draft text has no control characters
// (ParseDraft refuses them) and is sanitized again here, as is what gh reports.
func ShowDraft(w io.Writer, d Draft, target string, cur *Issue) {
	var b strings.Builder
	fmt.Fprintf(&b, "== %s\nop:     %s\nrepo:   %s\n", d.File, d.Op, target)
	switch {
	case d.Op == Create:
		fmt.Fprintf(&b, "title:  %s\n", sys.SanitizeLine(d.Title))
	case cur != nil:
		fmt.Fprintf(&b, "issue:  #%d %s\nnow:    %s\n", d.Issue, line(cur.Title), meta(ghItem{State: cur.State, Labels: cur.Labels}))
	default:
		fmt.Fprintf(&b, "issue:  #%d (title and state are fetched by emu outbox --file)\n", d.Issue)
	}
	if d.Op != Comment && d.Op != Close {
		fmt.Fprintf(&b, "labels: %s\n", sys.SanitizeLine(strings.Join(d.Labels, ", ")))
	}
	b.WriteString(summarize(d.Body))
	switch {
	case d.Body != "":
		// The body is the session's text: every line behind a gutter, so none can read as emu's own lines, and
		// fenced when stdout is read by a program (sys.OutputFence).
		fmt.Fprintf(&b, "body:   %d lines, %d bytes\n----- body -----\n%s----- end of %s -----\n",
			d.Lines(), len(d.Body), sys.OutputFence().Wrap("DRAFT BODY", gutter(sys.Sanitize(d.Body))), d.File)
	case d.Op == Close:
		b.WriteString("body:   (none: closed without a comment)\n")
	}
	_, _ = io.WriteString(w, b.String())
}

// minBlankRun is the shortest run of blank body lines the preview folds into one marked line.
const minBlankRun = 3

// Lines is the number of lines in d's body: 0 for none.
func (d Draft) Lines() int {
	if d.Body == "" {
		return 0
	}
	return strings.Count(strings.TrimSuffix(d.Body, "\n"), "\n") + 1
}

// gutter prefixes every line of body with "  | " and folds a run of blank lines into one marked line, so a long
// run cannot scroll the header out of view and no line of the body starts where emu's own lines do.
func gutter(body string) string {
	var b strings.Builder
	lines := strings.Split(strings.TrimSuffix(body, "\n"), "\n")
	for i := 0; i < len(lines); {
		j := i
		for j < len(lines) && strings.TrimSpace(lines[j]) == "" {
			j++
		}
		switch n := j - i; {
		case n >= minBlankRun:
			fmt.Fprintf(&b, "  | [... %d blank lines ...]\n", n)
			i = j
		case n > 0:
			for ; i < j; i++ {
				b.WriteString("  |\n")
			}
		default:
			b.WriteString("  | " + lines[i] + "\n")
			i++
		}
	}
	return b.String()
}

// Status is a draft's state for the listing: filed with its URL, refused for another repo, or ready with what it
// would send.
func Status(d Draft, target Repo, filed Filed) (string, string) {
	switch {
	case filed[d.Sum] != "":
		return "filed", filed[d.Sum]
	case target.IsZero():
		return "ready", "no issues_repo set for this repo"
	}
	if err := d.CheckRepo(target); err != nil {
		return "refused", err.Error()
	}
	detail := readyDetail(d)
	if since := filed.Sending(d.Sum); since != "" {
		did, look := d.MayHaveDone(target)
		detail = fmt.Sprintf("earlier send interrupted (%s), may have %s: check %s; --file asks before sending again; %s", since, did, look, detail)
	}
	return "ready", detail
}

// readyDetail is what a ready draft would send.
func readyDetail(d Draft) string {
	switch {
	case d.Op == Create || d.Op == AddLabel || d.Op == RemoveLabel:
		detail := "labels: " + strings.Join(d.Labels, ", ")
		if d.Body != "" {
			detail += fmt.Sprintf("; %d-byte body", len(d.Body))
		}
		return detail
	case d.Op == Close && d.Body == "":
		return "no comment"
	}
	return fmt.Sprintf("%d-byte comment", len(d.Body))
}

var (
	imageRe   = regexp.MustCompile(`(?i)!\[[^\]]*\]\(\s*<?([^)\s>]*)|<img\b[^>]*?\bsrc\s*=\s*["']?([^"'\s>]*)`)
	urlRe     = regexp.MustCompile(`(?i)https?://[^\s)>\]"'<]+`)
	mentionRe = regexp.MustCompile("(?:^|[^\\w`/@])@([A-Za-z0-9][A-Za-z0-9-]*(?:/[A-Za-z0-9_-]+)?)")
)

// summarize lists what a body carries besides visible text, one line each and only when there is something: link
// hosts, images with their hosts (GitHub's image proxy fetches them when the issue is viewed, so a path can carry
// data), @mentions and HTML comments (not rendered on GitHub).
func summarize(body string) string {
	var b strings.Builder
	imgs := map[string]bool{}
	nimg, imgHosts := 0, map[string]bool{}
	for _, m := range imageRe.FindAllStringSubmatch(body, -1) {
		nimg++
		u := m[1] + m[2]
		imgs[u] = true
		imgHosts[hostOf(u)] = true
	}
	linkHosts := map[string]bool{}
	for _, u := range urlRe.FindAllString(body, -1) {
		if !imgs[u] {
			linkHosts[hostOf(u)] = true
		}
	}
	mentions := map[string]bool{}
	for _, m := range mentionRe.FindAllStringSubmatch(body, -1) {
		mentions["@"+m[1]] = true
	}
	if len(linkHosts) > 0 {
		fmt.Fprintf(&b, "links:  %s\n", joined(linkHosts))
	}
	if nimg > 0 {
		fmt.Fprintf(&b, "images: %d (%s)\n", nimg, joined(imgHosts))
	}
	if len(mentions) > 0 {
		fmt.Fprintf(&b, "mentions: %s\n", joined(mentions))
	}
	if n := strings.Count(body, "<!--"); n > 0 {
		fmt.Fprintf(&b, "HTML comments: %d (not rendered on GitHub)\n", n)
	}
	return b.String()
}

// hostOf is the host of a URL, or "(relative)" for an image that names no host.
func hostOf(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "(relative)"
	}
	return sys.SanitizeLine(strings.ToLower(u.Host))
}

func joined(set map[string]bool) string {
	return strings.Join(slices.Sorted(maps.Keys(set)), ", ")
}

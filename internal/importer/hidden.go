package importer

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"slices"
	"strings"
	"unicode/utf8"

	repopkg "github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
)

// hiddenFile is a file whose added lines carry characters a diff does not show: zero-width, tag, filler and other
// format characters, noncharacters, bidi controls. count is the number of such characters over the imported range.
type hiddenFile struct {
	path  string
	count int
}

const hiddenHeading = "HIDDEN OR BIDI CHARACTERS (not visible in a diff):"

// hiddenLines is the review-level block for fs; "" when there are none. Paths are shown one per line, counts after.
func hiddenLines(fs []hiddenFile) string {
	if len(fs) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("   " + hiddenHeading + "\n")
	for _, f := range fs {
		fmt.Fprintf(&b, "     %s  (%d)\n", sys.SanitizeLine(f.path), f.count)
	}
	return b.String()
}

// hiddenRune reports the runes the report lists: everything Sanitize shows as a code point except C1 controls,
// which a diff shows as themselves only on terminals that obey them.
func hiddenRune(r rune) bool { return r >= 0xa0 && sys.ShownAsCodePoint(r) }

// hiddenScanMaxBytes is the inflated size above which a new blob is not scanned for hidden characters: the scan reads
// every added line through `git log -p`, which holds a whole file in memory to diff it. A variable so tests can use a
// small one; it is at least largeBlobBytes, the size from which sizeObjects lists a blob.
var hiddenScanMaxBytes int64 = 256 << 20

// maxUnscannableShown is how many oversized files refuseUnscannable names.
const maxUnscannableShown = 5

// refuseUnscannable refuses a branch that adds blobs over hiddenScanMaxBytes (large is sorted largest first), naming each
// file and its size: the scan would read them whole. Nothing is skipped, so a file over the limit never goes unscanned.
func refuseUnscannable(branch string, large []largeFile) error {
	var over []largeFile
	for _, f := range large {
		if f.size > hiddenScanMaxBytes {
			over = append(over, f)
		}
	}
	if len(over) == 0 {
		return nil
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s adds %d file(s) over the %s emu scans for hidden characters:", sys.SanitizeLine(branch), len(over), sys.Size(hiddenScanMaxBytes).Short())
	for i, f := range over {
		if i == maxUnscannableShown {
			fmt.Fprintf(&b, "\n  ... and %d more", len(over)-i)
			break
		}
		fmt.Fprintf(&b, "\n  %s  (%d bytes, %s)", sys.SanitizeLine(f.path), f.size, sys.Size(f.size).Short())
	}
	b.WriteString("\n  fix: delete it in the task's workspace or add it to .gitignore, then run the task again")
	return sys.RefuseNoTry(b.String())
}

// hiddenCommitHeader starts the line naming the commit whose diffs follow in scanHidden's patch.
const hiddenCommitHeader = "commit "

// scanHidden lists the files whose lines added anywhere in revs carry hiddenRune characters, sorted by path, without
// the lines of the commit and path pairs in taken. The patch is streamed line by line, never held whole.
func scanHidden(repo, revs string, taken map[commitPath]bool) ([]hiddenFile, error) {
	ctx, cancel := repoContext()
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", reviewArgv(repo, "-c", "core.quotePath=false", "-c", "log.showRoot=true", "log", "--src-prefix=a/", "--dst-prefix=b/", "-p",
		"--diff-merges=separate", "--no-renames", "--submodule=short", "--text", "--no-ext-diff", "--no-textconv", "--no-color", "--no-show-signature", "--format="+hiddenCommitHeader+"%H", revs)...)
	cmd.WaitDelay = waitDelay
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, repopkg.Bounded(ctx, err, "git log -p")
	}
	fs, scanErr := scanHiddenPatch(out, taken)
	_, _ = io.Copy(io.Discard, out)
	if err := cmd.Wait(); err != nil {
		return nil, repopkg.Bounded(ctx, err, "git log -p")
	}
	return fs, scanErr
}

// patchScanner is the state of scanHiddenPatch between chunks of a patch.
type patchScanner struct {
	files       []hiddenFile
	index       map[string]int
	file        string
	commit      string // the commit of the last commit header
	taken       map[commitPath]bool
	skip        bool // taken holds the current commit and file
	inHunk      bool
	added       bool // the current line is an added line
	collectName bool // the current line is a "+++ " file line
	name        []byte
	carry, buf  []byte // carry holds the start of a rune cut by the read boundary
}

// scanHiddenPatch reads a `git log -p` patch. Added lines are the lines starting with "+" after
// a hunk header, except in the commit and path pairs of taken; the "+++ " file line sits in the header that follows "diff --git ", so an added line that itself
// starts with "++ " is not mistaken for one.
func scanHiddenPatch(r io.Reader, taken map[commitPath]bool) ([]hiddenFile, error) {
	br := bufio.NewReaderSize(r, 64<<10)
	p := patchScanner{index: map[string]int{}, taken: taken}
	lineStart := true
	for {
		chunk, err := br.ReadSlice('\n')
		full := errors.Is(err, bufio.ErrBufferFull)
		if err != nil && !full && err != io.EOF {
			return nil, err
		}
		if lineStart {
			p.startLine(chunk)
		}
		p.chunk(chunk, full)
		if !full && p.collectName {
			p.file = headerPath(p.name)
			p.skip = p.taken[commitPath{p.commit, p.file}]
		}
		lineStart = !full
		if err == io.EOF {
			slices.SortFunc(p.files, func(a, b hiddenFile) int { return strings.Compare(a.path, b.path) })
			return p.files, nil
		}
	}
}

// startLine classifies a line by its first chunk.
func (p *patchScanner) startLine(chunk []byte) {
	p.added, p.collectName = false, false
	switch {
	case bytes.HasPrefix(chunk, []byte(hiddenCommitHeader)): // no line of a hunk starts with a letter
		p.inHunk, p.commit = false, strings.TrimRight(string(chunk[len(hiddenCommitHeader):]), "\n")
	case bytes.HasPrefix(chunk, []byte("diff --git ")):
		p.inHunk, p.file, p.skip = false, "", false
	case !p.inHunk && bytes.HasPrefix(chunk, []byte("+++ ")):
		p.collectName, p.name = true, p.name[:0]
	case bytes.HasPrefix(chunk, []byte("@@ ")):
		p.inHunk = true
	case p.inHunk && len(chunk) > 0 && chunk[0] == '+':
		p.added = !p.skip
	}
}

// chunk takes one read of the current line: full is true when the line goes on in the next read.
func (p *patchScanner) chunk(chunk []byte, full bool) {
	if p.collectName && len(p.name) < 4096 {
		p.name = append(p.name, chunk...)
	}
	if !p.added {
		return
	}
	p.buf = append(append(p.buf[:0], p.carry...), chunk...)
	data := p.buf
	p.carry = p.carry[:0]
	if full {
		data, p.carry = splitPartialRune(data, p.carry)
	}
	n := countHidden(data)
	if n == 0 {
		return
	}
	file := p.file
	if file == "" {
		file = "(unknown file)"
	}
	if i, ok := p.index[file]; ok {
		p.files[i].count += n
		return
	}
	p.index[file] = len(p.files)
	p.files = append(p.files, hiddenFile{path: file, count: n})
}

// splitPartialRune moves a trailing incomplete UTF-8 sequence of data into carry.
func splitPartialRune(data, carry []byte) ([]byte, []byte) {
	for k := 1; k < utf8.UTFMax && k <= len(data); k++ {
		tail := data[len(data)-k:]
		if utf8.RuneStart(tail[0]) {
			if !utf8.FullRune(tail) {
				return data[:len(data)-k], append(carry, tail...)
			}
			break
		}
	}
	return data, carry
}

func countHidden(b []byte) int {
	n := 0
	for len(b) > 0 {
		r, size := utf8.DecodeRune(b)
		if hiddenRune(r) {
			n++
		}
		b = b[size:]
	}
	return n
}

// headerPath is the path of a "+++ b/path" header line. git appends a tab to the name when it holds a space (also a quoted one; so a
// reader can tell where it ends) and writes one with a control character, quote or backslash C-quoted; the result is
// the path itself, as git ls-files -z and diff --raw -z give it.
func headerPath(line []byte) string {
	s := strings.TrimRight(string(line), "\r\n")
	s = strings.TrimSuffix(strings.TrimPrefix(s, "+++ "), "\t") // a tab in a name is never raw
	if strings.HasPrefix(s, `"`) {
		if name, ok := cUnquote(s); ok {
			return strings.TrimPrefix(name, "b/")
		}
		return s
	}
	return strings.TrimPrefix(s, "b/")
}

// cEscapes are the letters git writes after a backslash; cEscaped the bytes they stand for.
const (
	cEscapes = "abfnrtv"
	cEscaped = "\a\b\f\n\r\t\v"
)

// cUnquote undoes git's C-style quoting of a name: the text between the double quotes, with \a \b \f \n \r \t \v
// \\ \" and three-digit octal escapes. ok is false when s is not one whole quoted name.
func cUnquote(s string) (string, bool) {
	if len(s) < 2 || s[0] != '"' || s[len(s)-1] != '"' {
		return "", false
	}
	s = s[1 : len(s)-1]
	out := make([]byte, 0, len(s))
	for len(s) > 0 {
		c := s[0]
		s = s[1:]
		switch {
		case c == '"':
			return "", false
		case c != '\\':
			out = append(out, c)
		default:
			b, n, ok := cEscape(s)
			if !ok {
				return "", false
			}
			out, s = append(out, b), s[n:]
		}
	}
	return string(out), true
}

// cEscape is the byte the escape at the start of s (the text after a backslash) stands for and the length of the text.
func cEscape(s string) (b byte, n int, ok bool) {
	if s == "" {
		return 0, 0, false
	}
	if i := strings.IndexByte(cEscapes, s[0]); i >= 0 {
		return cEscaped[i], 1, true
	}
	if s[0] == '\\' || s[0] == '"' {
		return s[0], 1, true
	}
	if len(s) >= 3 && s[0] >= '0' && s[0] <= '3' && s[1] >= '0' && s[1] <= '7' && s[2] >= '0' && s[2] <= '7' {
		return (s[0]-'0')<<6 | (s[1]-'0')<<3 | (s[2] - '0'), 3, true
	}
	return 0, 0, false
}

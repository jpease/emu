package vm

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// consoleOOMTail bounds how much of each console file is read to look for the kernel's memory kills (D-521).
const consoleOOMTail = 1 << 20

// oomKill matches the kernel's "Out of memory: Killed process 123 (name)" line, also behind "Memory cgroup ". The
// name is the kernel's comm, at most 15 characters; anything else in it is not taken, as the console is the guest's.
var oomKill = regexp.MustCompile(`[Oo]ut of memory: Killed process (\d+) \(([A-Za-z0-9._+-]{1,15})\)`)

// oomFact says which processes the guest kernel killed for memory, from console text: "the guest kernel killed 2
// processes for memory (node x2, oxlint)"; "" when the text holds no kill. A pid on several lines counts once.
func oomFact(texts ...string) string {
	seen := map[string]bool{}
	names := map[string]int{}
	total := 0
	for _, text := range texts {
		for _, m := range oomKill.FindAllStringSubmatch(text, -1) {
			if !seen[m[1]] {
				seen[m[1]] = true
				names[m[2]]++
				total++
			}
		}
	}
	if total == 0 {
		return ""
	}
	list := make([]string, 0, len(names))
	for n := range names {
		list = append(list, n)
	}
	sort.Strings(list)
	const shown = 5
	for i, n := range list {
		if i == shown {
			list = append(list[:shown], fmt.Sprintf("%d more", len(list)-shown))
			break
		}
		if names[n] > 1 {
			list[i] = fmt.Sprintf("%s x%d", n, names[n])
		}
	}
	noun := "processes"
	if total == 1 {
		noun = "process"
	}
	return fmt.Sprintf("the guest kernel killed %d %s for memory (%s)", total, noun, strings.Join(list, ", "))
}

// fileTail is at most the last max bytes of the file at path; "" when it cannot be read.
func fileTail(path string, max int64) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer func() { _ = f.Close() }()
	if fi, err := f.Stat(); err == nil && fi.Size() > max {
		if _, err := f.Seek(fi.Size()-max, io.SeekStart); err != nil {
			return ""
		}
	}
	b, _ := io.ReadAll(io.LimitReader(f, max))
	return string(b)
}

// consoleOOM is oomFact over the tails of the console file in dir and its rotated copy.
func consoleOOM(dir string) string {
	c := filepath.Join(dir, linuxConsole)
	return oomFact(fileTail(c+".1", consoleOOMTail), fileTail(c, consoleOOMTail))
}

// noteGuestOOM tells the session's notes what the guest kernel killed for memory, before the clone, and with it the
// console, is deleted. A macOS guest has no console file, so it notes nothing.
func (s *session) noteGuestOOM() {
	if s.clone == "" {
		return
	}
	if fact := consoleOOM(s.clone); fact != "" {
		s.p.notes.NoteGuestOOM(fact)
	}
}

package repo

import (
	"regexp"
	"strings"

	"github.com/jpease/emu/internal/sys"
)

// MaxTaskName is the longest task name.
const MaxTaskName = 32

var taskNameShape = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// TaskName is a task's name (docs/design/host-tasks.md section 4.2): a short lowercase slug of letters, digits and
// single hyphens, at most MaxTaskName bytes, that neither starts nor ends with a hyphen. It is checked before it
// reaches a path, a volume name or a ref, where it is always one component; the caller sets it, never session text.
type TaskName struct{ s string }

// String is the name.
func (n TaskName) String() string { return n.s }

// ParseTaskName accepts a task name, or refuses it naming the rule.
func ParseTaskName(raw string) (TaskName, error) {
	if len(raw) > MaxTaskName || !taskNameShape.MatchString(raw) {
		return TaskName{}, sys.Errorf("task name %q: use 1 to %d lowercase letters, digits and single hyphens, not at either end",
			sys.SanitizeLine(raw), MaxTaskName)
	}
	return TaskName{raw}, nil
}

// TaskSuffixLen is the length of the hex suffix that makes each task workspace's slug new.
const TaskSuffixLen = 6

var hexSuffix = regexp.MustCompile(`^[0-9a-f]{6}$`)

// TaskSlug is the slug of one task workspace of the repo whose slug is parent: <parent>.<name>-<suffix>, where suffix
// is TaskSuffixLen hex digits drawn for each new task. It has a slug's shape (ParseSlug), so the workspace, its HOME,
// its records and its import refs (refs/agent/<task slug>/*) follow every rule a repo's slug does, and it is one ref
// component that is never the repo's own slug or a prefix of another task's. A name reused after its task was
// removed draws a new suffix, so it never reaches the earlier task's HOME or refs (docs/design/host-tasks.md section
// 4.3, D-134).
func TaskSlug(parent Slug, name TaskName, suffix string) (Slug, error) {
	if !hexSuffix.MatchString(suffix) || name.s == "" {
		return Slug{}, sys.Errorf("bad task workspace suffix %q", suffix)
	}
	return ParseSlug(parent.S + "." + name.s + "-" + suffix)
}

// IsTaskSlugOf reports whether s is a slug TaskSlug made for parent and name.
func IsTaskSlugOf(s, parent Slug, name TaskName) bool {
	rest, ok := strings.CutPrefix(s.S, parent.S+"."+name.s+"-")
	return ok && name.s != "" && hexSuffix.MatchString(rest)
}

// TaskOfSlug returns the task name of s when s is a task workspace's slug of the repo whose slug is parent.
func TaskOfSlug(s string, parent Slug) (TaskName, bool) {
	rest, ok := strings.CutPrefix(s, parent.S+".")
	i := strings.LastIndexByte(rest, '-')
	if !ok || i < 1 || !hexSuffix.MatchString(rest[i+1:]) {
		return TaskName{}, false
	}
	n, err := ParseTaskName(rest[:i])
	return n, err == nil
}

// TakeTask removes --task NAME from args and returns the task, nil without one. A repeated option is refused.
func TakeTask(args []string) ([]string, *TaskName, error) {
	rest := make([]string, 0, len(args))
	var task *TaskName
	for i := 0; i < len(args); i++ {
		if args[i] != "--task" {
			rest = append(rest, args[i])
			continue
		}
		if i+1 >= len(args) {
			return nil, nil, sys.UsageError{Msg: "--task needs a value"}
		}
		if task != nil {
			return nil, nil, sys.UsageError{Msg: "--task given twice"}
		}
		i++
		n, err := ParseTaskName(args[i])
		if err != nil {
			return nil, nil, sys.UsageError{Msg: err.Error()}
		}
		task = &n
	}
	return rest, task, nil
}

package repo

import (
	"path/filepath"
	"strings"

	"github.com/jpease/emu/internal/sys"
)

// WorkspaceName names one of a repo's workspaces (DECISIONS D-725). The zero value is the repo's own.
type WorkspaceName struct{ s string }

// String is the name, "" for the repo's own workspace.
func (n WorkspaceName) String() string { return n.s }

// Args is the --workspace option that names the workspace in a command line; none for the repo's own.
func (n WorkspaceName) Args() []string {
	if n.s == "" {
		return nil
	}
	return []string{"--workspace", n.s}
}

// Flag is Args as text with its leading space.
func (n WorkspaceName) Flag() string {
	if n.s == "" {
		return ""
	}
	return " --workspace " + n.s
}

// ParseWorkspaceName accepts a workspace name, which follows a task name's rule, or refuses it naming the rule.
func ParseWorkspaceName(raw string) (WorkspaceName, error) {
	if len(raw) > MaxTaskName || !taskNameShape.MatchString(raw) {
		return WorkspaceName{}, sys.Errorf("workspace name %q: use 1 to %d lowercase letters, digits and single hyphens, not at either end",
			sys.SanitizeLine(raw), MaxTaskName)
	}
	return WorkspaceName{raw}, nil
}

// TakeWorkspace removes --workspace NAME from args and returns the name, the zero one without it. A repeated option is
// refused, and so is one beside task: the two name different workspaces.
func TakeWorkspace(args []string, task *TaskName) ([]string, WorkspaceName, error) {
	rest := make([]string, 0, len(args))
	var name WorkspaceName
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] != "--workspace":
			rest = append(rest, args[i])
			continue
		case i+1 >= len(args):
			return nil, WorkspaceName{}, sys.UsageError{Msg: "--workspace needs a value"}
		case name != WorkspaceName{}:
			return nil, WorkspaceName{}, sys.UsageError{Msg: "--workspace given twice"}
		case task != nil:
			return nil, WorkspaceName{}, sys.UsageError{Msg: "--workspace and --task name different workspaces; give one"}
		}
		i++
		var err error
		if name, err = ParseWorkspaceName(args[i]); err != nil {
			return nil, WorkspaceName{}, sys.UsageError{Msg: err.Error()}
		}
	}
	return rest, name, nil
}

// NamedSlug is the slug of the workspace name of the repo whose own slug is parent: <directory>_<name>-<hash>, with
// parent's directory and hash (D-725). It has a slug's shape (ParseSlug). A name has no "_", and a task's slug goes on
// after the repo's with ".", so it is neither the repo's own slug nor a task's. The zero name gives parent.
func NamedSlug(parent Slug, name WorkspaceName) Slug {
	if name.s == "" {
		return parent
	}
	i := len(parent.S) - slugHashLen
	return Slug{S: parent.S[:i] + "_" + name.s + parent.S[i:]}
}

// slugHashLen is the length of a slug's "-" and hash.
const slugHashLen = 7

// NameOfSlug is the name of the workspace s of the repo whose own slug is parent; ok is false when s is no named
// workspace of that repo.
func NameOfSlug(s, parent Slug) (name WorkspaceName, ok bool) {
	i := len(parent.S) - slugHashLen
	if i < 0 {
		return WorkspaceName{}, false
	}
	rest, front := strings.CutPrefix(s.S, parent.S[:i]+"_")
	rest, back := strings.CutSuffix(rest, parent.S[i:])
	if !front || !back {
		return WorkspaceName{}, false
	}
	name, err := ParseWorkspaceName(rest)
	return name, err == nil
}

// SlugAt is the own slug of the repo recorded at path, which may be gone.
func SlugAt(path string) Slug {
	if real, err := filepath.EvalSymlinks(path); err == nil {
		path = real
	}
	return SlugFor(path)
}

// NameIn is the name of the workspace s of the repo at path; the zero name for its own, a task's or another repo's.
func NameIn(path string, s Slug) WorkspaceName {
	name, _ := NameOfSlug(s, SlugAt(path))
	return name
}

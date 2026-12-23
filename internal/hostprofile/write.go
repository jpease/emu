package hostprofile

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Write puts the profile on disk and returns the files whose content changed. A file is replaced by rename, so a
// tool that is running keeps the file it opened, and one that already has the right content is left alone. The
// directories are mode 700 and the files 600.
func Write(p Profile) ([]string, error) {
	dirs := append([]string{p.Dir}, p.MkDirs...)
	for _, f := range p.Files {
		dirs = append(dirs, filepath.Dir(f.Path))
	}
	for _, d := range dirs {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return nil, err
		}
	}
	var changed []string
	for _, f := range p.Files {
		if cur, err := os.ReadFile(f.Path); err == nil && string(cur) == f.Content {
			continue
		}
		if err := replaceFile(f); err != nil {
			return changed, err
		}
		changed = append(changed, f.Path)
	}
	return changed, nil
}

func replaceFile(f File) error {
	tmp, err := os.CreateTemp(filepath.Dir(f.Path), ".emu-profile-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err := tmp.WriteString(f.Content); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(f.Mode); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), f.Path)
}

// ParseOptions reads an options.json.
func ParseOptions(b []byte) (Options, error) {
	var o Options
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&o); err != nil {
		return Options{}, err
	}
	return o, o.Validate()
}

// LoadOptions reads the options a tool's profile was set up with. A missing file is fs.ErrNotExist.
func LoadOptions(dir string) (Options, error) {
	b, err := os.ReadFile(OptionsPath(dir))
	if err != nil {
		return Options{}, err
	}
	o, err := ParseOptions(b)
	if err != nil {
		return Options{}, fmt.Errorf("%s: %w", OptionsPath(dir), err)
	}
	return o, nil
}

// IsNotSetUp reports whether err says the profile has no options file, so was never set up.
func IsNotSetUp(err error) bool { return errors.Is(err, fs.ErrNotExist) }

// Untracked lists the repo's untracked and ignored paths, relative to it: a directory that holds nothing tracked is
// one entry ending in "/", so a dependency tree is one line of the sandbox's settings, not thousands. git does not
// descend into a submodule, so each initialised one, nested ones included, is listed on its own and its paths are
// prefixed with its directory. An uninitialised submodule holds no files and adds nothing. A symbolic link is left
// out: srt would deny what it leads to under the link's denial, and what it leads to has a rule of its own.
func Untracked(repo string) ([]string, error) {
	out, err := exec.Command("git", "-C", repo, "ls-files", "-z", "--others", "--directory").Output()
	if err != nil {
		return nil, fmt.Errorf("git ls-files in %s: %w", repo, err)
	}
	var paths []string
	for _, p := range strings.Split(string(out), "\x00") {
		if p == "" {
			continue
		}
		if st, err := os.Lstat(filepath.Join(repo, p)); err == nil && st.Mode()&fs.ModeSymlink != 0 {
			continue
		}
		paths = append(paths, p)
	}
	subs, err := exec.Command("git", "-C", repo, "ls-files", "-z", "--stage").Output()
	if err != nil {
		return nil, fmt.Errorf("git ls-files --stage in %s: %w", repo, err)
	}
	for _, rec := range strings.Split(string(subs), "\x00") {
		meta, sub, ok := strings.Cut(rec, "\t")
		if !ok || !strings.HasPrefix(meta, "160000 ") {
			continue
		}
		if _, err := os.Lstat(filepath.Join(repo, sub, ".git")); err != nil {
			continue
		}
		inner, err := Untracked(filepath.Join(repo, sub))
		if err != nil {
			return nil, err
		}
		for _, p := range inner {
			paths = append(paths, sub+"/"+p)
		}
	}
	return paths, nil
}

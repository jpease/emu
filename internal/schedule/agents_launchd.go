package schedule

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// launchdAgents is Agents on macOS: LaunchAgents in the user's launchd domain, their plists under
// ~/Library/LaunchAgents. launchctl runs launchctl with args; StdAgents (agents_darwin.go) passes runLaunchctl, tests a fake.
type launchdAgents struct {
	home      string
	uid       int
	launchctl func(args ...string) error
}

func (a launchdAgents) Definition(label string) string {
	return filepath.Join(a.home, "Library", "LaunchAgents", label+".plist")
}

func (a launchdAgents) target(label string) string { return fmt.Sprintf("gui/%d/%s", a.uid, label) }

func (a launchdAgents) Install(j Job) error {
	def := a.Definition(j.Label)
	for _, d := range []string{filepath.Dir(def), filepath.Dir(j.Log)} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return err
		}
	}
	if err := os.WriteFile(def, []byte(j.plist()), 0o644); err != nil {
		return err
	}
	if err := a.launchctl("bootstrap", fmt.Sprintf("gui/%d", a.uid), def); err != nil {
		_ = os.Remove(def)
		return err
	}
	return nil
}

func (a launchdAgents) Uninstall(label string) error {
	if err := a.launchctl("bootout", a.target(label)); err != nil && a.Loaded(label) {
		return err
	}
	if err := os.Remove(a.Definition(label)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

func (a launchdAgents) Loaded(label string) bool { return a.launchctl("print", a.target(label)) == nil }

func (a launchdAgents) Env(label string) (map[string]string, error) {
	data, err := os.ReadFile(a.Definition(label))
	if err != nil {
		return nil, err
	}
	return plistEnv(data)
}

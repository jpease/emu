package vm

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/sys"
)

// UIAutomation is whether macOS UI tests may drive a base image's desktop without an administrator's approval each time
// (#390). An administrator allows it once, in a dialog on the guest's own desktop, so only making a base can set it.
type UIAutomation string

// The values of --ui-automation. The zero value is a choice not made.
const (
	UIAutomationOn  UIAutomation = "on"
	UIAutomationOff UIAutomation = "off"
)

// parseUIAutomation reads a recorded choice; anything but on and off is none.
func parseUIAutomation(b []byte) UIAutomation {
	switch u := UIAutomation(strings.TrimSpace(string(b))); u {
	case UIAutomationOn, UIAutomationOff:
		return u
	default:
		return ""
	}
}

// createCommand is the emu vm golden create that repeats the choice u.
func createCommand(u UIAutomation) string {
	if u == "" {
		return "emu vm golden create"
	}
	return "emu vm golden create --ui-automation " + string(u)
}

// uiAutomationFile records whether the base allows UI automation. `golden create` writes it with the pins and
// `golden provision` corrects it from the guest; a base made before emu recorded it has none.
func (k keys) uiAutomationFile() string { return filepath.Join(k.dir, "ui-automation") }

func (k keys) readUIAutomation() UIAutomation {
	b, _ := os.ReadFile(k.uiAutomationFile())
	return parseUIAutomation(b)
}

// chooseUIAutomation is the choice this create goes by: the flag's, else that of the run it resumes. With neither, a
// last base that allowed UI automation is a refusal, so that a macOS upgrade does not drop it unnoticed.
func (e *env) chooseUIAutomation(asked UIAutomation) (UIAutomation, error) {
	if asked != "" {
		return asked, nil
	}
	b, _ := os.ReadFile(filepath.Join(e.img.partial(), manualMarker))
	if u := parseUIAutomation(b); u != "" {
		return u, nil
	}
	if e.keys.readUIAutomation() == UIAutomationOn {
		return "", sys.Errorf("the last base image allowed UI automation; say whether this one should\n%s\n%s",
			sys.TryLine(createCommand(UIAutomationOn)+" IPSW"), sys.TryLine(createCommand(UIAutomationOff)+" IPSW"))
	}
	return "", nil
}

// guestUIAutomation asks the running guest g. Apple documents neither sentence, so any other answer is an error.
func guestUIAutomation(ctx context.Context, g guest, l login) (UIAutomation, error) {
	out, err := g.output(ctx, l, remoteCommand("/usr/bin/automationmodetool"))
	if err != nil {
		return "", fmt.Errorf("automationmodetool: %w", err)
	}
	switch {
	case strings.Contains(out, "DOES NOT REQUIRE user authentication"):
		return UIAutomationOn, nil
	case strings.Contains(out, "requires user authentication"):
		return UIAutomationOff, nil
	}
	return "", fmt.Errorf("automationmodetool: no known state in %.200q", out)
}

// newBaseUIAutomation is the state of the base being made, once admin-setup.sh is done with it. One that differs from
// the choice made is an error: the admin's password is gone by now, so only a new base can have the other state.
func newBaseUIAutomation(ctx context.Context, g guest, l login, chosen UIAutomation, partial string) (UIAutomation, error) {
	got, err := guestUIAutomation(ctx, g, l)
	switch {
	case ctx.Err() != nil:
		return "", ctx.Err()
	case chosen != "" && err == nil && got != chosen, chosen == UIAutomationOn && err != nil:
		found := "it is " + string(got)
		if err != nil {
			found = err.Error()
		}
		return "", sys.Errorf("the new base image was to have UI automation %s: %s\n  delete %s, then start again\n%s",
			chosen, found, partial, sys.TryLine(createCommand(chosen)+" IPSW"))
	case err != nil:
		sys.Warn("cannot tell whether the base image allows UI automation; recording off: %v", err)
		return UIAutomationOff, nil
	}
	return got, nil
}

// baseUIAutomation is whether the base allows UI automation, asked of its booted clone g, whose answer corrects the
// record. An unreadable answer never changes the record: it is an error where the record says on, and off elsewhere, so
// that new wording from Apple stops nobody who did not choose it.
func (e *env) baseUIAutomation(ctx context.Context, g guest, l login) (bool, error) {
	recorded := e.keys.readUIAutomation()
	got, err := guestUIAutomation(ctx, g, l)
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	if err != nil {
		if recorded == UIAutomationOn {
			return false, fmt.Errorf("the base image should allow UI automation: %w", err)
		}
		sys.Warn("cannot tell whether the base image allows UI automation; provisioning without it: %v", err)
		return false, nil
	}
	if got == UIAutomationOff && recorded == UIAutomationOn {
		sys.Warn("the base image no longer allows UI automation; neither will this golden")
	}
	if got != recorded && (got == UIAutomationOn || recorded != "") {
		if err := config.WriteAtomic(e.keys.uiAutomationFile(), []byte(got+"\n"), 0o600); err != nil {
			return false, err
		}
	}
	return got == UIAutomationOn, nil
}

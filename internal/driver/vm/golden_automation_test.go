package vm

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// What automationmodetool prints, seen on macOS 27.2.1 and 27.3.1.
const (
	automationOn  = "Automation Mode is disabled.\nThis device DOES NOT REQUIRE user authentication to enable Automation Mode.\n"
	automationOff = "Automation Mode is disabled.\nThis device requires user authentication to enable Automation Mode.\n"
)

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// Where emu cannot set the image up, --ui-automation on takes the owner's step: it tells the script, names the dialog to
// approve and records the state the guest reports.
func TestCreateUIAutomationTakesTheManualStep(t *testing.T) {
	h, e := newSetupHost(t)
	h.automation = automationOn
	h.can = "no: the host runs macOS 26, and provisioning needs macOS 27\n"
	var err error
	stderr := captureStderr(t, func() { err = e.create(context.Background(), "", false, UIAutomationOn) })
	if err != nil {
		t.Fatal(err)
	}
	if args := h.starts[0].args; !slices.Contains(args, "--gui") {
		t.Errorf("emu-vm %q; want a window", args)
	}
	if h.asked != "on\n" {
		t.Errorf("the share's ui-automation holds %q, want on", h.asked)
	}
	for _, want := range []string{"the host runs macOS 26", "First macOS asks to allow UI automation", "emu vm golden create --ui-automation on\n"} {
		if !strings.Contains(stderr, want) {
			t.Errorf("output %q; want %q", stderr, want)
		}
	}
	if got := readFile(t, e.keys.uiAutomationFile()); got != "on\n" || !exists(e.img.base()) {
		t.Errorf("recorded %q, base %v; want on and the base", got, exists(e.img.base()))
	}
}

// A base whose state is not the one asked for is not published, and the goldens in use keep their pins.
func TestCreateUIAutomationFailsWithoutTheState(t *testing.T) {
	for _, tc := range []struct {
		name, tool string
		manual     bool
		asked      UIAutomation
	}{
		{"asked on, still off", automationOff, true, UIAutomationOn},
		{"asked on, unreadable", "Something new.\n", true, UIAutomationOn},
		{"asked off, allowed anyway", automationOn, true, UIAutomationOff},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, e := newSetupHost(t)
			h.automation = tc.tool
			var err error
			captureStderr(t, func() { err = e.create(context.Background(), "", tc.manual, tc.asked) })
			if err == nil || !strings.Contains(err.Error(), e.img.partial()) || !strings.Contains(err.Error(), "--ui-automation "+string(tc.asked)+" IPSW") {
				t.Errorf("err %v; want one that names the partial base and the command", err)
			}
			if exists(e.img.base()) {
				t.Error("the base was published")
			}
			if pin, admin := readFile(t, e.keys.known()), readFile(t, e.keys.adminUser()); pin != "OLD PIN\n" || admin != "admin\n" || exists(e.keys.uiAutomationFile()) {
				t.Errorf("pin %q, admin %q; want the old ones and no state recorded", pin, admin)
			}
		})
	}
}

// Set up with nobody there, a base without the state asked for is not published either. The installed macOS stays, for
// the same command again or --manual.
func TestCreateUnattendedUIAutomationFailsWithoutTheState(t *testing.T) {
	for name, tool := range map[string]string{"still off": automationOff, "unreadable": "Something new.\n"} {
		t.Run(name, func(t *testing.T) {
			h, e := newSetupHost(t)
			h.automation = tool
			var err error
			captureStderr(t, func() { err = e.create(context.Background(), "", false, UIAutomationOn) })
			if err == nil || !strings.Contains(err.Error(), "emu vm golden create --ui-automation on\n") || !strings.Contains(err.Error(), "--ui-automation on --manual") ||
				strings.Contains(err.Error(), "delete ") {
				t.Errorf("err %v; want one that names the command again and with --manual", err)
			}
			if exists(e.img.base()) || !exists(e.img.partial()) || exists(e.img.scratch(setupPurpose)) {
				t.Error("want the installed partial base alone")
			}
			keysHold(t, e, "OLD PIN\n", "admin\n")
			if exists(e.keys.uiAutomationFile()) {
				t.Error("a state was recorded")
			}
		})
	}
}

// Without the flag the state is recorded as found, and an unreadable one does not stop the base.
func TestCreateUIAutomationRecordsWhatItFinds(t *testing.T) {
	for tool, want := range map[string]string{automationOn: "on\n", automationOff: "off\n", "Something new.\n": "off\n"} {
		h, e := newSetupHost(t)
		h.automation = tool
		var err error
		captureStderr(t, func() { err = e.create(context.Background(), "", true, "") })
		if err != nil {
			t.Fatal(err)
		}
		if got := readFile(t, e.keys.uiAutomationFile()); got != want || h.asked != "off\n" {
			t.Errorf("%q: recorded %q, asked %q; want %q and off", tool, got, h.asked, want)
		}
	}
}

// After a base that allowed UI automation, the next one needs the choice made: before anything boots, and whether or not
// that base was ever provisioned.
func TestCreateRefusesToDropUIAutomation(t *testing.T) {
	for asked, tool := range map[UIAutomation]string{"": "", UIAutomationOn: automationOn, UIAutomationOff: automationOff} {
		t.Run("flag "+string(asked), func(t *testing.T) {
			h, e := newSetupHost(t)
			h.automation = tool
			writeFile(t, e.keys.uiAutomationFile(), "on\n")
			var err error
			captureStderr(t, func() { err = e.create(context.Background(), "", false, asked) })
			if asked != "" {
				if got := readFile(t, e.keys.uiAutomationFile()); err != nil || got != string(asked)+"\n" {
					t.Errorf("err %v, recorded %q; want a base with %s", err, got, asked)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), "--ui-automation on IPSW") || !strings.Contains(err.Error(), "--ui-automation off IPSW") {
				t.Errorf("err %v; want a refusal that names both commands", err)
			}
			if len(h.starts) != 0 {
				t.Errorf("started %v; want nothing", h.starts)
			}
		})
	}
}

// A run that resumes the manual step keeps the choice the first one was given, unless it is given another.
func TestCreateResumedKeepsUIAutomation(t *testing.T) {
	for asked, want := range map[UIAutomation]string{"": "on\n", UIAutomationOff: "off\n"} {
		h, e := newSetupHost(t)
		h.automation = automationOn
		if asked == UIAutomationOff {
			h.automation = automationOff
		}
		writeFile(t, filepath.Join(e.img.partial(), manualMarker), "on")
		var err error
		captureStderr(t, func() { err = e.create(context.Background(), "", false, asked) })
		if err != nil {
			t.Fatal(err)
		}
		if got := readFile(t, e.keys.uiAutomationFile()); h.asked != want || got != want {
			t.Errorf("flag %q: asked %q, recorded %q; want %q", asked, h.asked, got, want)
		}
	}
}

// A manual step that fails after admin-setup.sh leaves the pin of the goldens in use.
func TestCreateManualWritesPinsLast(t *testing.T) {
	h, e := newSetupHost(t)
	h.noVersion = true
	var err error
	captureStderr(t, func() { err = e.create(context.Background(), "", true, "") })
	if err == nil || !strings.Contains(err.Error(), "sw_vers") {
		t.Fatalf("err %v; want the failure after the script", err)
	}
	if pin, admin := readFile(t, e.keys.known()), readFile(t, e.keys.adminUser()); pin != "OLD PIN\n" || admin != "admin\n" {
		t.Errorf("pin %q, admin %q; want the old ones", pin, admin)
	}
}

// The base's own answer decides what a golden is built with and corrects the record. An unreadable answer is an error
// only where UI automation was chosen, and never changes the record.
func TestProvisionUIAutomation(t *testing.T) {
	for _, tc := range []struct {
		name, tool, record string
		want, fail         bool
		after              string
	}{
		{"on", automationOn, "on\n", true, false, "on\n"},
		{"on, set by hand", automationOn, "", true, false, "on\n"},
		{"off", automationOff, "off\n", false, false, "off\n"},
		{"off, older base", automationOff, "", false, false, ""},
		{"off, recorded on", automationOff, "on\n", false, false, "off\n"},
		{"unreadable, recorded on", "Something new.\n", "on\n", false, true, "on\n"},
		{"unreadable, not chosen", "Something new.\n", "", false, false, ""},
	} {
		h, e := newSetupHost(t)
		h.automation = tc.tool
		if tc.record != "" {
			writeFile(t, e.keys.uiAutomationFile(), tc.record)
		}
		var got bool
		var err error
		captureStderr(t, func() {
			got, err = e.baseUIAutomation(context.Background(), guest{r: h, host: "192.168.64.7", known: e.keys.known()}, login{user: "admin", key: e.keys.admin()})
		})
		if got != tc.want || (err != nil) != tc.fail {
			t.Errorf("%s: %v, %v; want %v, failure %v", tc.name, got, err, tc.want, tc.fail)
		}
		after, _ := os.ReadFile(e.keys.uiAutomationFile())
		if string(after) != tc.after {
			t.Errorf("%s: record %q, want %q", tc.name, after, tc.after)
		}
	}
}

// Only a golden that allows UI automation says so in its manifest, which is what the guest's checks go by, and keeps its
// display awake.
func TestProvisionUIAutomationManifest(t *testing.T) {
	for _, on := range []bool{true, false} {
		in := inputs{admin: "admin", uiAutomation: on}
		if got := strings.Contains(in.manifest(), "\nui-automation\ton\n"); got != on {
			t.Errorf("on %v: manifest %q", on, in.manifest())
		}
		f := &fakeRunner{reply: func(call) (string, error) { return "", nil }}
		captureStderr(t, func() {
			_ = provisioner{g: guest{r: f, host: "192.168.64.9", known: "/k"}, in: in}.run(context.Background())
		})
		if got := slices.ContainsFunc(f.ssh(), func(c call) bool { return c.remote() == asRoot("display-awake") }); got != on {
			t.Errorf("on %v: display-awake ran: %v", on, got)
		}
	}
}

// admin-setup.sh allows UI automation as the admin, not as root, while the password still exists; a refused dialog ends
// the script there; and once allowed, nothing asks again.
func TestAdminSetupUIAutomation(t *testing.T) {
	funcs := guestFuncs(t, adminSetup, "fail", "ui_allowed", "allow_ui_automation")
	for _, tc := range []struct {
		name            string
		allowed, refuse bool
		enables         int
		fail            bool
	}{
		{"approved", false, false, 1, false},
		{"refused", false, true, 1, true},
		{"rerun", true, false, 0, false},
	} {
		dir := t.TempDir()
		if tc.allowed {
			writeFile(t, filepath.Join(dir, "allowed"), "")
		}
		script := `set -euo pipefail
sudo() { [ "$1 $2" = "-u admin" ] || exit 9; shift 2; "$@"; }
automationmodetool() {
  if [ $# -eq 0 ]; then
    if [ -e "$D/allowed" ]; then printf '%s' "$ON"; else printf '%s' "$OFF"; fi
    return 0
  fi
  echo "$*" >>"$D/enable"
  [ -z "$REFUSE" ] || return 1
  touch "$D/allowed"
}
` + funcs + "\nallow_ui_automation admin\necho PASSWORD\n"
		cmd := exec.Command("/bin/bash", "-c", script)
		refuse := ""
		if tc.refuse {
			refuse = "1"
		}
		cmd.Env = append(os.Environ(), "D="+dir, "ON="+automationOn, "OFF="+automationOff, "REFUSE="+refuse)
		out, err := cmd.CombinedOutput()
		if (err != nil) != tc.fail || strings.Contains(string(out), "PASSWORD") == tc.fail {
			t.Errorf("%s: err %v\n%s", tc.name, err, out)
		}
		if tc.fail && !strings.Contains(string(out), "admin's password is unchanged") {
			t.Errorf("%s: output %q does not say the password is unchanged", tc.name, out)
		}
		calls, _ := os.ReadFile(filepath.Join(dir, "enable"))
		if n := strings.Count(string(calls), "enable-automationmode-without-authentication\n"); n != tc.enables {
			t.Errorf("%s: the tool ran %d times, want %d", tc.name, n, tc.enables)
		}
	}
	// The order in the script itself: the approval needs the password that replace_password removes.
	text := readFile(t, filepath.Join("..", "..", "..", guestDir, adminSetup))
	desktop, allow, replace := strings.Index(text, `allow_ui_from_desktop "$admin"`), strings.Index(text, `allow_ui_automation "$admin"`), strings.Index(text, `replace_password "$admin"`)
	if desktop < 0 || allow < 0 || replace < desktop || replace < allow {
		t.Errorf("allow_ui_from_desktop at %d, allow_ui_automation at %d, replace_password at %d; want the approvals first", desktop, allow, replace)
	}
}

// With nobody at the desktop, admin-setup.sh runs the tool in the session macOS logged the admin in to: again while that
// session is not up, and never past its limit. A tool that waits for the dialog is stopped, before the password is
// touched.
func TestAdminSetupUIAutomationFromTheDesktop(t *testing.T) {
	funcs := guestFuncs(t, adminSetup, "fail", "ui_allowed", "allow_ui_from_desktop")
	for _, tc := range []struct {
		name, tool string // tool is what the N-th run of automationmodetool does
		runs       int
		fail       bool
	}{
		{"accepted", `touch "$D/allowed"`, 1, false},
		{"no desktop yet", `if [ "$N" -lt 3 ]; then echo "Authentication failed or was cancelled."; return 1; fi; touch "$D/allowed"`, 3, false},
		{"macOS asks", `exec /bin/sh -c 'echo $$ >"$D/waits"; exec /bin/sleep 60'`, 1, true},
		{"rerun", `return 1`, 0, false},
	} {
		dir := t.TempDir()
		if tc.name == "rerun" {
			writeFile(t, filepath.Join(dir, "allowed"), "")
		}
		script := `set -euo pipefail
id() { echo 501; }
sleep() { /bin/sleep 0.1; }
launchctl() { [ "$1 $2" = "asuser 501" ] || exit 9; shift 2; "$@"; }
sudo() { [ "$1 $2" = "-u admin" ] || exit 9; shift 2; "$@"; }
automationmodetool() {
  if [ $# -eq 0 ]; then
    if [ -e "$D/allowed" ]; then printf '%s' "$ON"; else printf '%s' "$OFF"; fi
    return 0
  fi
  echo "$*" >>"$D/enable"
  N=$(grep -c . "$D/enable")
  ` + tc.tool + `
}
` + funcs + "\nallow_ui_from_desktop admin 10 \"$D/log\"\necho PASSWORD\n"
		cmd := exec.Command("/bin/bash", "-c", script)
		cmd.Env = append(os.Environ(), "D="+dir, "ON="+automationOn, "OFF="+automationOff)
		out, err := cmd.CombinedOutput()
		if (err != nil) != tc.fail || strings.Contains(string(out), "PASSWORD") == tc.fail {
			t.Errorf("%s: err %v\n%s", tc.name, err, out)
		}
		if tc.fail && !strings.Contains(string(out), "another run may work") {
			t.Errorf("%s: output %q does not say that another run may work", tc.name, out)
		}
		calls, _ := os.ReadFile(filepath.Join(dir, "enable"))
		if n := strings.Count(string(calls), "enable-automationmode-without-authentication\n"); n != tc.runs {
			t.Errorf("%s: the tool ran %d times, want %d", tc.name, n, tc.runs)
		}
		if b, err := os.ReadFile(filepath.Join(dir, "waits")); err == nil {
			if pid := strings.TrimSpace(string(b)); exec.Command("/bin/kill", "-0", pid).Run() == nil {
				t.Errorf("%s: the waiting tool %s still runs", tc.name, pid)
			}
		}
	}
}

// admin-setup.sh ends the automatic login emu had macOS set up and fails when anything of it stays.
func TestAdminSetupForgetAutoLogin(t *testing.T) {
	funcs := guestFuncs(t, adminSetup, "fail", "forget_auto_login")
	for _, tc := range []struct {
		name, deletes string
		fail          bool
	}{
		{"removed", `rm -f "$D/autoLoginUser"`, false},
		{"stays", `return 1`, true},
	} {
		dir := t.TempDir()
		for _, f := range []string{"kcpassword", "autoLoginUser"} {
			writeFile(t, filepath.Join(dir, f), "admin\n")
		}
		script := `set -euo pipefail
KCPASSWORD="$D/kcpassword"
defaults() { case "$1" in delete) ` + tc.deletes + ` ;; read) cat "$D/$3" ;; esac; }
` + funcs + "\nforget_auto_login\necho DONE\n"
		cmd := exec.Command("/bin/bash", "-c", script)
		cmd.Env = append(os.Environ(), "D="+dir)
		out, err := cmd.CombinedOutput()
		if (err != nil) != tc.fail || strings.Contains(string(out), "DONE") == tc.fail || exists(filepath.Join(dir, "kcpassword")) {
			t.Errorf("%s: err %v, kcpassword there: %v\n%s", tc.name, err, exists(filepath.Join(dir, "kcpassword")), out)
		}
	}
}

// admin-setup.sh names the admin in the share and goes on only once emu answers that it kept the name; without that
// answer it ends, before the password is touched.
func TestAdminSetupAwaitHost(t *testing.T) {
	funcs := guestFuncs(t, adminSetup, "fail", "await_host")
	for _, tc := range []struct {
		name, answer string
		fail         bool
	}{
		{"kept", "admin\n", false},
		{"no answer", "", true},
		{"kept another", "other\n", true},
	} {
		dir := t.TempDir()
		if tc.answer != "" {
			writeFile(t, filepath.Join(dir, "admin-kept"), tc.answer)
		}
		script := "set -euo pipefail\nsleep() { :; }\n" + funcs + "\nawait_host admin \"$D\" 3\necho PASSWORD\n"
		cmd := exec.Command("/bin/bash", "-c", script)
		cmd.Env = append(os.Environ(), "D="+dir)
		out, err := cmd.CombinedOutput()
		if (err != nil) != tc.fail || strings.Contains(string(out), "PASSWORD") == tc.fail {
			t.Errorf("%s: err %v\n%s", tc.name, err, out)
		}
		if got := readFile(t, filepath.Join(dir, "admin-name")); got != "admin\n" {
			t.Errorf("%s: admin-name %q", tc.name, got)
		}
	}
}

// The guest's checks look at UI automation only when the manifest names it, and then need both macOS's permission and a
// display that stays awake.
func TestAgentCheckUIAutomation(t *testing.T) {
	funcs := guestFuncs(t, agentScript, "check_ui_automation", "check_manifest")
	const awake, sleepy = "   PreventUserIdleDisplaySleep    1\n", "   PreventUserIdleDisplaySleep    0\n"
	for _, tc := range []struct {
		name, line, tool, pmset string
		want                    []string
	}{
		{"as built", "ui-automation\ton\n", automationOn, awake, []string{"ok: macOS UI tests", "ok: the display"}},
		{"not allowed", "ui-automation\ton\n", automationOff, awake, []string{"FAIL: macOS UI tests", "ok: the display"}},
		{"unreadable", "ui-automation\ton\n", "", awake, []string{"FAIL: macOS UI tests", "ok: the display"}},
		{"display sleeps", "ui-automation\ton\n", automationOn, sleepy, []string{"ok: macOS UI tests", "FAIL: the display"}},
		{"no line", "", automationOff, sleepy, nil},
	} {
		manifest := filepath.Join(t.TempDir(), "manifest")
		writeFile(t, manifest, "xcode\t17A1\n"+tc.line)
		script := `set -euo pipefail
ok() { echo "ok: $*"; }
no() { echo "FAIL: $*"; }
xcrun() { :; }
sleep() { :; }
automationmodetool() { printf '%s' "$TOOL"; }
pmset() { printf '%s' "$PMSET"; }
` + funcs + "\ncheck_manifest\n"
		cmd := exec.Command("/bin/bash", "-c", script)
		cmd.Env = append(os.Environ(), "MANIFEST="+manifest, "TOOL="+tc.tool, "PMSET="+tc.pmset)
		out, err := cmd.Output()
		if err != nil {
			t.Errorf("%s: %v", tc.name, err)
		}
		lines := slices.DeleteFunc(strings.Split(strings.TrimSpace(string(out)), "\n"), func(l string) bool { return strings.Contains(l, "/usr/local/bin") })
		if !slices.EqualFunc(lines, tc.want, strings.HasPrefix) {
			t.Errorf("%s: %q, want lines starting %q", tc.name, lines, tc.want)
		}
	}
}

// The LaunchDaemon provision.sh writes is a valid property list that keeps caffeinate running.
func TestDisplayAwakePlist(t *testing.T) {
	script := "AWAKE_LABEL=dev.emu.display-awake\n" + guestFuncs(t, provisionScript, "display_awake_plist") + "\ndisplay_awake_plist\n"
	out, err := exec.Command("/bin/bash", "-c", script).Output()
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"<string>dev.emu.display-awake</string>", "<string>/usr/bin/caffeinate</string>\n\t\t<string>-di</string>",
		"<key>RunAtLoad</key>\n\t<true/>", "<key>KeepAlive</key>\n\t<true/>"} {
		if !strings.Contains(string(out), want) {
			t.Errorf("no %q in\n%s", want, out)
		}
	}
	if plutil, err := exec.LookPath("plutil"); err == nil {
		cmd := exec.Command(plutil, "-lint", "-")
		cmd.Stdin = strings.NewReader(string(out))
		if msg, err := cmd.CombinedOutput(); err != nil {
			t.Errorf("plutil: %v\n%s", err, msg)
		}
	}
}

package cli

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/clipin"
	dockerdriver "github.com/jpease/emu/internal/driver/docker"
)

// healthy is a host with everything doctor looks for; a test breaks one thing at a time.
func healthy(goos string) doctorEnv {
	return doctorEnv{
		GOOS:          goos,
		ReapLoaded:    func() bool { return true },
		ReapScheduled: func(context.Context) bool { return true },
		DockerCLI:     func() error { return nil },
		Docker: func(_ context.Context, args ...string) (string, error) {
			return "1.2.3\n", nil
		},
		Image:            func(context.Context) error { return nil },
		ContainerRuntime: func(context.Context) (string, error) { return "runc, Docker's default", nil },
		Run: func(_ context.Context, name string, args ...string) (string, error) {
			if name == "swift" {
				return "Swift version 6.0.3 (swift-6.0.3-RELEASE)\n", nil
			}
			if strings.HasSuffix(name, "srt") {
				return "0.0.83\n", nil
			}
			return "/Applications/Xcode.app/Contents/Developer\n", nil
		},
		Look: func(string) (string, error) { return "/usr/local/bin/srt", nil },
		PFHelper: func(context.Context) ([]string, string, error) {
			return nil, "pf: ok", nil
		},
		EmuVM:             func(context.Context) []string { return nil },
		EnvFile:           func() (string, error) { return "/home/u/.config/emu/env", nil },
		ReapBinary:        func() (string, error) { return "/home/u/.local/bin/emu", nil },
		ReapLoadedProgram: func(context.Context) (string, error) { return "/home/u/.local/bin/emu", nil },
		ReapInstalled:     func() (string, error) { return "/home/u/.local/bin/emu", nil },
		ReapVersion:       func(context.Context, string) (string, error) { return "emu v1 abc assets d1", nil },
		OwnVersion:        func() (string, error) { return "emu v1 abc assets d1", nil },
		Source:            func() (string, string) { return "", "" },
		CommitsBehind:     func(context.Context, string, string) (int, error) { return 0, errGone },
		ProxyVM:           func() (string, string) { return "ready at 192.168.64.9", "" },
		SessionRoom:       func() (string, string) { return "32 GiB (half the host's memory): room for 5", "" },
		LinuxGolden:       func() []string { return nil },
		ProxyHelpers:      func() []string { return nil },
		LeftoverVolumes:   func(context.Context) ([]string, error) { return nil, nil },
		CLIPins:           func() (clipin.Active, []string, error) { return clipin.Active{}, nil, nil },
	}
}

var errGone = errors.New("gone")

// Each requirement, missing in turn, is reported by name with its fix, and nothing else is reported missing.
func TestDoctorNamesEachMissingRequirementAndItsFix(t *testing.T) {
	dockerFails := func(sub string) func(*doctorEnv) {
		return func(e *doctorEnv) {
			ok := e.Docker
			e.Docker = func(ctx context.Context, args ...string) (string, error) {
				if args[0] == sub {
					return "", errGone
				}
				return ok(ctx, args...)
			}
		}
	}
	for _, tc := range []struct {
		name     string
		goos     string
		break_   func(*doctorEnv)
		missing  string   // the check's name
		fix      string   // a piece of the fix command
		skipped  []string // checks that cannot run without it
		required bool
	}{
		{"docker CLI on Linux", "linux", func(e *doctorEnv) { e.DockerCLI = func() error { return errGone } },
			"docker CLI", "Docker Engine", []string{"docker daemon", "docker buildx (BuildKit)", "docker compose", "image", "container runtime"}, true},
		{"daemon on Linux", "linux", dockerFails("version"), "docker daemon", "systemctl start docker", []string{"image", "container runtime"}, true},
		{"buildx on Linux", "linux", dockerFails("buildx"), "docker buildx (BuildKit)", "docker-buildx-plugin", nil, true},
		{"compose on Linux", "linux", dockerFails("compose"), "docker compose", "docker-compose-plugin", nil, true},
		{"image", "linux", func(e *doctorEnv) {
			e.Image = func(context.Context) error { return errors.New("image emu:latest not found") }
		},
			"image", "emu build refresh", nil, true},
		{"container runtime", "linux", func(e *doctorEnv) {
			e.ContainerRuntime = func(context.Context) (string, error) { return "", errors.New("Docker has no runtime \"runsc\"") }
		}, "container runtime", "container_runtime in policy.toml", nil, true},
		{"emu-vm", "darwin", func(e *doctorEnv) {
			e.EmuVM = func(context.Context) []string { return []string{"emu-vm beside emu: no such file"} }
		}, "emu-vm", "just install", nil, true},
		{"pf helper", "darwin", func(e *doctorEnv) {
			e.PFHelper = func(context.Context) ([]string, string, error) {
				return []string{"/usr/local/libexec/emu/vm-pf: not installed"}, "", nil
			}
		}, "pf helper vm-pf and its sudoers rule", "emu vm install", nil, false},
		{"Linux golden", "darwin", func(e *doctorEnv) {
			e.LinuxGolden = func() []string { return []string{"vm_dir holds no Linux golden (run: emu vm golden linux)"} }
		}, "Linux golden", "emu vm golden linux", nil, true},
		{"proxy VM helper image", "darwin", func(e *doctorEnv) {
			e.ProxyHelpers = func() []string {
				return []string{"image.pin pins no mcpgw image for this emu's sources, and emu build has made none from them (emu-mcpgw:1a103a92c3db9b35)"}
			}
		}, "proxy VM helper images", "emu build base, then emu vm golden linux", nil, true},
		{"proxy VM failed", "darwin", func(e *doctorEnv) {
			e.ProxyVM = func() (string, string) { return "not running", "it failed: no Linux golden" }
		}, "proxy VM", "emu vm proxy status", nil, false},
		{"mem over the cap", "darwin", func(e *doctorEnv) {
			e.SessionRoom = func() (string, string) { return "", "no session with a mem of 16 GiB fits" }
		}, "VM memory cap", "raise vm_mem", nil, false},
		{"loaded reaper runs another program", "darwin", func(e *doctorEnv) {
			e.ReapLoadedProgram = func(context.Context) (string, error) { return "/old/build/bin/emu", nil }
		}, "program of loaded com.emu.reap", "just install", nil, false},
		{"srt", "darwin", func(e *doctorEnv) { e.Look = func(string) (string, error) { return "", errGone } },
			"srt (sandbox-runtime)", "npm install -g @anthropic-ai/sandbox-runtime", nil, false},
		{"srt too old", "darwin", func(e *doctorEnv) {
			e.Run = func(_ context.Context, name string, _ ...string) (string, error) {
				if strings.HasSuffix(name, "srt") {
					return "0.0.78\n", nil
				}
				return "Swift version 6.0.3\n", nil
			}
		}, "srt (sandbox-runtime)", "sandbox-runtime@latest", nil, false},
		{"LaunchAgent", "darwin", func(e *doctorEnv) { e.ReapLoaded = func() bool { return false } },
			"LaunchAgent com.emu.reap", "just install", nil, false},
		{"reaper runs another version", "darwin", func(e *doctorEnv) {
			e.ReapVersion = func(context.Context, string) (string, error) { return "emu v0 old assets d0", nil }
		}, "binary of com.emu.reap", "just install", nil, false},
		{"reaper binary does not run", "darwin", func(e *doctorEnv) {
			e.ReapVersion = func(context.Context, string) (string, error) { return "", errGone }
		}, "binary of com.emu.reap", "just install", nil, false},
		{"reaper on Linux", "linux", func(e *doctorEnv) { e.ReapScheduled = func(context.Context) bool { return false } },
			"scheduled `emu reap`", "crontab line `* * * * * $HOME/.local/bin/emu reap`", nil, false},
		{"env file", "linux", func(e *doctorEnv) {
			e.EnvFile = func() (string, error) { return "/home/u/.config/emu/env", errGone }
		}, "env file", "mode 600", nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := healthy(tc.goos)
			tc.break_(&env)
			checks := runDoctor(context.Background(), env)
			var report strings.Builder
			failed := printDoctor(&report, checks)
			for _, c := range checks {
				switch {
				case c.Name == tc.missing:
					if c.State != checkMissing || !strings.Contains(c.Fix, tc.fix) {
						t.Errorf("%s = state %d, fix %q; want missing with a fix naming %q", c.Name, c.State, c.Fix, tc.fix)
					}
					if c.Required != tc.required {
						t.Errorf("%s required = %v, want %v", c.Name, c.Required, tc.required)
					}
				case slices.Contains(tc.skipped, c.Name):
					if c.State != checkSkipped {
						t.Errorf("%s = state %d, want skipped behind %s", c.Name, c.State, tc.missing)
					}
				case c.State == checkMissing:
					t.Errorf("%s reported missing though only %s is", c.Name, tc.missing)
				}
			}
			if !strings.Contains(report.String(), tc.missing) || !strings.Contains(report.String(), "fix: ") ||
				!strings.Contains(report.String(), tc.fix) {
				t.Errorf("report does not name %q and its fix %q:\n%s", tc.missing, tc.fix, report.String())
			}
			if want := map[bool]int{true: 1, false: 0}[tc.required]; failed != want {
				t.Errorf("failed = %d, want %d", failed, want)
			}
		})
	}
}

// Xcode and Swift only build emu from source, so a tarball install without them (or with an old Swift) has no gap:
// they are skipped as optional, with no fix, and nothing is missing or failing.
func TestDoctorXcodeAndSwiftAreOptional(t *testing.T) {
	old := func(e *doctorEnv) {
		e.Run = func(_ context.Context, name string, _ ...string) (string, error) {
			if strings.HasSuffix(name, "srt") {
				return "0.0.83\n", nil
			}
			return "Swift version 5.9 (swift-5.9-RELEASE)\n", nil
		}
	}
	absent := func(e *doctorEnv) {
		ok := e.Run
		e.Run = func(ctx context.Context, name string, args ...string) (string, error) {
			if name == "swift" || name == "xcode-select" {
				return "", errGone
			}
			return ok(ctx, name, args...)
		}
	}
	for name, break_ := range map[string]func(*doctorEnv){"absent": absent, "old Swift": old} {
		t.Run(name, func(t *testing.T) {
			env := healthy("darwin")
			break_(&env)
			checks := runDoctor(context.Background(), env)
			var report strings.Builder
			if failed := printDoctor(&report, checks); failed != 0 {
				t.Errorf("%d failed:\n%s", failed, report.String())
			}
			seen := 0
			for _, c := range checks {
				if c.State == checkMissing {
					t.Errorf("%s missing: Xcode and Swift are optional", c.Name)
				}
				if c.Name == "Swift 6" {
					seen++
					if c.State != checkSkipped || !strings.Contains(c.Detail, "build emu from source") && !strings.Contains(c.Detail, "building from source") {
						t.Errorf("Swift 6 = state %d, detail %q; want skipped, source-only", c.State, c.Detail)
					}
				}
			}
			if seen != 1 {
				t.Errorf("Swift 6 reported %d times", seen)
			}
			if strings.Contains(report.String(), "fix: ") {
				t.Errorf("report offers a fix for an optional tool:\n%s", report.String())
			}
		})
	}
}

// A host with everything reports nothing missing, and Linux never asks for the macOS-only tools.
func TestDoctorHealthyAndPlatformGating(t *testing.T) {
	for _, goos := range []string{"darwin", "linux"} {
		env := healthy(goos)
		env.Run = func(_ context.Context, name string, _ ...string) (string, error) {
			if goos == "linux" {
				t.Errorf("linux ran %s", name)
			}
			if strings.HasSuffix(name, "srt") {
				return "0.0.83\n", nil
			}
			return "Swift version 6.1\n", nil
		}
		env.Look = func(n string) (string, error) {
			if goos == "linux" {
				t.Errorf("linux looked up %s", n)
			}
			return "/x/" + n, nil
		}
		env.EmuVM = func(context.Context) []string { t.Errorf("%s asked about emu-vm", goos); return nil }
		if goos == "darwin" {
			env.EmuVM = func(context.Context) []string { return nil }
		}
		env.PFHelper = func(context.Context) ([]string, string, error) {
			if goos == "linux" {
				t.Errorf("linux asked about vm-pf")
			}
			return nil, "", nil
		}
		if goos == "darwin" {
			// A macOS host needs no Docker (D-512): none installed is no problem.
			env.DockerCLI = func() error { return errGone }
			env.Docker = func(context.Context, ...string) (string, error) { t.Error("darwin ran docker"); return "", errGone }
		}
		var report strings.Builder
		checks := runDoctor(context.Background(), env)
		if failed := printDoctor(&report, checks); failed != 0 {
			t.Errorf("%s: %d failed on a healthy host:\n%s", goos, failed, report.String())
		}
		for _, c := range checks {
			if c.State == checkMissing {
				t.Errorf("%s: %s missing on a healthy host", goos, c.Name)
			}
		}
		if goos == "linux" && (strings.Contains(report.String(), "macOS") || strings.Contains(report.String(), "Desktop")) {
			t.Errorf("linux report names macOS or Docker Desktop:\n%s", report.String())
		}
	}
}

// Volumes of the earlier container route are one informational line naming the report and the removal, never a
// missing requirement: a macOS host whose only gap is them exits 0.
func TestDoctorLegacyVolumesAreNotAFailedRequirement(t *testing.T) {
	env := healthy("darwin")
	env.LeftoverVolumes = func(context.Context) ([]string, error) { return []string{"emu-ws-a-1", "emu-home-a-1"}, nil }
	var out strings.Builder
	if err := reportDoctor(&out, runDoctor(context.Background(), env), false); err != nil {
		t.Fatalf("exit status: %v\n%s", err, out.String())
	}
	for _, want := range []string{"Docker volumes", "emu doctor --legacy", "docker volume rm emu-ws-a-1 emu-home-a-1"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("report lacks %q:\n%s", want, out.String())
		}
	}
	if strings.Contains(out.String(), "MISSING") {
		t.Errorf("report names a missing check:\n%s", out.String())
	}
}

func TestSchedulesReap(t *testing.T) {
	const commented = "# * * * * * $HOME/.local/bin/emu reap"
	const active = "* * * * * $HOME/.local/bin/emu reap"
	for _, tc := range []struct {
		in   string
		want bool
	}{
		{"", false},
		{commented, false},
		{" \t# * * * * * emu reap", false},
		{active, true},
		{commented + "\n" + active, true},
		{"* * * * * emu reap # every minute", true},
		{"Wed 2026-12-23 12:00:00 UTC 40s left Wed 2026-12-23 11:59:00 UTC 19s ago emu-reap.timer emu-reap.service", true},
		{"0 3 * * * backup", false},
	} {
		if got := schedulesReap(tc.in); got != tc.want {
			t.Errorf("schedulesReap(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

func TestLaunchctlProgram(t *testing.T) {
	out := "gui/501/com.emu.reap = {\n\tstate = not running\n\tprogram = /Users/u/.local/bin/emu\n\targuments = {\n\t\t/Users/u/.local/bin/emu\n\t\treap\n\t}\n}\n"
	if got := launchctlProgram(out); got != "/Users/u/.local/bin/emu" {
		t.Errorf("program %q", got)
	}
	if got := launchctlProgram("nothing here"); got != "" {
		t.Errorf("program %q, want none", got)
	}
}

// A volume that could not be read does not count as holding nothing, and no removal is suggested for it.
func TestDoctorLegacyReportUnreadIsNotClean(t *testing.T) {
	scan := func(each func(dockerdriver.LegacyVolume)) error {
		each(dockerdriver.LegacyVolume{Volume: "emu-ws-old-2", Repo: "/r/old", Problem: "gone"})
		return nil
	}
	var out strings.Builder
	if err := legacyReport(context.Background(), &out, healthy("darwin"), scan); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"1 workspace volume(s)", "1 not read", "do not remove"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("report lacks %q:\n%s", want, out.String())
		}
	}
	for _, bad := range []string{"0 holding", "0 of them", "docker volume rm"} {
		if strings.Contains(out.String(), bad) {
			t.Errorf("report says %q of a volume it did not read:\n%s", bad, out.String())
		}
	}
}

// emu doctor --legacy prints each volume's repo, the commits the host repo lacks and its uncommitted files, and
// writes nothing; it is its own report, so --json and --task are refused with it.
func TestDoctorLegacyReport(t *testing.T) {
	scan := func(each func(dockerdriver.LegacyVolume)) error {
		each(dockerdriver.LegacyVolume{Volume: "emu-ws-app-1", Repo: "/r/app", Missing: 3, Branches: []string{"feat"}, Uncommitted: 2})
		each(dockerdriver.LegacyVolume{Volume: "emu-ws-old-2", Repo: "/r/old", Problem: "cannot compare with /r/old: gone"})
		return nil
	}
	var out strings.Builder
	if err := legacyReport(context.Background(), &out, healthy("darwin"), scan); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"emu-ws-app-1", "repo /r/app", "3 commit(s) the host repo lacks (branches feat); 2 uncommitted file(s)",
		"not read: cannot compare with /r/old: gone", "2 workspace volume(s), 1 holding work", "1 not read",
		"do not remove those", "remove one that was read", "nothing was changed"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("report lacks %q:\n%s", want, out.String())
		}
	}
	for _, args := range [][]string{{"--legacy", "--json"}, {"--legacy", "--task", "r"}} {
		if _, err := parseDoctor(args); err == nil {
			t.Errorf("%v accepted", args)
		}
	}
	if c, err := parseDoctor([]string{"--legacy"}); err != nil || !c.(doctorCommand).legacy {
		t.Errorf("--legacy: %v %v", c, err)
	}
}

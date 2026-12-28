package guide

import (
	"regexp"
	"strings"
	"testing"
)

// The pointer is the only text a task's agent is certain to see, so it must send the agent to the guide at the start
// and name the handoff note, not make reading conditional on pushing or filing.
func TestPromptPinsReadFirstAndHandoff(t *testing.T) {
	for _, want := range []string{File, "$EMU_CONTEXT", "at the start of the session", "before any other work", "~/emu-handoff.md", "Before you finish you must write"} {
		if !strings.Contains(Prompt, want) {
			t.Errorf("Prompt lacks %q: %s", want, Prompt)
		}
	}
	if strings.Contains(Prompt, "Before you push") {
		t.Errorf("Prompt makes reading the guide conditional: %s", Prompt)
	}
}

// A session asked to orchestrate tasks has no task tools; the guide must tell it to stop and name the launch command
// instead of improvising with its own subagents.
func TestTextTellsASessionWithoutTaskToolsToStop(t *testing.T) {
	wantInBoth(t, "task_start", "emu lead TOOL REPO", "say so and stop", "Do not stand in for them")
}

// The guide states what a session's tools and network do; these are the lines an agent acts on instead of learning by
// failing, so each must stay.
func TestTextStatesRefusalAndToolFacts(t *testing.T) {
	wantInBoth(t,
		"response 403", "Could not\n  resolve host", "next session only", "$EMU_NET", "registry proxy", "$npm_config_registry", "$EMU_GITHUB_URL", "a push is refused",
		"no `gh`, `sudo`", "`python3`", "$EMU_CPUS", "$EMU_MEM_BYTES", "137", "git-lfs", "claude run with -p",
		"Commit work in progress at each checkpoint",
	)
	for _, want := range []string{"no `docker` unless", "When $DOCKER_HOST is set", "ripgrep", "`nproc`"} {
		if !strings.Contains(Linux, want) {
			t.Errorf("Linux guide lacks %q", want)
		}
	}
}

// With an empty vm_tools a golden has Xcode's tools, bash and git-lfs. The macOS guide points at the golden's manifest
// for the rest and names no tool of the Linux image.
func TestMacOSGuideNamesNoToolTheGoldenLacks(t *testing.T) {
	if !strings.Contains(MacOS, "/etc/emu/manifest") {
		t.Error("macOS guide does not name the golden's manifest")
	}
	lacks := regexp.MustCompile(`(?i)\b(build-essential|cmake|jq|ripgrep|rg|fd|node|pnpm|yarn|bun|uv|cargo|rust|elixir|just|nproc|docker compose)\b|/proc/|\$DOCKER_HOST`)
	for _, m := range lacks.FindAllString(MacOS, -1) {
		t.Errorf("macOS guide names %q", m)
	}
}

// Import carries uncommitted work as a branch of its own, and a landing passes over it: an agent must not report it lost.
func TestTextSaysWhereUncommittedWorkGoes(t *testing.T) {
	wantInBoth(t, "`emu-wip-export`", "`emu land` leaves that branch out")
	for _, text := range []string{Linux, MacOS} {
		if strings.Contains(text, "stays behind") || strings.Contains(text, "takes commits only") {
			t.Error("guide says an import leaves uncommitted work behind")
		}
	}
}

func wantInBoth(t *testing.T, wants ...string) {
	t.Helper()
	for name, text := range map[string]string{"Linux": Linux, "macOS": MacOS} {
		for _, want := range wants {
			if !strings.Contains(text, want) {
				t.Errorf("%s guide lacks %q", name, want)
			}
		}
	}
}

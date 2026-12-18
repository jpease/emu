package guide

import (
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
	for _, want := range []string{"task_start", "emu lead TOOL REPO", "say so and stop", "Do not stand in for them"} {
		if !strings.Contains(Text, want) {
			t.Errorf("guide lacks %q", want)
		}
	}
}

// The guide states what a session's tools and network do; these are the lines an agent acts on instead of learning by
// failing, so each must stay.
func TestTextStatesRefusalAndToolFacts(t *testing.T) {
	for _, want := range []string{
		"response 403", "Could not\n  resolve host", "next session only", "$EMU_NET", "registry proxy",
		"no `gh`, `sudo`", "no `docker` unless", "`python3`", "$EMU_CPUS", "$EMU_MEM_BYTES", "137", "git-lfs", "claude run with -p",
		"Commit work in progress at each checkpoint", "When $DOCKER_HOST is set",
	} {
		if !strings.Contains(Text, want) {
			t.Errorf("guide lacks %q", want)
		}
	}
}

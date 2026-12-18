package hostprofile

import (
	"strings"
	"testing"
)

// The profile takes the setup marker and the default model from the owner's omp configuration and nothing else, and only
// when each is a plain value: a model name that is not one, or a number that is not one, is dropped.
func TestOwnerOMPSettings(t *testing.T) {
	for _, tc := range []struct {
		name, text, setup, model string
	}{
		{"both", "setupVersion: 3\ntheme:\n  dark: x\nmodelRoles:\n  default: anthropic/claude-sonnet-5-5\n  smol: other/m\n", "3", "anthropic/claude-sonnet-5-5"},
		{"quoted", "setupVersion: \"3\"\nmodelRoles:\n  default: 'openai/gpt-5.2'\n", "3", "openai/gpt-5.2"},
		{"neither", "theme:\n  dark: x\n", "", ""},
		{"model with a shell word", "modelRoles:\n  default: a; rm -rf /\n", "", ""},
		{"model too long", "modelRoles:\n  default: " + strings.Repeat("a", 65) + "\n", "", ""},
		{"setup not a number", "setupVersion: yes\n", "", ""},
		{"a nested default is not the role", "other:\n  default: a/b\n", "", ""},
	} {
		setup, model := OwnerOMPSettings(tc.text)
		if setup != tc.setup || model != tc.model {
			t.Errorf("%s: got (%q, %q), want (%q, %q)", tc.name, setup, model, tc.setup, tc.model)
		}
	}
}

// The omp overlay carries the two values when the owner has them and writes nothing for them otherwise, and a default
// model of another provider is named in the notes, since the profile reaches only Anthropic's host.
func TestOMPConfigCarriesTheOwnerSettings(t *testing.T) {
	cfg := ompConfig(Env{OMPSetupVersion: "3", OMPDefaultModel: "anthropic/claude-sonnet-5-5"}, Options{})
	for _, want := range []string{"setupVersion: 3\n", "modelRoles:\n  default: anthropic/claude-sonnet-5-5\n", "bash:\n  enabled: false\n"} {
		if !strings.Contains(cfg, want) {
			t.Errorf("config lacks %q:\n%s", want, cfg)
		}
	}
	if bare := ompConfig(Env{}, Options{}); strings.Contains(bare, "setupVersion") || strings.Contains(bare, "modelRoles") {
		t.Errorf("an owner with neither gets neither:\n%s", bare)
	}
	if n := providerNote(Env{OMPDefaultModel: "anthropic/x"}); n != nil {
		t.Errorf("an Anthropic model needs no note: %v", n)
	}
	if n := providerNote(Env{OMPDefaultModel: "openai/gpt-5.2"}); len(n) != 1 || !strings.Contains(n[0], "--domain") {
		t.Errorf("another provider's model is named: %v", n)
	}
}

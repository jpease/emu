package cli

import (
	"errors"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/ghctx"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
)

// assertSafeActions fails when an action is not a snake_case name with an emu command, or carries an override flag:
// allowed_actions never hands a lead agent the way past a security gate.
func assertSafeActions(t *testing.T, acts []sys.Action) {
	t.Helper()
	for _, a := range acts {
		if a.Action == "" || strings.Trim(a.Action, "abcdefghijklmnopqrstuvwxyz_") != "" || !strings.HasPrefix(a.Command, "emu ") {
			t.Errorf("action %+v is not a snake_case name with an emu command", a)
		}
		for _, bad := range []string{"--accept-risky", "--yes", "--force", "--allow", "--accept-secret", "--sum", "--reviewed"} {
			if strings.Contains(a.Command, bad) {
				t.Errorf("action %+v carries %s", a, bad)
			}
		}
	}
}

func TestOutboxAllowedActions(t *testing.T) {
	ready := newDraft("a.md", "body with `touch pwned` and $(id)")
	filed := newDraft("b.md", "sent")
	for _, tt := range []struct {
		name string
		ob   outbox
		want []sys.Action
	}{
		{"no drafts", yesOutbox(t, nil), nil},
		{"ready draft", yesOutbox(t, nil, ready), []sys.Action{{Action: "file", Command: "emu outbox --file /r"}}},
		{"only filed", func() outbox {
			ob := yesOutbox(t, nil, filed)
			ob.filed = ghctx.Filed{filed.Sum: "#1"}
			return ob
		}(), nil},
		{"no issues_repo", func() outbox {
			ob := yesOutbox(t, nil, ready)
			ob.target = ghctx.Repo{}
			return ob
		}(), nil},
		{"quarantined", func() outbox {
			ob := yesOutbox(t, nil, ready)
			ob.quarantined = errors.New("quarantined")
			return ob
		}(), nil},
		{"spaced repo path", func() outbox {
			ob := yesOutbox(t, nil, ready)
			ob.root = repo.Path{Root: "/my repo"}
			return ob
		}(), []sys.Action{{Action: "file", Command: "emu outbox --file '/my repo'"}}},
	} {
		d := tt.ob.doc()
		if d.AllowedActions == nil || len(d.AllowedActions) != len(tt.want) {
			t.Errorf("%s: actions = %#v, want %#v", tt.name, d.AllowedActions, tt.want)
			continue
		}
		for i, w := range tt.want {
			if d.AllowedActions[i] != w {
				t.Errorf("%s: action %d = %+v, want %+v", tt.name, i, d.AllowedActions[i], w)
			}
		}
		assertSafeActions(t, d.AllowedActions)
		for _, a := range d.AllowedActions {
			if strings.Contains(a.Command, "touch") || strings.Contains(a.Command, "a.md") {
				t.Errorf("%s: command %q carries draft text", tt.name, a.Command)
			}
		}
	}
}

// The no-issues_repo refusal of --file names the policy file the outbox was read with, quoted in the try line.
func TestRefuseFilingNamesThePolicyFile(t *testing.T) {
	ob := outbox{root: repo.Path{Root: "/r/app"}, policyFile: "/my cfg/policy.toml"}
	err := ob.refuseFiling()
	if err == nil || !strings.Contains(err.Error(), "table of /my cfg/policy.toml") ||
		!strings.Contains(err.Error(), "try: ${EDITOR:-vi} '/my cfg/policy.toml'") {
		t.Errorf("refuseFiling: %v", err)
	}
}

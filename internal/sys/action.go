package sys

import "strings"

// Action is one next step a lead agent may take, as `allowed_actions` lists it in --json output: a stable snake_case
// name and the runnable shell command for it. A command never carries an override (--accept-risky, --accept-secrets, --yes,
// --force, denied --allow) and never session-authored text beyond a host-validated branch name, quoted.
type Action struct {
	Action  string `json:"action"`
	Command string `json:"command"`
	// OwnerStep marks a step only the owner can take, at a terminal: no tool of the lead agent's surface runs it, so
	// the agent shows the command to the owner instead of trying it. Absent when false.
	OwnerStep bool `json:"owner_step,omitempty"`
}

// NewAction is the action name running words as one command line, each word shell-quoted.
func NewAction(name string, words ...string) Action {
	q := make([]string, len(words))
	for i, w := range words {
		q[i] = ShellQuote(w)
	}
	return Action{Action: name, Command: strings.Join(q, " ")}
}

// NewOwnerAction is NewAction for a step the owner takes at a terminal (Action.OwnerStep).
func NewOwnerAction(name string, words ...string) Action {
	a := NewAction(name, words...)
	a.OwnerStep = true
	return a
}

package ghctx

import (
	"fmt"
	"strings"

	"github.com/jpease/emu/internal/keyproxy"
)

// Exposed reports whether a tracker's visibility, as RepoVisibility reads it, may let strangers write its text.
// Only PRIVATE and INTERNAL are taken as closed: a visibility gh could not state counts as open.
func Exposed(visibility string) bool { return visibility != "PRIVATE" && visibility != "INTERNAL" }

// Reach is what the public-tracker rule (D-100) needs to know of a session that gets a tracker's text.
type Reach struct {
	Net      string                  // the network profile, llm or dev
	Task     bool                    // a task has no --net flag: its network is the policy's task_net, so messages name that key
	Tools    []keyproxy.ProviderTool // the repo's provider_tools
	OwnLogin bool                    // claude_login is in effect: the session uses the login made inside it
	// Unheld is the session's tool when the host holds no credential for it, so a login in HOME talks to the vendor
	// itself; "" otherwise. HoldFix is what gives the host one.
	Unheld, HoldFix string
	// GlobalAllowLLM and RepoAllowLLM: the global allow_llm and the repo's name a host.
	GlobalAllowLLM, RepoAllowLLM bool
	MCP                          []string // the repo's mcp servers with read or auto tools, which run without the owner
}

// webTools are the provider-side tools of r that reach the web from the provider's machines, past the profile.
func (r Reach) webTools() string {
	var out []string
	for _, t := range r.Tools {
		if t == keyproxy.WebSearch || t == keyproxy.WebFetch {
			out = append(out, string(t))
		}
	}
	return strings.Join(out, " ")
}

// widened is what lets the session reach past its network profile. llm_registry does not count (D-641), nor do
// code_execution and an mcp server with write tools only, whose calls the owner files.
func (r Reach) widened() string {
	var out []string
	if tools := r.webTools(); tools != "" {
		out = append(out, "provider_tools "+tools)
	}
	if r.OwnLogin {
		out = append(out, "claude_login")
	}
	if r.Unheld != "" {
		out = append(out, r.Unheld+" without a held credential")
	}
	if r.GlobalAllowLLM {
		out = append(out, "global allow_llm")
	}
	if r.RepoAllowLLM {
		out = append(out, "allow_llm")
	}
	if len(r.MCP) > 0 {
		out = append(out, "mcp "+strings.Join(r.MCP, " "))
	}
	return strings.Join(out, " and ")
}

// Exempt reports whether the rule leaves the session alone: it is on llm and nothing widens it.
func (r Reach) Exempt() bool { return r.Net == "llm" && r.widened() == "" }

// Warning is the line for staging the text of repo (visibility vis) into the session. It offers llm only where that
// profile alone would end the exposure.
func (r Reach) Warning(repo Repo, vis string) string {
	is := "is public"
	if vis != "PUBLIC" {
		is = "has an unreadable visibility, treated as public"
	}
	net, hint := "--net "+r.Net, "; use --net llm"
	if r.Task {
		net, hint = fmt.Sprintf("task_net %q", r.Net), `; set task_net = "llm"`
	}
	if w := r.widened(); w != "" {
		hint = ", widened by " + w
	}
	return fmt.Sprintf("issues_repo %s %s: anyone can write its text (%s%s)", repo, is, net, hint)
}

// WidenedFix are the refusal's lines on the edits that let a widened session have the text; "" when nothing widens it,
// and the profile is then the way out.
func (r Reach) WidenedFix() string {
	if r.widened() == "" {
		return ""
	}
	var edits, steps []string // edits are in the repo's table
	if tools := r.webTools(); tools != "" {
		edits = append(edits, "remove "+strings.ReplaceAll(tools, " ", " and ")+" from provider_tools")
	}
	if r.OwnLogin {
		edits = append(edits, "remove claude_login")
	}
	if r.RepoAllowLLM {
		edits = append(edits, "remove allow_llm")
	}
	if len(r.MCP) > 0 {
		edits = append(edits, "remove "+strings.Join(r.MCP, " and ")+" from mcp")
	}
	if r.Net != "llm" && r.Task {
		edits = append(edits, `set task_net = "llm"`)
	}
	if len(edits) > 0 {
		steps = append(steps, "in the repo's [repo] table of policy.toml, "+strings.Join(edits, " and "))
	}
	if r.GlobalAllowLLM {
		steps = append(steps, "remove the global allow_llm from policy.toml")
	}
	if r.Unheld != "" {
		steps = append(steps, r.HoldFix)
	}
	if r.Net != "llm" && !r.Task {
		steps = append(steps, "use --net llm")
	}
	return "\n  fix: " + strings.Join(steps, ", then ") +
		"\n  or: allow_public_tracker = true in the repo's [repo] table, which lets anyone's issue text reach such a session"
}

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

// widened are the policy keys that let the session reach past its network profile. llm_registry is not one (D-641).
func (r Reach) widened() string {
	var out []string
	if tools := r.webTools(); tools != "" {
		out = append(out, "provider_tools "+tools)
	}
	if r.OwnLogin {
		out = append(out, "claude_login")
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

// WidenedFix are the refusal's lines on the policy edits that let a widened session have the text; "" when nothing
// widens it, and the profile is then the way out.
func (r Reach) WidenedFix() string {
	var edits []string
	if tools := r.webTools(); tools != "" {
		edits = append(edits, "remove "+strings.ReplaceAll(tools, " ", " and ")+" from provider_tools")
	}
	if r.OwnLogin {
		edits = append(edits, "remove claude_login")
	}
	if len(edits) == 0 {
		return ""
	}
	if r.Net != "llm" && r.Task {
		edits = append(edits, `set task_net = "llm"`)
	}
	fix := "\n  fix: in the repo's [repo] table of policy.toml, " + strings.Join(edits, " and ")
	if r.Net != "llm" && !r.Task {
		fix += ", then use --net llm"
	}
	return fix + "\n  or: allow_public_tracker = true there, which lets anyone's issue text reach such a session"
}

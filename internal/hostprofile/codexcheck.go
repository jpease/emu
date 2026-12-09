package hostprofile

import (
	"fmt"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"
)

// codexFile is the part of a codex config.toml the checks read.
type codexFile struct {
	SandboxMode string         `toml:"sandbox_mode"`
	WebSearch   string         `toml:"web_search"`
	Features    map[string]any `toml:"features"`
	MCPServers  map[string]any `toml:"mcp_servers"`
	Hooks       map[string]any `toml:"hooks"`
	Workspace   struct {
		NetworkAccess bool `toml:"network_access"`
	} `toml:"sandbox_workspace_write"`
}

func parseCodexFile(text string) (codexFile, error) {
	var c codexFile
	_, err := toml.Decode(text, &c)
	return c, err
}

// runsOutside lists what codex starts outside its own sandbox: its MCP servers (by name, besides the allowed ones)
// and its hooks. codex's Seatbelt profile covers only the commands the model runs.
func (c codexFile) runsOutside(allowed []string) (servers []string, hooks bool) {
	for _, n := range sortedKeys(c.MCPServers) {
		if !slices.Contains(allowed, n) {
			servers = append(servers, n)
		}
	}
	return servers, len(c.Hooks) > 0 || c.Features["hooks"] == true
}

// codexPattern describes the pattern found in the owner's own configuration: MCP servers or hooks,
// which run outside codex's sandbox, in a config whose sandbox gives the commands it does confine network
// (sandbox_workspace_write.network_access = true). The empty string means the config does not have it.
func codexPattern(c codexFile, allowed []string) string {
	servers, hooks := c.runsOutside(allowed)
	if (len(servers) == 0 && !hooks) || !c.Workspace.NetworkAccess {
		return ""
	}
	return "MCP servers or hooks run outside codex's own sandbox, whose network is on: " + describeOutside(servers, hooks) +
		" can reach anything the owner can, and sandbox_workspace_write.network_access = true lets what they read leave the machine"
}

func describeOutside(servers []string, hooks bool) string {
	var parts []string
	if len(servers) > 0 {
		parts = append(parts, fmt.Sprintf("the MCP servers %s", strings.Join(servers, ", ")))
	}
	if hooks {
		parts = append(parts, "its hooks")
	}
	return strings.Join(parts, " and ")
}

// codexConfigProblems says what a changed config.toml of the profile lets codex do that the profile does not.
func codexConfigProblems(got string, o Options) []string {
	c, err := parseCodexFile(got)
	if err != nil {
		return []string{"not valid TOML: " + err.Error()}
	}
	var out []string
	for _, f := range []string{"shell_tool", "unified_exec"} {
		if c.Features[f] != false {
			out = append(out, fmt.Sprintf("shell re-enabled: features.%s is not false", f))
		}
	}
	if c.WebSearch != "disabled" && !o.Web {
		out = append(out, fmt.Sprintf("a web tool is back: web_search is %q", c.WebSearch))
	}
	allowed := []string{ServerName}
	for n := range o.MCP {
		allowed = append(allowed, n)
	}
	servers, hooks := c.runsOutside(allowed)
	if len(servers) > 0 {
		out = append(out, fmt.Sprintf("MCP servers %s are not in the profile", strings.Join(servers, ", ")))
	}
	if hooks {
		out = append(out, "hooks are configured: codex runs them outside its own sandbox")
	}
	if pat := codexPattern(c, allowed); pat != "" {
		out = append(out, pat)
	}
	return out
}

// checkCodexConfigs flags the codex configs outside the profile, which codex loads when it is run directly and the
// profile does not load: MCP servers and hooks in them run outside codex's own sandbox.
func checkCodexConfigs(in Input) []Finding {
	var out []Finding
	for _, path := range in.CodexConfigs {
		b, err := in.Read(path)
		if err != nil {
			continue
		}
		c, err := parseCodexFile(string(b))
		if err != nil {
			out = append(out, Finding{Warn, fmt.Sprintf("%s: not valid TOML: %v", path, err)})
			continue
		}
		if pat := codexPattern(c, nil); pat != "" {
			out = append(out, Finding{Warn, fmt.Sprintf("%s: %s. The profile does not load this file (it has a CODEX_HOME of its own), but `codex` run directly does, and its own sandbox does not confine those servers or hooks.", path, pat)})
		} else if servers, hooks := c.runsOutside(nil); len(servers) > 0 || hooks {
			out = append(out, Finding{Info, fmt.Sprintf("%s: %s run outside codex's own sandbox when codex is run directly; the profile does not load this file", path, describeOutside(servers, hooks))})
		}
	}
	return out
}

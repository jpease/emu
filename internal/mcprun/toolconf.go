package mcprun

import (
	"encoding/json"
	"strconv"

	"github.com/jpease/emu/internal/tool"
)

// cliName is a server's name in the agent CLI's configuration: the emu- prefix keeps a .mcp.json entry of the same
// name from colliding with it.
func cliName(server string) string { return "emu-" + server }

// ServerURL is where the session reaches server through the gateway at base (http://HOST:PORT).
func ServerURL(base, server string) string { return base + "/" + server + "/mcp" }

// ToolArgs are the arguments the session's tool gets ahead of its own to load the gateway's servers (design 5.3):
// claude a --mcp-config string, without --strict-mcp-config so the repo's own stdio servers still load; codex one
// -c mcp_servers.emu-NAME.url per server. Gemini takes its servers from a settings file (GeminiSettings), omp from a
// plugin directory (OmpArgs, OmpMCP), shell none.
func ToolArgs(t tool.Tool, base string, servers []string) []string {
	if len(servers) == 0 {
		return nil
	}
	switch t {
	case tool.ToolClaude:
		type entry struct {
			Type string `json:"type"`
			URL  string `json:"url"`
		}
		m := map[string]entry{}
		for _, s := range servers {
			m[cliName(s)] = entry{Type: "http", URL: ServerURL(base, s)}
		}
		b, _ := json.Marshal(map[string]any{"mcpServers": m}) // a map of strings always marshals
		return []string{"--mcp-config", string(b)}
	case tool.ToolCodex:
		var a []string
		for _, s := range servers {
			a = append(a, "-c", "mcp_servers."+cliName(s)+".url="+strconv.Quote(ServerURL(base, s)))
		}
		return a
	}
	return nil
}

// GeminiSettings is gemini-cli's system settings file for a session with MCP servers: mcpServers.emu-NAME.httpUrl
// per server, and, for a session whose key the forwarder holds, the API-key auth selection the image's
// /etc/emu-gemini-held-key.json carries, which this file replaces.
func GeminiSettings(base string, servers []string, held bool) []byte {
	type entry struct {
		HTTPURL string `json:"httpUrl"`
	}
	m := map[string]entry{}
	for _, s := range servers {
		m[cliName(s)] = entry{HTTPURL: ServerURL(base, s)}
	}
	settings := map[string]any{"mcpServers": m}
	if held {
		settings["security"] = map[string]any{"auth": map[string]any{"selectedType": "gemini-api-key"}}
	}
	b, _ := json.Marshal(settings) // maps of strings always marshal
	return append(b, '\n')
}

// GeminiSettingsEnv names the settings file for gemini-cli.
const GeminiSettingsEnv = "GEMINI_CLI_SYSTEM_SETTINGS_PATH"

// OmpArgs are an omp session's arguments ahead of its own for the gateway's servers: dir, which holds OmpMCP's file
// as .mcp.json and nothing else, as a plugin directory. omp 19.3.0 has no MCP flag or variable; a --plugin-dir root
// without a plugin.json is a Claude-style plugin whose root .mcp.json it loads, http servers included, naming each
// PLUGIN:NAME with PLUGIN the directory's name (pi-coding-agent discovery/claude-plugins.ts).
func OmpArgs(dir string) []string { return []string{"--plugin-dir", dir} }

// OmpMCP is the .mcp.json of an omp session's plugin directory (OmpArgs): mcpServers.emu-NAME, type http, per server.
func OmpMCP(base string, servers []string) []byte {
	type entry struct {
		Type string `json:"type"`
		URL  string `json:"url"`
	}
	m := map[string]entry{}
	for _, s := range servers {
		m[cliName(s)] = entry{Type: "http", URL: ServerURL(base, s)}
	}
	b, _ := json.Marshal(map[string]any{"mcpServers": m}) // a map of strings always marshals
	return append(b, '\n')
}

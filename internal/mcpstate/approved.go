// Package mcpstate is what the host keeps about MCP servers besides their logins (docs/design-mcp-gateway.md): the
// owner's tool approvals, the audit log and the queue of write calls, all under $EMU_STATE/mcp, files mode 600 in
// mode 700 directories. The gateway writes none of it; emu run and the emu mcp commands do.
package mcpstate

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/jpease/emu/internal/mcpauth"
	"github.com/jpease/emu/internal/mcpgw"
)

// Dir is $EMU_STATE/mcp.
func Dir(stateDir string) string { return filepath.Join(stateDir, "mcp") }

func approvedPath(stateDir, server string) string {
	return filepath.Join(Dir(stateDir), "approved", server+".json")
}

// Approvals are the owner's approved tool definitions of server, by tool name; none when the file is missing.
func Approvals(stateDir, server string) (map[string]mcpgw.Approval, error) {
	b, err := os.ReadFile(approvedPath(stateDir, server))
	if errors.Is(err, fs.ErrNotExist) {
		return map[string]mcpgw.Approval{}, nil
	}
	if err != nil {
		return nil, err
	}
	var m map[string]mcpgw.Approval
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, fmt.Errorf("%s: %w", approvedPath(stateDir, server), err)
	}
	if m == nil {
		m = map[string]mcpgw.Approval{}
	}
	return m, nil
}

// SaveApprovals replaces server's approvals.
func SaveApprovals(stateDir, server string, m map[string]mcpgw.Approval) error {
	p := approvedPath(stateDir, server)
	if err := mcpauth.PrivateDir(filepath.Dir(p)); err != nil {
		return err
	}
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return mcpauth.WriteFileAtomic(p, append(b, '\n'), 0o600)
}

// Command emu-taskctl is the MCP front of emu's task control surface (internal/taskctl, docs/design/host-tasks.md
// section 6.1, D-146). The lead agent's tool (Claude Code, Codex, omp) starts it as an MCP stdio server; it forwards
// every byte to the Unix socket `emu host serve REPO` listens on and every answer back, and holds no authority of its
// own. It is not the MCP gateway emu-mcpgw (#110), which serves remote MCP servers to sessions.
//
// usage: emu-taskctl SOCKET
package main

import (
	"fmt"
	"os"
	"strings"

	"github.com/jpease/emu/internal/taskctl/front"
)

const usage = `usage: emu-taskctl SOCKET

The MCP front of emu's task control surface: an MCP server on stdio that forwards to SOCKET, the socket
'emu host serve REPO' prints. Configure it in the host tool as an MCP server; it is not meant to be run by hand.
`

func main() {
	if len(os.Args) != 2 || strings.HasPrefix(os.Args[1], "-") {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	if err := front.Relay(os.Stdin, os.Stdout, os.Args[1]); err != nil {
		fmt.Fprintln(os.Stderr, "emu-taskctl: error:", err)
		os.Exit(1)
	}
}

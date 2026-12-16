//go:build !integration && !vm

package vm

// gatewayImage is the MCP gateway image a session's gateway runs in the proxy VM: the one its boot loaded.
func gatewayImage() string { return proxyGuestTag(roleMCPGW) }

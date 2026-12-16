//go:build integration || vm

package vm

import "os"

// testGatewayImageEnv names an MCP gateway image in the proxy VM's Docker to run in place of the one its boot loaded.
// Only an emu built with the integration or vm tag reads it, so the tests can run a gateway that trusts a test CA and
// reaches a fake server in the proxy VM; a production build has no such variable.
const testGatewayImageEnv = "EMU_TEST_MCPGW_IMAGE"

// gatewayImage is the MCP gateway image a session's gateway runs in the proxy VM.
func gatewayImage() string {
	if image := os.Getenv(testGatewayImageEnv); image != "" {
		return image
	}
	return proxyGuestTag(roleMCPGW)
}

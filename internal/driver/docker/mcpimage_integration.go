//go:build integration

package docker

import (
	"context"
	"os"
)

// testGatewayImageEnv names an MCP gateway image to run in place of the one built from the assets. Only an emu built
// with the integration tag reads it, so the tests can run a gateway that trusts a test CA and reaches a local fake
// server; a production build has no such variable.
const testGatewayImageEnv = "EMU_TEST_MCPGW_IMAGE"

// gatewayImage is the MCP gateway image a session with MCP servers runs.
func gatewayImage(ctx context.Context) (string, error) {
	if image := os.Getenv(testGatewayImageEnv); image != "" {
		return image, nil
	}
	return GatewayImage.Ensure(ctx)
}

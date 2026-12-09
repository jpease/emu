//go:build !integration

package docker

import "context"

// gatewayImage is the MCP gateway image a session with MCP servers runs.
func gatewayImage(ctx context.Context) (string, error) {
	return GatewayImage.Ensure(ctx)
}

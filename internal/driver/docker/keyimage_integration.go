//go:build integration

package docker

import (
	"context"
	"os"
)

// testKeyproxyImageEnv names a forwarder image to run in place of the one built from the assets. Only an emu built
// with the integration tag reads it, so the tests can run a forwarder whose upstream is a local server; a production
// build has no such variable.
const testKeyproxyImageEnv = "EMU_TEST_KEYPROXY_IMAGE"

// keyproxyImage is the key forwarder image a session with a held key runs.
func keyproxyImage(ctx context.Context) (string, error) {
	if image := os.Getenv(testKeyproxyImageEnv); image != "" {
		return image, nil
	}
	return KeyForwarderImage.Ensure(ctx)
}

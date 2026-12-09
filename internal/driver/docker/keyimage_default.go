//go:build !integration

package docker

import "context"

// keyproxyImage is the key forwarder image a session with a held key runs.
func keyproxyImage(ctx context.Context) (string, error) {
	return KeyForwarderImage.Ensure(ctx)
}

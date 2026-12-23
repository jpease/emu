package secretstore

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
)

// defaultKeychain is the login Keychain.
func defaultKeychain() Keychain { return SecurityKeychain{} }

// SecurityKeychain is the login Keychain, reached through /usr/bin/security.
type SecurityKeychain struct{}

const securityBin = "/usr/bin/security"

// securityNotFound is `security`'s exit status for an item that does not exist.
const securityNotFound = 44

func (SecurityKeychain) Key(account string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), dotenvxTimeout)
	defer cancel()
	out, err := run(ctx, baseEnv(), securityBin, "find-generic-password", "-s", KeychainService, "-a", account, "-w")
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == securityNotFound {
		return "", fmt.Errorf("%w: %w", ErrNoKey, err)
	}
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// SetKey stores the key. `security` takes the secret as an argument, so another process of the owner can read it
// from the process table for the moment it runs; the key is also in the Keychain for that process to ask for.
func (SecurityKeychain) SetKey(account, key string) error {
	ctx, cancel := context.WithTimeout(context.Background(), dotenvxTimeout)
	defer cancel()
	_, err := run(ctx, baseEnv(), securityBin, "add-generic-password", "-s", KeychainService, "-a", account, "-w", key)
	return err
}

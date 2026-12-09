package driver

import (
	"crypto/sha256"
	"errors"
	"io/fs"
	"os"
)

// Digest is the SHA-256 of a file's contents; Present is false when the file does not exist.
type Digest struct {
	Sum     [sha256.Size]byte
	Present bool
}

// DigestOf is the digest of content.
func DigestOf(content []byte) Digest { return Digest{Sum: sha256.Sum256(content), Present: true} }

// HelperPair is one root-owned helper's installed digest and the digest of the copy this binary ships.
type HelperPair struct {
	Name      string
	Installed Digest
	Shipped   Digest
}

// HelperDrift names each helper whose installed copy is missing or differs from the shipped one. A helper this
// binary does not ship cannot be reconciled by an update and is reported as such.
func HelperDrift(pairs []HelperPair) []string {
	var out []string
	for _, p := range pairs {
		switch {
		case !p.Shipped.Present:
			out = append(out, p.Name+": not shipped with this emu binary")
		case !p.Installed.Present:
			out = append(out, p.Name+": not installed")
		case p.Installed.Sum != p.Shipped.Sum:
			out = append(out, p.Name+": installed copy differs from this emu binary's")
		}
	}
	return out
}

// FileDigest hashes path; a nonexistent file yields an absent digest, any other read error is returned.
func FileDigest(path string) (Digest, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return Digest{}, nil
	}
	if err != nil {
		return Digest{}, err
	}
	return DigestOf(b), nil
}

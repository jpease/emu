package clipin

import (
	"encoding/json"
	"fmt"
)

// lockEntry is one package of a package-lock.json, as far as emu reads it.
type lockEntry struct {
	Version              string            `json:"version"`
	Resolved             string            `json:"resolved"`
	Integrity            string            `json:"integrity"`
	HasInstallScript     bool              `json:"hasInstallScript"`
	Link                 bool              `json:"link"`
	Dependencies         map[string]string `json:"dependencies"`
	OptionalDependencies map[string]string `json:"optionalDependencies"`
	Engines              map[string]string `json:"engines"`
}

// lockFile is a package-lock.json.
type lockFile struct {
	LockfileVersion int                  `json:"lockfileVersion"`
	Packages        map[string]lockEntry `json:"packages"`
}

// parseLock reads a package-lock.json and refuses one that is not lockfileVersion 3, the version npm ci of the
// image's and the golden's npm reads with every integrity value in packages.
func parseLock(b []byte) (lockFile, error) {
	var l lockFile
	if err := json.Unmarshal(b, &l); err != nil {
		return l, fmt.Errorf("package-lock.json: %w", err)
	}
	if l.LockfileVersion != 3 {
		return l, fmt.Errorf("package-lock.json is lockfileVersion %d, not 3", l.LockfileVersion)
	}
	if _, ok := l.Packages[""]; !ok {
		return l, fmt.Errorf("package-lock.json has no root package")
	}
	return l, nil
}

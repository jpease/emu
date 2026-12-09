package tool

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/secretstore"
)

type keyring struct{ key string }

func (k keyring) Key(string) (string, error) {
	if k.key == "" {
		return "", errors.New("item not found")
	}
	return k.key, nil
}
func (keyring) SetKey(string, string) error { return nil }

// useFakeStore makes the env file's store read through a fake dotenvx that prints json for `get`, as long as the
// Keychain gives the key "k".
func useFakeStore(t *testing.T, kc secretstore.Keychain, json string) {
	t.Helper()
	old := openStore
	t.Cleanup(func() { openStore = old })
	openStore = func(path string) *secretstore.Store {
		return &secretstore.Store{Path: path, Account: "env", Keys: kc, Bin: "dotenvx",
			Run: func(_ context.Context, env []string, _ string, args ...string) ([]byte, error) {
				if !slices.Contains(env, "DOTENV_PRIVATE_KEY_ENV=k") || !slices.Contains(args, "--strict") {
					return nil, errors.New("exit status 1")
				}
				return []byte(json), nil
			}}
	}
}

const encryptedEnv = `DOTENV_PUBLIC_KEY_ENV="03ab"

ANTHROPIC_API_KEY="encrypted:xx"
OPENAI_API_KEY="encrypted:yy"
CLAUDE_CODE_OAUTH_TOKEN!=printf cmd-token
`

// An encrypted env file yields the running tool's decrypted keys; a NAME!=COMMAND line in it still runs.
func TestProviderEnvEncrypted(t *testing.T) {
	cfg := writeEnv(t, encryptedEnv)
	useFakeStore(t, keyring{"k"}, `{"DOTENV_PUBLIC_KEY_ENV":"03ab","ANTHROPIC_API_KEY":"sk-a","OPENAI_API_KEY":"sk-o"}`)
	ran := 0
	got, err := providerEnv(cfg, ToolClaude, func(c string) ([]byte, error) { ran++; return []byte("cmd-token\n"), nil })
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(got)
	if want := []string{"ANTHROPIC_API_KEY=sk-a", "CLAUDE_CODE_OAUTH_TOKEN=cmd-token"}; !slices.Equal(got, want) {
		t.Errorf("= %q, want %q", got, want)
	}
	if ran != 1 {
		t.Errorf("ran %d commands", ran)
	}
}

// No Keychain key, or a key dotenvx rejects, aborts the start naming the file and no value.
func TestProviderEnvEncryptedFailures(t *testing.T) {
	for name, kc := range map[string]keyring{"no key": {}, "wrong key": {"nope"}} {
		cfg := writeEnv(t, encryptedEnv)
		useFakeStore(t, kc, `{"ANTHROPIC_API_KEY":"sk-a"}`)
		_, err := providerEnv(cfg, ToolClaude, func(string) ([]byte, error) { return []byte("x"), nil })
		if err == nil || !strings.Contains(err.Error(), "env file:") || strings.Contains(err.Error(), "sk-a") {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

// A plaintext env file is still read; the warning is printed once per process.
func TestProviderEnvPlaintextStillRead(t *testing.T) {
	cfg := writeEnv(t, "ANTHROPIC_API_KEY=lit\n")
	if _, err := os.Stat(filepath.Join(cfg.ConfigDir, "env")); err != nil {
		t.Fatal(err)
	}
	got, err := providerEnv(cfg, ToolClaude, nil)
	if err != nil || !slices.Equal(got, []string{"ANTHROPIC_API_KEY=lit"}) {
		t.Errorf("= %q, %v", got, err)
	}
}

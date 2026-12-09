package cli

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/secretstore"
	"github.com/jpease/emu/internal/sys"
)

const (
	secretsUsage = `usage: emu secrets encrypt
       emu secrets set NAME

The env file ~/.config/emu/env, encrypted at rest with dotenvx; the private key is in the login Keychain.
'emu secrets encrypt --help' and 'emu secrets set --help' describe each.
`
	secretsEncryptUsage = `usage: emu secrets encrypt

Encrypt the env file ($EMU_CONFIG/env, default ~/.config/emu/env) with dotenvx, once. dotenvx makes the keypair in a
private directory beside the file; the private key goes into the login Keychain (service emu-dotenvx, account env) and
the directory is removed. The encrypted file replaces the plaintext only after it decrypts with the Keychain key, so a
failure leaves the plaintext as it was. NAME=VALUE lines are encrypted; NAME!=COMMAND lines and comments stay as
written. A missing file becomes an empty encrypted store. A file that is already encrypted is refused.

Needs the dotenvx binary on PATH. A backup or snapshot made before still holds the plaintext: rotate the provider keys
that mattered. This protects the file at rest; another process running as you can ask the Keychain for the key.
`
	secretsSetUsage = `usage: emu secrets set NAME

Set NAME in the encrypted env file to the value on standard input (one line, newline trimmed), e.g.
'pbpaste | emu secrets set ANTHROPIC_API_KEY'. It is refused on a terminal, so the value is not typed into the shell
history. The old file is replaced only after the new one decrypts to the old secrets plus the new value; any failure
keeps the old file. A plaintext env file is refused: run emu secrets encrypt first.
`
)

type secretsEncryptCommand struct{}

func parseSecretsEncrypt(args []string) (Command, error) { return bare(secretsEncryptCommand{})(args) }

func envStore(c *config.Config) *secretstore.Store {
	return secretstore.New(filepath.Join(c.ConfigDir, "env"), secretstore.EnvAccount)
}

func (secretsEncryptCommand) Exec(c *config.Config) error {
	s := envStore(c)
	if err := s.Encrypt(); err != nil {
		return sys.Errorf("emu secrets encrypt: %v", err)
	}
	sys.Info("%s is encrypted; its private key is in the login Keychain (service %s, account %s)", s.Path, secretstore.KeychainService, s.Account)
	return nil
}

type secretsSetCommand struct{ name string }

func parseSecretsSet(args []string) (Command, error) {
	pos, err := operands(args, 1)
	if err != nil {
		return nil, err
	}
	if len(pos) != 1 {
		return nil, sys.UsageError{Msg: "emu secrets set needs a NAME"}
	}
	return secretsSetCommand{pos[0]}, nil
}

func (o secretsSetCommand) Exec(c *config.Config) error {
	if st, err := os.Stdin.Stat(); err != nil || st.Mode()&os.ModeCharDevice != 0 {
		return sys.Errorf("emu secrets set reads the value from standard input; pipe it in, e.g. pbpaste | emu secrets set %s", o.name)
	}
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil && line == "" {
		return sys.Errorf("emu secrets set: no value on standard input")
	}
	value := strings.TrimRight(line, "\r\n")
	if value == "" {
		return sys.Errorf("emu secrets set: the value is empty")
	}
	if err := envStore(c).Set(o.name, value); err != nil {
		return sys.Errorf("emu secrets set: %v", err)
	}
	fmt.Fprintf(os.Stderr, "==> %s set\n", o.name)
	return nil
}

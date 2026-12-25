package secretstore

import "errors"

// defaultKeychain is a key store that refuses: there is none for emu on Linux.
func defaultKeychain() Keychain { return noKeychain{} }

var errNoKeychain = errors.New("no key store on linux: keep the env file in plaintext or use NAME!=COMMAND")

type noKeychain struct{}

func (noKeychain) Key(string) (string, error)  { return "", errNoKeychain }
func (noKeychain) SetKey(string, string) error { return errNoKeychain }

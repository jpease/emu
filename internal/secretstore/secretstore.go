// Package secretstore reads and writes emu's host secrets kept in dotenvx-encrypted env files: the provider-key
// file (~/.config/emu/env) and the MCP OAuth token store. The dotenvx private key lives in the login Keychain
// (service "emu-dotenvx", one account per encrypted file, named after its public key); emu runs the dotenvx binary, with arguments and never a shell
// string, and hands it the key through its environment only.
//
// A write is crash-safe: the new content is made in a private directory beside the store, checked by decrypting it,
// fsynced and renamed over the old file, so a failure or a kill at any step leaves the old file whole.
//
// The limit: another process running as the owner can ask the Keychain for the key. The files are protected at rest
// (backups, Time Machine, copies), not against the live account.
package secretstore

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/jpease/emu/internal/sys"
)

// KeychainService is the Keychain item service holding each store's dotenvx private key.
const KeychainService = "emu-dotenvx"

// Seed is the one value Create writes into a new store, because dotenvx encrypts a file only when it has a value.
const Seed = "EMU_STORE"

const (
	publicPrefix   = "DOTENV_PUBLIC_KEY"
	privatePrefix  = "DOTENV_PRIVATE_KEY"
	dotenvxTimeout = 30 * time.Second
)

// ErrNotEncrypted is returned for a store file that has no dotenvx public key, i.e. plaintext.
var ErrNotEncrypted = errors.New("not dotenvx-encrypted")

// ErrAlreadyEncrypted is returned by Encrypt for a file that is encrypted already.
var ErrAlreadyEncrypted = errors.New("already encrypted")

// ErrNoKey is returned, wrapped, by Keychain.Key when the item does not exist.
var ErrNoKey = errors.New("no such Keychain item")

// Keychain holds the private keys.
type Keychain interface {
	// Key returns the private key stored for account; an error wrapping ErrNoKey when there is no such item.
	Key(account string) (string, error)
	// SetKey stores the private key for account. It never replaces an existing item.
	SetKey(account, key string) error
}

// Exec runs name with args and env (the child's whole environment) and returns its standard output.
type Exec func(ctx context.Context, env []string, name string, args ...string) ([]byte, error)

// Store is one encrypted env file.
type Store struct {
	Path    string   // the env file
	Account string   // the prefix of its private key's Keychain account
	Keys    Keychain // the Keychain
	Run     Exec     // runs dotenvx
	Bin     string   // the dotenvx binary
}

// New returns a store for path using the host key store and the dotenvx on PATH.
func New(path, account string) *Store {
	return &Store{Path: path, Account: account, Keys: defaultKeychain(), Run: run, Bin: "dotenvx"}
}

func run(ctx context.Context, env []string, name string, args ...string) ([]byte, error) {
	cmd := sys.CmdContext(ctx, name, args...)
	cmd.Env = env
	cmd.Dir = os.TempDir()
	var out, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &stderr
	if err := cmd.Run(); err != nil {
		// Standard error names the problem (a missing key, a bad file); dotenvx never prints a decrypted value there.
		return nil, fmt.Errorf("%w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return out.Bytes(), nil
}

// baseEnv is the environment of every dotenvx run. It is clean on purpose: dotenvx lets a variable already in its
// environment win over the file, which would let a host variable stand in for a stored secret.
func baseEnv() []string {
	env := []string{"HOME=" + os.Getenv("HOME"), "PATH=" + os.Getenv("PATH"), "NO_COLOR=1"}
	if t := os.Getenv("TMPDIR"); t != "" {
		env = append(env, "TMPDIR="+t)
	}
	return env
}

// flags turn off the dotenvx features emu must not have: its own key file lookups beyond the one named, the
// platform secret store, and third-party resolvers.
var flags = []string{"--no-armor", "--no-native", "--no-1password", "--no-bitwarden"}

// dotenvx runs `dotenvx sub opts... flags... [-- operands...]`; operands come after "--" so a value that starts
// with a dash is never read as an option.
func (s *Store) dotenvx(env []string, sub string, opts []string, operands ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), dotenvxTimeout)
	defer cancel()
	args := append(append([]string{sub}, opts...), flags...)
	if len(operands) > 0 {
		args = append(append(args, "--"), operands...)
	}
	return s.Run(ctx, append(baseEnv(), env...), s.Bin, args...)
}

var publicLine = regexp.MustCompile(`(?m)^` + publicPrefix + `(\w*)="?([0-9a-fA-F]+)"?(\s.*)?$`)

// publicKey is the suffix of the file's public key variable and the key itself; both are "" for plaintext.
func publicKey(content []byte) (suffix, key string) {
	m := publicLine.FindSubmatch(content)
	if m == nil {
		return "", ""
	}
	return string(m[1]), string(m[2])
}

// keyVar is the environment variable dotenvx reads the private key from for the file's content: the name of the
// file's public key variable with PUBLIC replaced by PRIVATE. It is "" for plaintext.
func keyVar(content []byte) string {
	suffix, key := publicKey(content)
	if key == "" {
		return ""
	}
	return privatePrefix + suffix
}

// keyAccount is the Keychain account of the private key of the encrypted content. It is named after the file's
// public key, which no other file shares and which stays with the file when it moves.
func (s *Store) keyAccount(content []byte) string {
	_, key := publicKey(content)
	return s.Account + ":" + key
}

// KeyAccount is the Keychain account of the store file's private key.
func (s *Store) KeyAccount() (string, error) {
	b, err := os.ReadFile(s.Path)
	if err != nil {
		return "", err
	}
	if !IsEncrypted(b) {
		return "", fmt.Errorf("%s: %w", s.Path, ErrNotEncrypted)
	}
	return s.keyAccount(b), nil
}

// privateKey looks up the key of the encrypted content. A store made by an earlier emu has its key under the bare
// prefix, asked for only when the named item does not exist: any other failure, a locked Keychain or a denied
// prompt, is the answer.
func (s *Store) privateKey(content []byte) (string, error) {
	account := s.keyAccount(content)
	key, err := s.Keys.Key(account)
	if errors.Is(err, ErrNoKey) {
		bare, berr := s.Keys.Key(s.Account)
		switch {
		case berr == nil:
			return bare, nil
		case !errors.Is(berr, ErrNoKey):
			account, err = s.Account, berr
		}
	}
	if err != nil {
		return "", fmt.Errorf("%s: no private key in the Keychain (service %s, account %s): %w", s.Path, KeychainService, account, err)
	}
	return key, nil
}

// IsEncrypted reports whether content is a dotenvx-encrypted env file.
func IsEncrypted(content []byte) bool { return keyVar(content) != "" }

// HasLiterals reports whether a plaintext env file has any NAME=VALUE line; lines NAME!=COMMAND and comments do
// not count, as they hold no secret.
func HasLiterals(content []byte) bool { return len(literalNames(content)) > 0 }

// EnvAccount is the Keychain account prefix of the provider-key env file.
const EnvAccount = "env"

// Encrypted reports whether the store file exists and is dotenvx-encrypted.
func (s *Store) Encrypted() (bool, error) {
	b, err := os.ReadFile(s.Path)
	if err != nil {
		return false, err
	}
	return keyVar(b) != "", nil
}

// All returns every secret of the store, decrypted. A plaintext file returns ErrNotEncrypted. A missing Keychain
// key, a wrong key and a value dotenvx cannot decrypt are errors; none of them prints a value.
func (s *Store) All() (map[string]string, error) {
	b, err := os.ReadFile(s.Path)
	if err != nil {
		return nil, err
	}
	return s.decrypt(s.Path, b)
}

// decrypt reads the file at path, whose content is b, with the store's Keychain key.
func (s *Store) decrypt(path string, b []byte) (map[string]string, error) {
	kv := keyVar(b)
	if kv == "" {
		return nil, fmt.Errorf("%s: %w", s.Path, ErrNotEncrypted)
	}
	key, err := s.privateKey(b)
	if err != nil {
		return nil, err
	}
	out, err := s.dotenvx([]string{kv + "=" + key}, "get", []string{"-f", path, "-fk", os.DevNull, "--strict"})
	if err != nil {
		return nil, fmt.Errorf("%s: dotenvx could not decrypt it: %w", s.Path, err)
	}
	var all map[string]string
	if err := json.Unmarshal(out, &all); err != nil {
		return nil, fmt.Errorf("%s: dotenvx printed something unreadable", s.Path)
	}
	for k := range all {
		if strings.HasPrefix(k, publicPrefix) {
			delete(all, k)
		}
	}
	return all, nil
}

// Get returns one secret; ok is false when the store has no such name.
func (s *Store) Get(name string) (value string, ok bool, err error) {
	all, err := s.All()
	if err != nil {
		return "", false, err
	}
	value, ok = all[name]
	return value, ok, nil
}

// lock takes an exclusive lock for a read-modify-write of the store, held until the returned func runs.
func (s *Store) lock() (func(), error) {
	f, err := os.OpenFile(s.Path+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		_ = f.Close()
		return nil, err
	}
	return func() { _ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN); _ = f.Close() }, nil
}

// Set writes name=value into the encrypted store. The old file is replaced only after the new one decrypts with
// the Keychain key and shows the new value and every other secret unchanged; any failure leaves it as it was and
// returns an error. The value is an argument of the dotenvx process, which another process of the owner can read
// from the process table for the moment it runs. A symbolic link is an error, as for Encrypt.
func (s *Store) Set(name, value string) error {
	unlock, err := s.lock()
	if err != nil {
		return err
	}
	defer unlock()
	if err := refuseSymlink(s.Path); err != nil {
		return err
	}
	old, err := os.ReadFile(s.Path)
	if err != nil {
		return err
	}
	before, err := s.decrypt(s.Path, old)
	if err != nil {
		return err
	}
	return s.replace(old, func(tmp string) error {
		if _, err := s.dotenvx(nil, "set", []string{"-f", tmp, "-fk", os.DevNull}, name, value); err != nil {
			return fmt.Errorf("dotenvx set %s: %w", name, err)
		}
		return nil
	}, func(after map[string]string) error {
		want := map[string]string{}
		for k, v := range before {
			want[k] = v
		}
		want[name] = value
		if !equal(after, want) {
			return errors.New("the new file does not hold the old secrets and the new value")
		}
		return nil
	})
}

// replace makes a copy of old in a private directory beside the store (under the store's own file name, which
// dotenvx's key naming follows), applies edit to it, checks the result with verify, and renames it over the store.
func (s *Store) replace(old []byte, edit func(tmp string) error, verify func(map[string]string) error) (err error) {
	dir := filepath.Dir(s.Path)
	work, err := os.MkdirTemp(dir, ".emu-secret-")
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(work)) }()
	tmp := filepath.Join(work, filepath.Base(s.Path))
	if err := os.WriteFile(tmp, old, 0o600); err != nil {
		return err
	}
	if err := edit(tmp); err != nil {
		return err
	}
	return s.commit(tmp, verify)
}

// commit checks the file at tmp, fsyncs it, makes it owner-only and renames it over the store.
func (s *Store) commit(tmp string, verify func(map[string]string) error) error {
	b, err := os.ReadFile(tmp)
	if err != nil {
		return err
	}
	after, err := s.decrypt(tmp, b)
	if err != nil {
		return err
	}
	if err := verify(after); err != nil {
		return fmt.Errorf("%s: %w; the old file is kept", s.Path, err)
	}
	f, err := os.OpenFile(tmp, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	err = f.Chmod(0o600)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	if err := os.Rename(tmp, s.Path); err != nil {
		return err
	}
	return syncDir(filepath.Dir(s.Path))
}

func syncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	err = d.Sync()
	return errors.Join(err, d.Close())
}

func equal(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if w, ok := b[k]; !ok || w != v {
			return false
		}
	}
	return true
}

var privateLine = regexp.MustCompile(`(?m)^` + privatePrefix + `\w*="?([0-9a-fA-F]+)"?(\s.*)?$`)

// Encrypt turns the plaintext file at the store's path into an encrypted one, or creates a new store holding only
// Seed when there is no file. dotenvx makes the keypair in a private directory beside the file; the private key
// goes into the Keychain and the directory is removed before Encrypt returns, so the key is never left on disk. The
// result is decrypted with the Keychain key and compared with the plaintext's values before it replaces the file, so
// a failure, or a value that would change, leaves the plaintext. A file that is already encrypted is an error, and so
// is a symbolic link. Lines dotenvx does not take as variables (NAME!=COMMAND, comments) stay as they are.
//
// The plaintext file's old blocks are not scrubbed, and a backup or snapshot taken before keeps it: rotate the keys
// that mattered.
func (s *Store) Encrypt() (err error) {
	unlock, err := s.lock()
	if err != nil {
		return err
	}
	defer unlock()
	if err := refuseSymlink(s.Path); err != nil {
		return err
	}
	plain, err := s.plaintext()
	if err != nil {
		return err
	}
	dir := filepath.Dir(s.Path)
	work, err := os.MkdirTemp(dir, ".emu-secret-")
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(work)) }()
	tmp := filepath.Join(work, filepath.Base(s.Path))
	if err := s.encryptCopy(tmp, filepath.Join(work, "keys"), plain); err != nil {
		return err
	}
	return s.commit(tmp, func(after map[string]string) error { return checkLiterals(plain, after) })
}

// encryptCopy writes plain to tmp, encrypts it there and moves the new private key from the file keys into the
// Keychain.
func (s *Store) encryptCopy(tmp, keys string, plain []byte) error {
	if err := os.WriteFile(tmp, quoteLiterals(plain), 0o600); err != nil {
		return err
	}
	if _, err := s.dotenvx(nil, "encrypt", []string{"-f", tmp, "-fk", keys}); err != nil {
		return fmt.Errorf("dotenvx encrypt: %w", err)
	}
	kb, err := os.ReadFile(keys)
	if err != nil {
		return fmt.Errorf("dotenvx made no key file: %w", err)
	}
	m := privateLine.FindSubmatch(kb)
	if m == nil {
		return errors.New("dotenvx made no private key")
	}
	encrypted, err := os.ReadFile(tmp)
	if err != nil {
		return err
	}
	if !IsEncrypted(encrypted) {
		return errors.New("dotenvx wrote no public key")
	}
	if err := s.Keys.SetKey(s.keyAccount(encrypted), string(m[1])); err != nil {
		return fmt.Errorf("storing the private key in the Keychain: %w", err)
	}
	return os.Remove(keys)
}

// refuseSymlink fails for a symbolic link: the rename would replace the link and leave the plaintext at its target,
// and following it would write into a directory emu does not own. A missing file passes.
func refuseSymlink(path string) error {
	st, err := os.Lstat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil
	case err != nil:
		return err
	case st.Mode()&fs.ModeSymlink == 0:
		return nil
	}
	target, err := os.Readlink(path)
	if err != nil {
		return err
	}
	return fmt.Errorf("%s is a symbolic link to %s; move that file to %s first", path, target, path)
}

// plaintext is what Encrypt hands dotenvx: the store file, or Seed alone when there is none. A file with no NAME=VALUE
// line (only NAME!=COMMAND lines and comments) gets Seed added, because dotenvx encrypts nothing and makes no keypair
// there; later `emu secrets set` values then land encrypted. An encrypted file is an error.
func (s *Store) plaintext() ([]byte, error) {
	plain, err := os.ReadFile(s.Path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return []byte(Seed + "=1\n"), nil
	case err != nil:
		return nil, err
	case keyVar(plain) != "":
		return nil, fmt.Errorf("%s is %w", s.Path, ErrAlreadyEncrypted)
	case HasLiterals(plain):
		return plain, nil
	}
	if len(plain) > 0 && plain[len(plain)-1] != '\n' {
		plain = append(plain, '\n')
	}
	return append(plain, Seed+"=1\n"...), nil
}

var nameLine = regexp.MustCompile(`^\s*(?:export\s+)?([A-Za-z_][A-Za-z0-9_.]*)\s*=`)

// literalLine matches the lines emu itself reads as literals: the value is everything after the first '='.
var literalLine = regexp.MustCompile(`^([A-Za-z_][A-Za-z0-9_.]*)=(.*)$`)

const quotes = "\"'`"

// assignment is a line of an env file that sets a variable.
type assignment struct {
	line      int    // index in the file's lines
	name      string // the variable
	multiline bool   // its quoted value goes on over later lines
}

// assignments lists the variables lines set. The later lines of a multi-line value are part of that value, even
// where they look like NAME=VALUE (the padding of a base64 line).
func assignments(lines []string) []assignment {
	var out []assignment
	for i := 0; i < len(lines); i++ {
		m := nameLine.FindStringSubmatch(lines[i])
		if m == nil {
			continue
		}
		end := closingLine(lines, i, lines[i][len(m[0]):])
		out = append(out, assignment{line: i, name: m[1], multiline: end > i})
		i = end
	}
	return out
}

// closingLine is the index of the line that closes the quoted value which rest, the text after '=' on line i, opens.
// It is i for an unquoted value, one closed on its own line, and one never closed.
func closingLine(lines []string, i int, rest string) int {
	rest = strings.TrimLeft(rest, " \t")
	if rest == "" || !strings.ContainsRune(quotes, rune(rest[0])) || closes(rest[1:], rest[0]) {
		return i
	}
	for j := i + 1; j < len(lines); j++ {
		if closes(lines[j], rest[0]) {
			return j
		}
	}
	return i
}

// closes reports whether s holds an unescaped quote q.
func closes(s string, q byte) bool {
	for i := range len(s) {
		if s[i] == q && (i == 0 || s[i-1] != '\\') {
			return true
		}
	}
	return false
}

// literalNames lists the variable names dotenvx will encrypt in a plaintext file.
func literalNames(plain []byte) []string {
	var names []string
	for _, a := range assignments(strings.Split(string(plain), "\n")) {
		names = append(names, a.name)
	}
	return names
}

// quoteLiterals puts each literal value in single quotes, where dotenvx neither expands nor cuts it. An empty value,
// one that opens a quote and one holding a single quote stay as written.
func quoteLiterals(plain []byte) []byte {
	lines := strings.Split(string(plain), "\n")
	for _, a := range assignments(lines) {
		m := literalLine.FindStringSubmatch(strings.TrimSuffix(lines[a.line], "\r"))
		if a.multiline || m == nil || m[2] == "" || strings.ContainsRune(quotes, rune(m[2][0])) || strings.Contains(m[2], "'") {
			continue
		}
		lines[a.line] = m[1] + "='" + m[2] + "'"
	}
	return []byte(strings.Join(lines, "\n"))
}

// checkLiterals compares the decrypted values with what the plaintext held: every variable is there, and every
// literal reads back as emu read it, a value in matching quotes without them. A multi-line value is checked for
// presence only. The error names a variable and never a value.
func checkLiterals(plain []byte, after map[string]string) error {
	lines := strings.Split(string(plain), "\n")
	want := map[string]string{}
	for _, a := range assignments(lines) {
		if _, ok := after[a.name]; !ok {
			return fmt.Errorf("%s was lost in encryption", a.name)
		}
		m := literalLine.FindStringSubmatch(strings.TrimSuffix(lines[a.line], "\r"))
		switch {
		case m == nil: // not a line emu reads
		case a.multiline:
			delete(want, a.name)
		default:
			want[a.name] = unquote(m[2])
		}
	}
	for _, name := range slices.Sorted(maps.Keys(want)) {
		if after[name] != want[name] {
			return fmt.Errorf("the value of %s would change in encryption", name)
		}
	}
	return nil
}

// unquote strips the matching quotes around v.
func unquote(v string) string {
	if len(v) > 1 && strings.ContainsRune(quotes, rune(v[0])) && v[len(v)-1] == v[0] {
		return v[1 : len(v)-1]
	}
	return v
}

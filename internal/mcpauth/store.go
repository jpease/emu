// Package mcpauth is the host side of the MCP gateway's OAuth (docs/design/mcp-gateway.md, section 4): emu mcp
// login, logout and status, and the token refresh emu run and emu mcp file call. Sessions never see any of it. Token
// records live in one store, $EMU_STATE/mcp/tokens.env, read and written only through SecretStore: an
// internal/secretstore store (dotenvx, key in the login Keychain) once the owner has encrypted the env file, a mode
// 600 plaintext file until then.
package mcpauth

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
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

	"github.com/jpease/emu/internal/secretstore"
	"github.com/jpease/emu/internal/sys"
)

// SecretStore is what the token code reads and writes records through. *secretstore.Store satisfies it as it is. A
// logout writes an empty value, which reads as no login.
type SecretStore interface {
	Get(name string) (string, bool, error)
	Set(name, value string) error
}

// StoreAccount is the Keychain account prefix of the MCP token store's dotenvx key.
const StoreAccount = "mcp"

// Record is one server's login: everything a refresh, a logout and the gateway need. It never leaves the host except
// the access token, which emu run hands the gateway.
type Record struct {
	URL                string    `json:"url"`    // the policy url it was issued for (the RFC 8707 resource)
	Issuer             string    `json:"issuer"` // the authorization server's issuer
	TokenEndpoint      string    `json:"token_endpoint"`
	RevocationEndpoint string    `json:"revocation_endpoint,omitempty"`
	ClientID           string    `json:"client_id"`
	ClientSecret       string    `json:"client_secret,omitempty"`
	AccessToken        string    `json:"access_token"`
	Expiry             time.Time `json:"expiry,omitzero"` // zero: the server gave no lifetime
	Issued             time.Time `json:"issued"`
	RefreshToken       string    `json:"refresh_token,omitempty"`
	Scopes             []string  `json:"scopes,omitempty"`
	NeedsLogin         bool      `json:"needs_login,omitempty"` // a refresh failed with invalid_grant
}

// Server is what a login and a refresh need to know of one policy [mcp_server] table.
type Server struct {
	Name     string
	URL      string
	Issuer   string   // policy issuer; "" when unset
	Scopes   []string // policy scopes; nil when unset
	ClientID string   // policy client_id; "" when unset
}

// VarName is the store variable of server name's record: MCP_TOKEN_ and the name upper-cased, - as _.
func VarName(name string) string {
	return "MCP_TOKEN_" + strings.ReplaceAll(strings.ToUpper(name), "-", "_")
}

// clientVar is the store variable of a registered client's credentials, keyed by issuer as revision 2026-07-28
// requires.
func clientVar(issuer string) string {
	h := sha256.Sum256([]byte(issuer))
	return "MCP_CLIENT_" + strings.ToUpper(hex.EncodeToString(h[:8]))
}

// Values are base64url of the JSON, so a store line never needs quoting and dotenvx can encrypt a plaintext store.
func encodeValue(v any) string {
	b, _ := json.Marshal(v) // records and clients always marshal
	return base64.RawURLEncoding.EncodeToString(b)
}

func decodeValue(s string, v any) error {
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return errors.New("a stored value is not base64url")
	}
	return json.Unmarshal(b, v)
}

// Load returns server name's record; ok is false with no login (no value, or an empty one after a logout).
func Load(st SecretStore, name string) (Record, bool, error) {
	v, ok, err := st.Get(VarName(name))
	if err != nil || !ok || v == "" {
		return Record{}, false, err
	}
	var r Record
	if err := decodeValue(v, &r); err != nil {
		return Record{}, false, fmt.Errorf("the stored login of %s is unreadable: %w; run: emu mcp login %s", name, err, name)
	}
	return r, true, nil
}

// Save writes server name's record.
func Save(st SecretStore, name string, r Record) error { return st.Set(VarName(name), encodeValue(r)) }

// Void says why r cannot be used for s, or "": a record for another URL or issuer is void, so editing policy cannot
// redirect a token, and one whose refresh failed needs a new login.
func Void(r Record, s Server) string {
	switch {
	case r.URL != s.URL:
		return "the login was for " + r.URL + ", not the policy url"
	case s.Issuer != "" && r.Issuer != s.Issuer:
		return "the login's issuer " + r.Issuer + " is not the policy issuer"
	case r.NeedsLogin:
		return "the authorization server refused the refresh token"
	case r.AccessToken == "":
		return "no access token"
	}
	return ""
}

// client is one registered OAuth client, stored per issuer.
type client struct {
	ID     string `json:"client_id"`
	Secret string `json:"client_secret,omitempty"`
}

// StorePaths are the MCP state paths under stateDir.
func storeDir(stateDir string) string { return filepath.Join(stateDir, "mcp") }

// TokensPath is the token store.
func TokensPath(stateDir string) string { return filepath.Join(storeDir(stateDir), "tokens.env") }

// lockPath is the per-server refresh lock.
func lockPath(stateDir, name string) string {
	return filepath.Join(storeDir(stateDir), "tokens", name+".lock")
}

// OpenStore opens the token store, making $EMU_STATE/mcp mode 700 and excluding it from Time Machine. The store is
// a dotenvx store when it is encrypted, or when the env file at envPath is (a plaintext token store is then
// encrypted first, a missing one created encrypted); otherwise a mode 600 plaintext file.
func OpenStore(stateDir, envPath string) (SecretStore, error) {
	if err := PrivateDir(storeDir(stateDir)); err != nil {
		return nil, err
	}
	excludeFromBackup(storeDir(stateDir))
	path := TokensPath(stateDir)
	enc := secretstore.New(path, StoreAccount)
	ok, err := enc.Encrypted()
	switch {
	case err == nil && ok:
		return enc, nil
	case err != nil && !errors.Is(err, fs.ErrNotExist):
		return nil, err
	}
	envEnc, err := secretstore.New(envPath, secretstore.EnvAccount).Encrypted()
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	if envEnc {
		if err := encryptOnce(enc.Encrypt); err != nil {
			return nil, fmt.Errorf("encrypting %s like the env file: %w", path, err)
		}
		return enc, nil
	}
	return PlainStore{Path: path}, nil
}

// encryptOnce runs encrypt and takes a store another process encrypted first as done.
func encryptOnce(encrypt func() error) error {
	if err := encrypt(); !errors.Is(err, secretstore.ErrAlreadyEncrypted) {
		return err
	}
	return nil
}

// PrivateDir makes dir (and its parents) and sets it to mode 700.
func PrivateDir(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return os.Chmod(dir, 0o700)
}

// excludeFromBackup asks Time Machine to skip dir (no sudo); losing it in a restore costs one emu mcp login. A host
// without tmutil, or a failure, changes nothing else.
var excludeFromBackup = func(dir string) {
	_ = sys.CmdContext(context.Background(), "tmutil", "addexclusion", dir).Run()
}

// PlainStore is the token store before the owner encrypts the env file: NAME=VALUE lines, mode 600, replaced whole
// by a rename under a flock, so a crash leaves the old file.
type PlainStore struct{ Path string }

var plainLine = regexp.MustCompile(`^([A-Za-z_][A-Za-z0-9_]*)=(.*)$`)

func (p PlainStore) read() (map[string]string, error) {
	b, err := os.ReadFile(p.Path)
	if errors.Is(err, fs.ErrNotExist) {
		return map[string]string{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	sc := bufio.NewScanner(bytes.NewReader(b))
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		if m := plainLine.FindStringSubmatch(sc.Text()); m != nil {
			out[m[1]] = m[2]
		}
	}
	return out, sc.Err()
}

// Get returns one value.
func (p PlainStore) Get(name string) (string, bool, error) {
	all, err := p.read()
	if err != nil {
		return "", false, err
	}
	v, ok := all[name]
	return v, ok, nil
}

// Set replaces one value.
func (p PlainStore) Set(name, value string) error {
	if !plainLine.MatchString(name+"="+value) || strings.ContainsAny(value, "\n\r") {
		return fmt.Errorf("%s: not a storable name or value", name)
	}
	f, err := os.OpenFile(p.Path+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	all, err := p.read()
	if err != nil {
		return err
	}
	all[name] = value
	var b strings.Builder
	for _, k := range sortedKeys(all) {
		b.WriteString(k + "=" + all[k] + "\n")
	}
	return WriteFileAtomic(p.Path, []byte(b.String()), 0o600)
}

// WriteFileAtomic writes b to path with perm through a temporary file in the same directory, fsynced and renamed
// over path, so a crash leaves either the old file or the new one.
func WriteFileAtomic(path string, b []byte, perm os.FileMode) (err error) {
	f, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = os.Remove(f.Name())
		}
	}()
	if err := f.Chmod(perm); err != nil {
		_ = f.Close()
		return err
	}
	if _, err := f.Write(b); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func sortedKeys(m map[string]string) []string { return slices.Sorted(maps.Keys(m)) }

package secretstore

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// fakeDotenvx is a stand-in for the dotenvx binary with its file format: a DOTENV_PUBLIC_KEY_ENV line and values
// "encrypted:<rot13>". The keypair is abcd01/feed01, or the two words of the file pair beside the script; `get`
// needs DOTENV_PRIVATE_KEY_ENV to be the private one. Like dotenvx, `encrypt` strips matching quotes, expands $NAME
// (here: deletes it) outside single quotes and cuts an unquoted value at #. The files crash and lie beside the
// script make `set` die mid-write (SIGKILL after truncating the file) or report success without writing.
const fakeDotenvx = `#!/bin/sh
here=$(dirname "$0")
sub=$1; shift
file=; keys=
while [ $# -gt 0 ]; do
	case $1 in
	-f) file=$2; shift 2;;
	-fk) keys=$2; shift 2;;
	--) shift; break;;
	-*) shift;;
	*) break;;
	esac
done
rot() { printf '%s' "$1" | tr 'A-Za-z' 'N-ZA-Mn-za-m'; }
expand() { printf '%s' "$1" | sed 's/\$[A-Za-z_][A-Za-z0-9_]*//g'; }
pub=abcd01; priv=feed01
[ -e "$here/pair" ] && read -r pub priv < "$here/pair"
case $sub in
encrypt)
	if grep -Eq '^[A-Za-z_][A-Za-z0-9_.]*=' "$file"; then
	{ echo "DOTENV_PUBLIC_KEY_ENV=\"$pub\""; echo; while IFS= read -r l; do
		case $l in
		*'!='*|'#'*|'') echo "$l";;
		*=*) v=${l#*=}
			case $v in
			\'*\') v=${v#?}; v=${v%?};;
			\"*\") v=${v#?}; v=$(expand "${v%?}");;
			*) v=$(expand "${v%%#*}");;
			esac
			printf '%s="encrypted:%s"\n' "${l%%=*}" "$(rot "$v")";;
		*) echo "$l";;
		esac
	done < "$file"; } > "$file.new" && mv "$file.new" "$file"
	fi
	echo "DOTENV_PRIVATE_KEY_ENV=$priv" > "$keys"
	;;
get)
	[ "$DOTENV_PRIVATE_KEY_ENV" = "$priv" ] || { echo "[DECRYPTION_FAILED] could not decrypt" >&2; exit 1; }
	printf '{"DOTENV_PUBLIC_KEY_ENV":"%s"' "$pub"
	while IFS= read -r l; do
		case $l in
		DOTENV_*|*'!='*|'#'*|'') ;;
		*=\"encrypted:*\") v=${l#*=\"encrypted:}; v=${v%\"}; printf ',"%s":"%s"' "${l%%=*}" "$(rot "$v")";;
		*=*) printf ',"%s":"%s"' "${l%%=*}" "${l#*=}";;
		esac
	done < "$file"
	echo '}'
	;;
set)
	[ -e "$here/lie" ] && exit 0
	if [ -e "$here/crash" ]; then head -c 20 "$file" > "$file.part" && mv "$file.part" "$file"; kill -9 $$; fi
	name=$1; value=$2
	grep -v "^$name=" "$file" > "$file.new"
	echo "$name=\"encrypted:$(rot "$value")\"" >> "$file.new"
	mv "$file.new" "$file"
	;;
esac
`

type memKeychain map[string]string

func (m memKeychain) Key(a string) (string, error) {
	if k, ok := m[a]; ok {
		return k, nil
	}
	return "", fmt.Errorf("item not found: %w", ErrNoKey)
}

func (m memKeychain) SetKey(a, k string) error {
	if _, ok := m[a]; ok {
		return errors.New("item already exists")
	}
	m[a] = k
	return nil
}

type fixture struct {
	dir, bin string
	kc       memKeychain
	s        *Store
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	dir := t.TempDir()
	bin := filepath.Join(dir, "bin")
	if err := os.Mkdir(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(bin, "dotenvx")
	if err := os.WriteFile(script, []byte(fakeDotenvx), 0o755); err != nil {
		t.Fatal(err)
	}
	kc := memKeychain{}
	return &fixture{dir, bin, kc, &Store{Path: filepath.Join(dir, "env"), Account: "env", Keys: kc, Run: run, Bin: script}}
}

func (f *fixture) writePlain(t *testing.T) {
	t.Helper()
	if err := os.WriteFile(f.s.Path, []byte(plain), 0o600); err != nil {
		t.Fatal(err)
	}
}

func (f *fixture) read(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(f.s.Path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func (f *fixture) flag(t *testing.T, name string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(f.bin, name), nil, 0o600); err != nil {
		t.Fatal(err)
	}
}

const plain = "ANTHROPIC_API_KEY=sk-secret-one\nOTHER!=op read x\n# note\nTOKEN=tok-secret-two\n"

func TestEncryptThenRead(t *testing.T) {
	f := newFixture(t)
	f.writePlain(t)
	if err := f.s.Encrypt(); err != nil {
		t.Fatal(err)
	}
	got, err := f.s.All()
	if err != nil || got["ANTHROPIC_API_KEY"] != "sk-secret-one" || got["TOKEN"] != "tok-secret-two" || len(got) != 2 {
		t.Fatalf("All = %v, %v", got, err)
	}
	if v, ok, err := f.s.Get("TOKEN"); err != nil || !ok || v != "tok-secret-two" {
		t.Errorf("Get = %q %v %v", v, ok, err)
	}
	if _, ok, _ := f.s.Get("NOPE"); ok {
		t.Error("Get of an absent name is ok")
	}
	body := f.read(t)
	if !strings.Contains(body, "OTHER!=op read x") || !strings.Contains(body, "# note") {
		t.Errorf("command line or comment lost:\n%s", body)
	}
	if st, _ := os.Stat(f.s.Path); st.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v", st.Mode().Perm())
	}
	if f.kc["env:abcd01"] != "feed01" || len(f.kc) != 1 {
		t.Errorf("Keychain = %v", f.kc)
	}
	if err := f.s.Encrypt(); !errors.Is(err, ErrAlreadyEncrypted) || !strings.Contains(err.Error(), "already encrypted") {
		t.Errorf("second Encrypt = %v", err)
	}
}

func TestEncryptCreatesStore(t *testing.T) {
	f := newFixture(t)
	if err := f.s.Encrypt(); err != nil {
		t.Fatal(err)
	}
	if err := f.s.Set("mcp.notion", "refresh-secret"); err != nil {
		t.Fatal(err)
	}
	if v, _, err := f.s.Get("mcp.notion"); err != nil || v != "refresh-secret" {
		t.Errorf("Get = %q, %v", v, err)
	}
}

// An env file holding only NAME!=COMMAND lines (no secret on disk) still becomes an encrypted store: real dotenvx
// encrypts nothing and makes no keypair there, so Encrypt adds Seed. The command lines stay, and a later Set lands
// encrypted.
func TestEncryptCommandsOnlyFile(t *testing.T) {
	f := newFixture(t)
	if err := os.WriteFile(f.s.Path, []byte("ANTHROPIC_API_KEY!=op read a\nCLAUDE_CODE_OAUTH_TOKEN!=op read b"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := f.s.Encrypt(); err != nil {
		t.Fatal(err)
	}
	if body := f.read(t); !strings.Contains(body, "ANTHROPIC_API_KEY!=op read a\n") || !strings.Contains(body, "CLAUDE_CODE_OAUTH_TOKEN!=op read b\n") {
		t.Errorf("command lines lost:\n%s", body)
	}
	if err := f.s.Set("GEMINI_API_KEY", "g-secret"); err != nil {
		t.Fatal(err)
	}
	if v, _, err := f.s.Get("GEMINI_API_KEY"); err != nil || v != "g-secret" || strings.Contains(f.read(t), "g-secret") {
		t.Errorf("Get = %q, %v; file:\n%s", v, err, f.read(t))
	}
}

func TestSetReplacesAndKeepsOthers(t *testing.T) {
	f := newFixture(t)
	f.writePlain(t)
	if err := f.s.Encrypt(); err != nil {
		t.Fatal(err)
	}
	if err := f.s.Set("TOKEN", "-tok-new"); err != nil {
		t.Fatal(err)
	}
	got, err := f.s.All()
	if err != nil || got["TOKEN"] != "-tok-new" || got["ANTHROPIC_API_KEY"] != "sk-secret-one" {
		t.Fatalf("All = %v, %v", got, err)
	}
	if st, _ := os.Stat(f.s.Path); st.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v", st.Mode().Perm())
	}
}

// A symlinked env file is refused: the rename would leave the old secrets in the file the link names.
func TestSetRefusesASymlink(t *testing.T) {
	f := newFixture(t)
	f.writePlain(t)
	if err := f.s.Encrypt(); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(f.dir, "dotfiles-env")
	if err := os.Rename(f.s.Path, target); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, f.s.Path); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	want := fmt.Sprintf("%s is a symbolic link to %s; move that file to %s first", f.s.Path, target, f.s.Path)
	if err := f.s.Set("TOKEN", "new"); err == nil || err.Error() != want {
		t.Errorf("Set = %v, want %q", err, want)
	}
	if got, err := os.Readlink(f.s.Path); err != nil || got != target {
		t.Errorf("the link is now %q, %v", got, err)
	}
	if after, err := os.ReadFile(target); err != nil || !bytes.Equal(after, before) {
		t.Errorf("the link's target changed: %v", err)
	}
}

// A kill in the middle of dotenvx's write, or a dotenvx that reports success without writing, leaves the old file
// whole and the old token readable, and an error for the caller.
func TestSetFailureKeepsOldToken(t *testing.T) {
	for _, mode := range []string{"crash", "lie"} {
		f := newFixture(t)
		f.writePlain(t)
		if err := f.s.Encrypt(); err != nil {
			t.Fatal(err)
		}
		before := f.read(t)
		f.flag(t, mode)
		if err := f.s.Set("TOKEN", "tok-new"); err == nil {
			t.Errorf("%s: Set succeeded", mode)
		}
		if f.read(t) != before {
			t.Errorf("%s: the store changed", mode)
		}
		if v, _, err := f.s.Get("TOKEN"); err != nil || v != "tok-secret-two" {
			t.Errorf("%s: old token = %q, %v", mode, v, err)
		}
		if left, _ := filepath.Glob(filepath.Join(f.dir, ".emu-secret-*")); len(left) > 0 {
			t.Errorf("%s: left %v", mode, left)
		}
	}
}

func TestSetNeedsEncryptedStoreAndKey(t *testing.T) {
	f := newFixture(t)
	f.writePlain(t)
	if err := f.s.Set("A", "b"); !errors.Is(err, ErrNotEncrypted) {
		t.Errorf("Set on plaintext = %v", err)
	}
	if f.read(t) != plain {
		t.Error("plaintext changed")
	}
	if err := f.s.Encrypt(); err != nil {
		t.Fatal(err)
	}
	delete(f.kc, "env:abcd01")
	if _, err := f.s.All(); err == nil || !strings.Contains(err.Error(), "Keychain") {
		t.Errorf("All without a key = %v", err)
	}
	f.kc["env:abcd01"] = "wrong"
	before := f.read(t)
	if err := f.s.Set("A", "b"); err == nil {
		t.Error("Set with the wrong key succeeded")
	}
	if f.read(t) != before {
		t.Error("store changed")
	}
}

func TestMissingStore(t *testing.T) {
	f := newFixture(t)
	if _, err := f.s.All(); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("All = %v", err)
	}
}

// After migration and a write, no file under the directory holds a plaintext secret or the private key, and no
// error text does either.
func TestNoPlaintextOnDisk(t *testing.T) {
	f := newFixture(t)
	f.writePlain(t)
	f.flag(t, "unused")
	if err := f.s.Encrypt(); err != nil {
		t.Fatal(err)
	}
	if err := f.s.Set("TOKEN", "tok-secret-three"); err != nil {
		t.Fatal(err)
	}
	f.flag(t, "crash")
	err := f.s.Set("TOKEN", "tok-secret-four")
	if err == nil || strings.Contains(err.Error(), "tok-secret") {
		t.Errorf("err = %v", err)
	}
	_ = filepath.WalkDir(f.dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || strings.HasPrefix(p, f.bin) {
			return err
		}
		b, _ := os.ReadFile(p)
		for _, s := range []string{"sk-secret", "tok-secret", "feed01"} {
			if strings.Contains(string(b), s) {
				t.Errorf("%s holds %q", p, s)
			}
		}
		return nil
	})
}

func TestFailedEncryptKeepsPlaintext(t *testing.T) {
	f := newFixture(t)
	f.writePlain(t)
	f.s.Keys = failKeychain{}
	if err := f.s.Encrypt(); err == nil {
		t.Fatal("Encrypt succeeded without a Keychain")
	}
	if f.read(t) != plain {
		t.Error("plaintext changed")
	}
	if left, _ := filepath.Glob(filepath.Join(f.dir, ".emu-secret-*")); len(left) > 0 {
		t.Errorf("left %v", left)
	}
}

type failKeychain struct{}

func (failKeychain) SetKey(string, string) error { return errors.New("locked") }
func (failKeychain) Key(string) (string, error)  { return "", errors.New("locked") }

func TestKeyVar(t *testing.T) {
	for in, want := range map[string]string{
		`DOTENV_PUBLIC_KEY_ENV="03ab"` + "\nA=1\n":       "DOTENV_PRIVATE_KEY_ENV",
		`DOTENV_PUBLIC_KEY_PRODUCTION="03ab"` + "\n":     "DOTENV_PRIVATE_KEY_PRODUCTION",
		"A=1\n# DOTENV_PUBLIC_KEY mentioned in a note\n": "",
	} {
		if got := keyVar([]byte(in)); got != want {
			t.Errorf("keyVar(%q) = %q, want %q", in, got, want)
		}
	}
}

// secondStore is another store over f's Keychain, in its own directory, whose dotenvx makes another keypair.
func (f *fixture) secondStore(t *testing.T) *Store {
	t.Helper()
	g := newFixture(t)
	if err := os.WriteFile(filepath.Join(g.bin, "pair"), []byte("abcd02 feed02\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	g.s.Keys = f.kc
	return g.s
}

func TestSecondStoreKeepsTheFirstKey(t *testing.T) {
	f := newFixture(t)
	f.writePlain(t)
	if err := f.s.Encrypt(); err != nil {
		t.Fatal(err)
	}
	second := f.secondStore(t)
	if err := os.WriteFile(second.Path, []byte("TOKEN=second\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := second.Encrypt(); err != nil {
		t.Fatal(err)
	}
	for s, want := range map[*Store]string{f.s: "tok-secret-two", second: "second"} {
		if v, _, err := s.Get("TOKEN"); err != nil || v != want {
			t.Errorf("%s: TOKEN = %q, %v; want %q", s.Path, v, err, want)
		}
	}
}

func TestStoreUnderTheBareAccount(t *testing.T) {
	f := newFixture(t)
	f.writePlain(t)
	if err := f.s.Encrypt(); err != nil {
		t.Fatal(err)
	}
	f.kc["env"] = f.kc["env:abcd01"]
	delete(f.kc, "env:abcd01")
	if _, err := f.s.All(); err != nil {
		t.Fatalf("All = %v", err)
	}
	if err := f.s.Set("TOKEN", "tok-new"); err != nil {
		t.Fatal(err)
	}
	if v, _, err := f.s.Get("TOKEN"); err != nil || v != "tok-new" || f.kc["env"] != "feed01" || len(f.kc) != 1 {
		t.Errorf("Get = %q, %v; Keychain = %v", v, err, f.kc)
	}
}

func TestMovedStoreStillDecrypts(t *testing.T) {
	f := newFixture(t)
	f.writePlain(t)
	if err := f.s.Encrypt(); err != nil {
		t.Fatal(err)
	}
	moved := filepath.Join(t.TempDir(), "env")
	if err := os.Rename(f.s.Path, moved); err != nil {
		t.Fatal(err)
	}
	f.s.Path = moved
	if got, err := f.s.All(); err != nil || got["TOKEN"] != "tok-secret-two" {
		t.Errorf("All = %v, %v", got, err)
	}
}

// deniedKeychain answers every lookup with a failure that is not ErrNoKey.
type deniedKeychain struct{ asked []string }

func (d *deniedKeychain) Key(a string) (string, error) {
	d.asked = append(d.asked, a)
	return "", errors.New("the user denied the prompt")
}
func (*deniedKeychain) SetKey(string, string) error { return errors.New("denied") }

func TestKeychainFailureAsksNoOtherAccount(t *testing.T) {
	f := newFixture(t)
	f.writePlain(t)
	if err := f.s.Encrypt(); err != nil {
		t.Fatal(err)
	}
	denied := &deniedKeychain{}
	f.s.Keys = denied
	if _, err := f.s.All(); err == nil || !strings.Contains(err.Error(), "denied the prompt") {
		t.Errorf("All = %v", err)
	}
	if !slices.Equal(denied.asked, []string{"env:abcd01"}) {
		t.Errorf("asked for %q", denied.asked)
	}
}

func TestEncryptKeepsEveryValue(t *testing.T) {
	f := newFixture(t)
	body := "A=pa$word-1\r\nB=a#b\nC=\"quoted\"\nD=it's\nE=\n"
	if err := os.WriteFile(f.s.Path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := f.s.Encrypt(); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"A": "pa$word-1", "B": "a#b", "C": "quoted", "D": "it's", "E": ""}
	if got, err := f.s.All(); err != nil || !maps.Equal(got, want) {
		t.Errorf("All = %q, %v", got, err)
	}
}

func TestEncryptRefusesAValueItWouldChange(t *testing.T) {
	for _, body := range []string{"K=\"p$HOME\"\n", "K=it's$HOME\n"} {
		f := newFixture(t)
		if err := os.WriteFile(f.s.Path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		err := f.s.Encrypt()
		if err == nil || !strings.Contains(err.Error(), "value of K would change") || strings.Contains(err.Error(), "HOME") {
			t.Errorf("%q: Encrypt = %v", body, err)
		}
		if f.read(t) != body {
			t.Errorf("%q: the file changed", body)
		}
	}
}

func TestEncryptRefusesASymlink(t *testing.T) {
	f := newFixture(t)
	target := filepath.Join(f.dir, "dotfiles-env")
	if err := os.WriteFile(target, []byte(plain), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, dest := range []string{target, filepath.Join(f.dir, "gone")} {
		_ = os.Remove(f.s.Path)
		if err := os.Symlink(dest, f.s.Path); err != nil {
			t.Fatal(err)
		}
		if err := f.s.Encrypt(); err == nil || !strings.Contains(err.Error(), dest) {
			t.Errorf("Encrypt = %v", err)
		}
		if got, err := os.Readlink(f.s.Path); err != nil || got != dest {
			t.Errorf("the link is %q, %v", got, err)
		}
	}
	if b, err := os.ReadFile(target); err != nil || string(b) != plain || len(f.kc) != 0 {
		t.Errorf("target = %q, %v; Keychain = %v", b, err, f.kc)
	}
}

// The later lines of a multi-line value are left alone, also where they look like NAME=VALUE.
func TestQuoteLiteralsSkipsMultilineValues(t *testing.T) {
	in := "PEM=\"-----BEGIN\nYWJjZA==\n-----END\"\nNOTE= 'a\nB=c'\nX=1 2\nY!=op read y\n# Z=1\n"
	want := "PEM=\"-----BEGIN\nYWJjZA==\n-----END\"\nNOTE= 'a\nB=c'\nX='1 2'\nY!=op read y\n# Z=1\n"
	if got := string(quoteLiterals([]byte(in))); got != want {
		t.Errorf("quoteLiterals = %q", got)
	}
	if got := literalNames([]byte(in)); !slices.Equal(got, []string{"PEM", "NOTE", "X"}) {
		t.Errorf("literalNames = %q", got)
	}
}

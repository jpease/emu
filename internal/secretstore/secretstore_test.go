package secretstore

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeDotenvx is a stand-in for the dotenvx binary with its file format: a DOTENV_PUBLIC_KEY_ENV line and values
// "encrypted:<rot13>". `get` needs DOTENV_PRIVATE_KEY_ENV=feed01 in its environment. The files crash and lie beside
// the script make `set` die mid-write (SIGKILL after truncating the file) or report success without writing.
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
case $sub in
encrypt)
	if grep -Eq '^[A-Za-z_][A-Za-z0-9_.]*=' "$file"; then
	{ echo 'DOTENV_PUBLIC_KEY_ENV="abcd01"'; echo; while IFS= read -r l; do
		case $l in
		*'!='*|'#'*|'') echo "$l";;
		*=*) echo "${l%%=*}=\"encrypted:$(rot "${l#*=}")\"";;
		*) echo "$l";;
		esac
	done < "$file"; } > "$file.new" && mv "$file.new" "$file"
	fi
	echo 'DOTENV_PRIVATE_KEY_ENV=feed01' > "$keys"
	;;
get)
	[ "$DOTENV_PRIVATE_KEY_ENV" = feed01 ] || { echo "[DECRYPTION_FAILED] could not decrypt" >&2; exit 1; }
	printf '{"DOTENV_PUBLIC_KEY_ENV":"abcd01"'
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
	return "", errors.New("item not found")
}
func (m memKeychain) SetKey(a, k string) error { m[a] = k; return nil }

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
	if f.kc["env"] != "feed01" {
		t.Errorf("Keychain key = %q", f.kc["env"])
	}
	if err := f.s.Encrypt(); err == nil || !strings.Contains(err.Error(), "already encrypted") {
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
	delete(f.kc, "env")
	if _, err := f.s.All(); err == nil || !strings.Contains(err.Error(), "Keychain") {
		t.Errorf("All without a key = %v", err)
	}
	f.kc["env"] = "wrong"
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

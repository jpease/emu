// Package homeseed copies the host files the policy's home_seed lists into a session's HOME at every session start
// (#85): one way, written fresh each time, with credential, token and session stores refused on the host before
// anything is copied.
package homeseed

import (
	"fmt"
	"path"
	"path/filepath"
	"strings"

	"github.com/jpease/emu/internal/ghctx"
	"github.com/jpease/emu/internal/sys"
)

// Label names the key in errors.
const Label = "policy home_seed"

// MaxSize caps the bytes of the files one session start copies; a larger seed is refused.
const MaxSize = 64 * sys.MiB

// Entry is one home_seed entry as the policy file gives it.
type Entry struct {
	From string // "~/PATH" (below the owner's home) or an absolute host path
	To   string // where it lands, relative to the session's HOME; "" for From's path below the owner's home
}

// String is the entry as policy show and the start message print it.
func (e Entry) String() string {
	if e.To == "" {
		return e.From
	}
	return e.From + " -> " + e.To
}

// ParseEntry is the lexical check of one entry, made when the policy file is read: From is ~/PATH or absolute, and
// neither From nor To names a credential store or, for To, a path emu reserves in HOME. The file system checks
// follow in Check, at every session start.
func ParseEntry(from, to string) (Entry, error) {
	bad := sys.Errorf("%s from %q: give ~/PATH or an absolute path", Label, from)
	if from == "" || hasControl(from) {
		return Entry{}, bad
	}
	names := from
	if rest, ok := strings.CutPrefix(from, "~/"); ok {
		names = filepath.Clean(rest)
		if names == "." || filepath.IsAbs(names) || escapes(names) {
			return Entry{}, sys.Errorf("%s from %q: must name a path below ~, not ~ itself", Label, from)
		}
	} else if !filepath.IsAbs(from) {
		return Entry{}, bad
	}
	if why := DeniedName(names); why != "" {
		return Entry{}, sys.Errorf("%s from %q: %s", Label, from, why)
	}
	if why := deniedHome(names); why != "" && strings.HasPrefix(from, "~/") {
		return Entry{}, sys.Errorf("%s from %q: %s", Label, from, why)
	}
	if to == "" {
		return Entry{From: from}, nil
	}
	dest, err := checkDest(to)
	if err != nil {
		return Entry{}, err
	}
	return Entry{From: from, To: dest}, nil
}

// reservedTop are the top-level names in HOME that emu uses itself: the outbox directory, the handoff note, the macOS
// VM guest's workspace and emu's own files there, and the refresh's staging directories.
var reservedTop = []string{strings.ToLower(filepath.Base(ghctx.OutboxDir)), strings.ToLower(ghctx.HandoffName), "work", ".emu"}

// stagePrefix starts the staging directory wsscript.HomeSeedScript makes in HOME.
const stagePrefix = ".emu-seed."

// checkDest is the rule for a destination in HOME: relative, cleaned, below HOME, free of control characters, not
// a path emu reserves and not a credential store's name. It returns the cleaned path, slash-separated.
func checkDest(raw string) (string, error) {
	if raw == "" || hasControl(raw) || filepath.IsAbs(raw) {
		return "", sys.Errorf("%s to %q: must be a path relative to the session's HOME", Label, raw)
	}
	dest := filepath.ToSlash(filepath.Clean(raw))
	if dest == "." || escapes(dest) {
		return "", sys.Errorf("%s to %q: must be a path below the session's HOME", Label, raw)
	}
	top := strings.ToLower(strings.SplitN(dest, "/", 2)[0])
	for _, r := range reservedTop {
		if top == r {
			return "", sys.Errorf("%s to %q: ~/%s is emu's own in the session's HOME", Label, raw, r)
		}
	}
	if strings.HasPrefix(top, stagePrefix) {
		return "", sys.Errorf("%s to %q: ~/%s* is emu's own in the session's HOME", Label, raw, stagePrefix)
	}
	if why := DeniedName(dest); why != "" {
		return "", sys.Errorf("%s to %q: %s", Label, raw, why)
	}
	return dest, nil
}

// deniedNames are the file and directory names, lower case, matched case-insensitively against every component as
// path.Match patterns, that hold or may hold a credential, a token, a key or a tool's session store.
var deniedNames = []string{
	// tool and provider logins
	".credentials.json", "credentials.json", "credentials", "credentials.db", "auth.json", "oauth_creds.json",
	"oauth*.json", "*token*.json", "token", "tokens", "*.token", "google_accounts.json", "access_tokens.db",
	".claude.json*",
	// host credentials and secrets files
	".netrc", "_netrc", ".git-credentials", ".npmrc", ".pypirc", ".pgpass", ".env", ".env.*", "*.env", ".envrc",
	".dev.vars", "credentials.toml", "credentials.tfrc.json", ".vault-token", ".sentryclirc", "*.tfstate*",
	// keys and key stores
	".ssh", ".gnupg", ".aws", ".docker", ".kube", ".password-store", "keychains", "*.keychain", "*.keychain-db",
	"id_rsa*", "id_dsa*", "id_ecdsa*", "id_ed25519*", "*.pem", "*.key", "*.p12", "*.pfx", "*.p8", "*.ppk",
	"*.jks", "*.kdbx",
	// session, transcript and history stores, and databases
	"sessions", "transcripts", "history", ".*history*", "fish_history", "*.jsonl", "*.db", "*.sqlite", "*.sqlite3",
}

// deniedHomePaths are well-known stores below the owner's home, lower case: never seeded, and a listed directory
// that holds one is refused. emu's own configuration (the env file of provider keys) is one of them.
var deniedHomePaths = []string{
	".config/emu", ".claude/projects", ".claude/todos", ".claude/shell-snapshots", ".claude/statsig", ".claude/ide",
	".codex/log", ".gemini/tmp", ".config/gh", ".config/gcloud", ".config/op", ".local/share/keyrings",
	"library/keychains", "library/cookies",
}

// deniedName is why a path (relative, or absolute outside the owner's home) has a component on the deny list; "".
func DeniedName(p string) string {
	for _, c := range strings.Split(filepath.ToSlash(p), "/") {
		lc := strings.ToLower(c)
		for _, pat := range deniedNames {
			if ok, _ := path.Match(pat, lc); ok {
				return fmt.Sprintf("%q matches %q on the deny list (credentials, tokens, keys and session stores are never seeded)", c, pat)
			}
		}
	}
	return ""
}

// deniedHome is why rel, a path below the owner's home, is or lies below a well-known store; "".
func deniedHome(rel string) string {
	lr := strings.ToLower(filepath.ToSlash(rel))
	for _, d := range deniedHomePaths {
		if lr == d || strings.HasPrefix(lr, d+"/") {
			return fmt.Sprintf("~/%s is a credential or session store and is never seeded", d)
		}
	}
	return ""
}

// escapes reports whether a cleaned relative path leaves its root.
func escapes(rel string) bool {
	for _, c := range strings.Split(filepath.ToSlash(rel), "/") {
		if c == ".." {
			return true
		}
	}
	return false
}

// hasControl reports control characters, which a record line or a script argument cannot carry.
func hasControl(s string) bool {
	return strings.ContainsFunc(s, func(r rune) bool { return r < 0x20 || r == 0x7f })
}

// below is p relative to root when p lies strictly inside root.
func below(root, p string) (string, bool) {
	rel, err := filepath.Rel(root, p)
	if err != nil || rel == "." || escapes(rel) || filepath.IsAbs(rel) {
		return "", false
	}
	return rel, true
}

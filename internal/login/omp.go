package login

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/jpease/emu/internal/sys"
)

// omp is omp's openai-codex (ChatGPT) login. The owner's omp on the host holds it: the store's agent directory
// is omp's own (agent.db, refresh token included), and only `omp login` and `omp token` run against it, from the host,
// with omp's encryption off and HOME and the working directory inside the store, so omp reads no file a session could
// have written (docs/design/omp-and-shared-logins.md 6.2). No session talks to omp: emu reads the access token with
// `omp token` and the key forwarder holds it. The store's credential.json records that token, which is what Prepare's
// expiry and pin checks read.
type omp struct {
	run    func(ompCmd) ([]byte, error)
	revoke codex // the revocation is the one codex uses for the same OAuth client
}

func newOmp() omp { return omp{run: runOmp, revoke: newCodex()} }

// ompProvider is omp's ChatGPT provider name.
const ompProvider = "openai-codex"

// The store's directories for omp, beside credential.json: omp's agent directory and the HOME its runs get.
const (
	ompAgentDir = "agent"
	ompHomeDir  = "home"
)

// ompDB is omp's database in its agent directory, the refresh token included. emu reads nothing from it.
const ompDB = "agent.db"

// ompModelsLink is where an omp session's models.yml appears in its HOME: omp reads ~/.omp/agent/models.yml only
// (pi-coding-agent 19.3.0 config/model-registry.ts), and it follows a symlink when it reads.
var ompModelsLink = Link{Home: ".omp/agent/models.yml", Name: "omp-models.yml"}

// OmpModels is an omp session's models.yml with the key forwarder at url: omp's openai-codex provider sends its
// Responses and model-list requests to url's /backend-api instead of chatgpt.com, with a placeholder key (an apiKey in
// models.yml outranks a stored login), and does not ask for the server-side compaction the forwarder does not pass.
func OmpModels(url string) SessionFile {
	b, _ := json.Marshal(url + "/backend-api") // a JSON string is a YAML scalar
	return SessionFile{Link: ompModelsLink, Data: []byte("# emu's models.yml for this session: omp's ChatGPT login is held by the key forwarder.\n" +
		"providers:\n  " + ompProvider + ":\n    baseUrl: " + string(b) + "\n    apiKey: emu-proxy-held\n" +
		"    remoteCompaction:\n      enabled: false\n")}
}

// ompCmd is one run of the host's omp against a store.
type ompCmd struct {
	ctx   context.Context
	dir   string   // the store
	args  []string // omp's arguments
	login bool     // the owner's interactive login: the terminal's stdin and stderr, stdout to w
	w     io.Writer
}

// ompTimeout bounds one non-interactive omp run (`omp token` may refresh over the network).
const ompTimeout = time.Minute

// ompEnv is the whole environment of a host omp run against the store dir: omp's agent directory in the store,
// encryption off (the Keychain is not reachable from a HOME elsewhere, and the store is owner-only), HOME in the store,
// and the host's PATH, terminal and locale. Nothing else of emu's environment reaches it, an auth broker's address
// among them.
func ompEnv(dir string) []string {
	env := []string{"HOME=" + filepath.Join(dir, ompHomeDir), "PI_CODING_AGENT_DIR=" + filepath.Join(dir, ompAgentDir),
		"OMP_AUTH_ENCRYPT=0"}
	for _, k := range []string{"PATH", "TERM", "LANG", "LC_ALL", "TMPDIR"} {
		if v, ok := os.LookupEnv(k); ok {
			env = append(env, k+"="+v)
		}
	}
	return env
}

// runOmp runs the host's omp for c in the store's HOME. A non-interactive run's stdout is returned; its stderr, which
// holds omp's error and never a token, is part of the error.
func runOmp(c ompCmd) ([]byte, error) {
	exe, err := exec.LookPath("omp")
	if err != nil {
		return nil, sys.Refuse("omp is not installed on the host; emu runs the host's omp to log in and to read the login's access token (with Homebrew, the command below installs it)", "brew install can1357/tap/omp")
	}
	ctx := c.ctx
	if !c.login {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, ompTimeout)
		defer cancel()
	}
	cmd := exec.CommandContext(ctx, exe, c.args...)
	cmd.Dir = filepath.Join(c.dir, ompHomeDir)
	cmd.Env = ompEnv(c.dir)
	var out, stderr bytes.Buffer
	if c.login {
		cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, c.w, os.Stderr
	} else {
		cmd.Stdout, cmd.Stderr = &out, &stderr
	}
	if err := cmd.Run(); err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return nil, fmt.Errorf("omp %s: %s", c.args[0], sys.Sanitize(firstLine(msg)))
		}
		return nil, fmt.Errorf("omp %s: %w", c.args[0], err)
	}
	return out.Bytes(), nil
}

func firstLine(s string) string {
	l, _, _ := strings.Cut(s, "\n")
	return l
}

// ompRecord is the store's credential.json: the access token `omp token` printed last, and when.
type ompRecord struct {
	AccessToken string    `json:"access_token"`
	Refreshed   time.Time `json:"refreshed"`
}

func (omp) Tool() string { return "omp" }

func (omp) Links() []Link { return []Link{ompModelsLink} }

// Held: the key forwarder holds omp's access token.
func (omp) Held() bool { return true }

func (p omp) Token(b []byte) (string, error) {
	var r ompRecord
	if err := json.Unmarshal(b, &r); err != nil {
		return "", err
	}
	if _, err := p.Parse(b); err != nil {
		return "", err
	}
	return r.AccessToken, nil
}

// Session: the session gets no file from the login; its models.yml names the forwarder, which only the route knows
// (OmpModels), and the token stays with the forwarder.
func (omp) Session([]byte, time.Time) ([]SessionFile, error) { return nil, nil }

func (omp) Parse(b []byte) (Credential, error) {
	var r ompRecord
	if err := json.Unmarshal(b, &r); err != nil {
		return Credential{}, err
	}
	if r.AccessToken == "" {
		return Credential{}, errors.New("the login lacks an access token")
	}
	c, err := decodeJWT(r.AccessToken)
	if err != nil {
		return Credential{}, fmt.Errorf("access token: %w", err)
	}
	cred := Credential{Account: c.Auth.AccountID, Email: c.Email, Refreshed: r.Refreshed}
	if cred.Email == "" {
		cred.Email = c.Profile.Email
	}
	if c.Exp > 0 {
		cred.Expires = time.Unix(int64(c.Exp), 0)
	}
	return cred, nil
}

// token reads the access token from the host's omp, refreshed first when force is set, and records it.
func (p omp) token(ctx context.Context, dir string, force bool, now time.Time) ([]byte, error) {
	args := []string{"token", ompProvider}
	if force {
		args = append(args, "--force-refresh")
	}
	out, err := p.run(ompCmd{ctx: ctx, dir: dir, args: args})
	if err != nil {
		return nil, err
	}
	tok := strings.TrimSpace(string(out))
	if tok == "" || strings.ContainsAny(tok, " \t\r\n") {
		return nil, errors.New("omp token printed no single token")
	}
	return json.MarshalIndent(ompRecord{AccessToken: tok, Refreshed: now.UTC()}, "", "  ")
}

func (p omp) Refresh(ctx context.Context, _ Doer, dir string, _ []byte, now time.Time) ([]byte, error) {
	return p.token(ctx, dir, true, now)
}

// Login runs `omp login openai-codex` on the host against the store's agent directory, in the owner's terminal (the
// browser callback on localhost works there, or the redirect URL is pasted), then reads the new access token.
func (p omp) Login(ctx context.Context, _ Doer, dir string, w io.Writer, now time.Time) ([]byte, error) {
	for _, d := range []string{ompAgentDir, ompHomeDir} {
		if err := os.Mkdir(filepath.Join(dir, d), 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
			return nil, err
		}
	}
	if _, err := p.run(ompCmd{ctx: ctx, dir: dir, args: []string{"login", ompProvider}, login: true, w: w}); err != nil {
		return nil, err
	}
	return p.token(ctx, dir, false, now)
}

// ompExport is the part of `omp auth export` that Revoke reads.
type ompExport struct {
	Credentials []struct {
		Provider   string `json:"provider"`
		Credential struct {
			Type    string `json:"type"`
			Refresh string `json:"refresh"`
		} `json:"credential"`
	} `json:"credentials"`
}

// Revoke revokes the stored ChatGPT refresh token at OpenAI, as codex does for its own login (the same OAuth client):
// the token comes from `omp auth export` on the host and goes only to auth.openai.com. Without omp's database there
// is no token, and omp is not run.
func (p omp) Revoke(ctx context.Context, c Doer, dir string, _ []byte) error {
	if _, err := os.Lstat(filepath.Join(dir, ompAgentDir, ompDB)); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	out, err := p.run(ompCmd{ctx: ctx, dir: dir, args: []string{"auth", "export"}})
	if err != nil {
		return err
	}
	var e ompExport
	if err := json.Unmarshal(out, &e); err != nil {
		return errors.New("omp auth export printed no credential list")
	}
	for _, x := range e.Credentials {
		if x.Provider == ompProvider && x.Credential.Type == "oauth" && x.Credential.Refresh != "" {
			b, _ := json.Marshal(codexAuth{Tokens: codexTokens{RefreshToken: x.Credential.Refresh}})
			return p.revoke.Revoke(ctx, c, dir, b)
		}
	}
	return nil
}

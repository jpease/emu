package emu

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/keyproxy"
	"github.com/jpease/emu/internal/login"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/tool"
)

// fakeIssuer answers codex's device login and refresh requests itself; nothing leaves the process.
type fakeIssuer struct{ exp time.Time }

func (f fakeIssuer) Do(r *http.Request) (*http.Response, error) {
	claims := func(m map[string]any) string {
		b, _ := json.Marshal(m)
		return "e30." + base64.RawURLEncoding.EncodeToString(b) + ".c2ln"
	}
	var v any
	switch r.URL.Path {
	case "/api/accounts/deviceauth/usercode":
		v = map[string]string{"device_auth_id": "d", "user_code": "C-1"}
	case "/api/accounts/deviceauth/token":
		v = map[string]string{"authorization_code": "a", "code_verifier": "v"}
	case "/oauth/token":
		v = map[string]string{"id_token": claims(map[string]any{"https://api.openai.com/auth": map[string]any{"chatgpt_account_id": "acct"}}),
			"access_token": claims(map[string]any{"exp": f.exp.Unix()}), "refresh_token": "rt-SECRET"}
	default:
		return &http.Response{StatusCode: 404, Body: io.NopCloser(strings.NewReader("{}"))}, nil
	}
	b, _ := json.Marshal(v)
	return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(b))}, nil
}

// emu run hands the shared codex login's access token to the key forwarder and stages an empty directory for the
// route's files, which it removes afterwards. While the env file holds OPENAI_API_KEY the held key wins: codex gets the
// directory without the login. It stages nothing for another tool.
func TestStageLogin(t *testing.T) {
	now := time.Now()
	c := &config.Config{TmpDir: t.TempDir(), StateDir: t.TempDir(), ConfigDir: t.TempDir()}
	loginClient = func() login.Doer { return fakeIssuer{exp: now.Add(24 * time.Hour)} }
	t.Cleanup(func() { loginClient = login.HTTPClient })
	o := &driver.RunOptions{Tool: tool.ToolCodex, Timeout: sys.Timeout(time.Hour)}

	if st, cleanup, err := stageLogin(c, context.Background(), o, now); err != nil || st != (stagedLogin{}) {
		t.Fatalf("no store: %+v %v", st, err)
	} else {
		cleanup()
	}
	p, _ := login.For("codex")
	if _, err := login.Add(context.Background(), login.Open(c.StateDir, "codex"), p, loginClient(), io.Discard, now); err != nil {
		t.Fatal(err)
	}

	st, cleanup, err := stageLogin(c, context.Background(), o, now)
	dir := st.dir
	if err != nil || dir == "" || st.key == nil || !st.expires.After(now) {
		t.Fatalf("staged %+v, %v", st, err)
	}
	if st.key.Provider != keyproxy.ChatGPT || !strings.HasPrefix(st.key.Value, "e30.") {
		t.Errorf("held key for %s is not the access token", st.key.Provider)
	}
	if ents, _ := os.ReadDir(dir); len(ents) != 0 {
		t.Errorf("staged %d files; the route writes them", len(ents))
	}
	cleanup()
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("staged directory left: %v", err)
	}

	if st, _, err := stageLogin(c, context.Background(), &driver.RunOptions{Tool: tool.ToolClaude}, now); err != nil || st != (stagedLogin{}) {
		t.Errorf("claude: %+v %v", st, err)
	}
	if err := os.WriteFile(filepath.Join(c.ConfigDir, "env"), []byte("OPENAI_API_KEY=sk-x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	st, cleanup, err = stageLogin(c, context.Background(), o, now)
	if err != nil || st.dir == "" || st.key != nil {
		t.Fatalf("with a held key: %+v %v", st, err)
	}
	cleanup()
	if _, err := os.Stat(st.dir); !os.IsNotExist(err) {
		t.Errorf("staged directory left: %v", err)
	}
}

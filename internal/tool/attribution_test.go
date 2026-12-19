package tool

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// claudeHost writes the three settings files of ClaudeSettingsFiles under a temporary host ("" leaves one out) and
// returns their paths.
func claudeHost(t *testing.T, user, shared, local string) []string {
	t.Helper()
	dir := t.TempDir()
	files := ClaudeSettingsFiles(filepath.Join(dir, "home", ".claude"), filepath.Join(dir, "repo"))
	for i, content := range []string{user, shared, local} {
		if content == "" {
			continue
		}
		if err := os.MkdirAll(filepath.Dir(files[i]), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(files[i], []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return files
}

func TestClaudeAttribution(t *testing.T) {
	const ownerFile = `{"hooks": {"Stop": [{"hooks": [{"type": "command", "command": "notify"}]}]},
		"permissions": {"allow": ["Bash(git *)"]}, "statusLine": {"type": "command", "command": "~/bin/line"},
		"enabledPlugins": {"x@y": true}, "includeCoAuthoredBy": false}`
	for _, tc := range []struct {
		name                string
		user, shared, local string
		want                string
	}{
		{"user settings turn the trailer off; nothing else of the file is carried", ownerFile, "", "",
			`{"includeCoAuthoredBy":false}`},
		{"the repo's settings alone turn it off", "", ownerFile, "", `{"includeCoAuthoredBy":false}`},
		{"a host that sets neither key leaves the session alone", `{"permissions": {"allow": ["Read"]}, "model": "opus"}`,
			`{"hooks": {}}`, "", ""},
		{"no settings files", "", "", "", ""},
		{"the repo outranks the user, the local file the repo", `{"includeCoAuthoredBy": false}`,
			`{"includeCoAuthoredBy": true}`, `{"includeCoAuthoredBy": false}`, `{"includeCoAuthoredBy":false}`},
		{"attribution objects merge key by key, unknown keys dropped",
			`{"attribution": {"commit": "Assisted-by: AI", "pr": "", "extra": 1}}`, `{"attribution": {"commit": ""}}`, "",
			`{"attribution":{"commit":"","pr":""}}`},
		{"false replaces an object", `{"attribution": {"commit": "x"}}`, `{"attribution": false}`, "",
			`{"attribution":false}`},
		{"an object replaces false", `{"attribution": false}`, "", `{"attribution": {"sessionUrl": false}}`,
			`{"attribution":{"sessionUrl":false}}`},
		{"both keys are carried for claude to weigh", `{"includeCoAuthoredBy": false}`, `{"attribution": {"pr": ""}}`, "",
			`{"attribution":{"pr":""},"includeCoAuthoredBy":false}`},
	} {
		got, skipped, err := ClaudeAttribution(claudeHost(t, tc.user, tc.shared, tc.local))
		if err != nil || len(skipped) > 0 {
			t.Fatalf("%s: skipped %q, err %v", tc.name, skipped, err)
		}
		if got != tc.want {
			t.Errorf("%s: %s, want %s", tc.name, got, tc.want)
		}
	}
}

// A broken file is skipped and named, as claude -p skips it, and the other files still count.
func TestClaudeAttributionSkipsInvalidFiles(t *testing.T) {
	for _, bad := range []string{`{"includeCoAuthoredBy": false,}`, `[]`, `null`, `{"includeCoAuthoredBy": "no"}`,
		`{"includeCoAuthoredBy": null}`, `{"attribution": true}`, `{"attribution": "none"}`,
		`{"attribution": {"commit": false}}`, `{"attribution": {"sessionUrl": "no"}}`} {
		files := claudeHost(t, `{"includeCoAuthoredBy": false}`, bad, "")
		got, skipped, err := ClaudeAttribution(files)
		if err != nil {
			t.Fatalf("%s: %v", bad, err)
		}
		if got != `{"includeCoAuthoredBy":false}` || !slices.Equal(skipped, files[1:2]) {
			t.Errorf("%s: %s, skipped %q", bad, got, skipped)
		}
	}
}

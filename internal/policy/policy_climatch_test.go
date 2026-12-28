package policy

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPolicyCLIMatch(t *testing.T) {
	for text, want := range map[string]Effective{
		"":                                      {"cli_match", "ask", FromDefault},
		"cli_match = \"ask\"\n":                 {"cli_match", "ask", FromGlobal},
		"cli_match = \"keep\"\n":                {"cli_match", "keep", FromGlobal},
		"cli_match = \"always\"\n":              {},
		"cli_match = \"\"\n":                    {},
		"[repo.\"/r\"]\ncli_match = \"keep\"\n": {},
	} {
		p, err := ParsePolicy("policy.toml", text)
		if want.Key == "" {
			if err == nil || !strings.Contains(err.Error(), "cli_match") {
				t.Errorf("%q: err %v, want it to name cli_match", text, err)
			}
			continue
		}
		if err != nil || p.CLIMatchSetting() != want || p.KeepCLIs != (want.Value == "keep") {
			t.Errorf("%q: %+v, %v; want %+v", text, p, err, want)
		}
	}
}

// SetKeepCLIs sets the key at the top of the file, or changes the value it has, and leaves the rest as it was.
func TestSetKeepCLIs(t *testing.T) {
	for in, want := range map[string]string{
		"": "cli_match = \"keep\"\n",
		"# mine\nnet = \"dev\"\n[repo.\"/\"]\ntool = \"codex\"\n": "cli_match = \"keep\"\n\n# mine\nnet = \"dev\"\n[repo.\"/\"]\ntool = \"codex\"\n",
		"net = \"dev\"\ncli_match = 'ask' # for now\n":            "net = \"dev\"\ncli_match = \"keep\" # for now\n",
		"cli_match = \"keep\"\n":                                  "cli_match = \"keep\"\n",
	} {
		dir := t.TempDir()
		path := filepath.Join(dir, PolicyFile)
		if in != "" {
			if err := os.WriteFile(path, []byte(in), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if err := SetKeepCLIs(editConfig(t, dir)); err != nil {
			t.Errorf("%q: %v", in, err)
		}
		if b, _ := os.ReadFile(path); string(b) != want {
			t.Errorf("%q became %q, want %q", in, b, want)
		}
	}
}

package emu

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/tool"
)

func repoWith(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestPinDrift(t *testing.T) {
	t.Parallel()
	compose := "services:\n  db:\n    image: postgres:18-alpine\n"
	pnpm := "packages:\n  '@playwright/test@1.64.1':\n    resolution: {integrity: x}\n"
	npm := `{"packages":{"node_modules/@playwright/test":{"version":"1.64.1","dev":true}}}`
	yarn := "\"@playwright/test@^1.40.0\":\n  version \"1.64.1\"\n  resolved \"x\"\n"
	for _, tc := range []struct {
		name  string
		files map[string]string
		pins  map[string]string
		want  []string // substrings, one per warning
	}{
		{"both agree", map[string]string{"docker-compose.yml": compose, "pnpm-lock.yaml": pnpm},
			map[string]string{"POSTGRES_MAJOR": "18", "PLAYWRIGHT_VERSION": "1.64.1"}, nil},
		{"postgres drifts", map[string]string{"compose.yaml": compose},
			map[string]string{"POSTGRES_MAJOR": "17"}, []string{"POSTGRES_MAJOR=17", "has 18", "emu build web-test", "images/web-test/pins"}},
		{"playwright drifts (pnpm)", map[string]string{"pnpm-lock.yaml": pnpm},
			map[string]string{"PLAYWRIGHT_VERSION": "1.65.1"}, []string{"PLAYWRIGHT_VERSION=1.65.1", "has 1.64.1"}},
		{"playwright drifts (npm)", map[string]string{"package-lock.json": npm},
			map[string]string{"PLAYWRIGHT_VERSION": "1.65.1"}, []string{"has 1.64.1"}},
		{"playwright drifts (yarn)", map[string]string{"yarn.lock": yarn},
			map[string]string{"PLAYWRIGHT_VERSION": "1.65.1"}, []string{"has 1.64.1"}},
		{"postgres minor in the pin is not drift", map[string]string{"compose.yml": compose},
			map[string]string{"POSTGRES_MAJOR": "18.2"}, nil},
		{"registry-qualified image", map[string]string{"docker-compose.yml": "    image: \"docker.io/library/postgres:16\"\n"},
			map[string]string{"POSTGRES_MAJOR": "17"}, []string{"has 16"}},
		{"pin absent from the image", map[string]string{"docker-compose.yml": compose, "pnpm-lock.yaml": pnpm}, map[string]string{}, nil},
		{"files absent", nil, map[string]string{"POSTGRES_MAJOR": "17", "PLAYWRIGHT_VERSION": "1"}, nil},
		{"no postgres image in compose", map[string]string{"compose.yml": "image: redis:7\n"},
			map[string]string{"POSTGRES_MAJOR": "17"}, nil},
	} {
		got := pinDrift(repoWith(t, tc.files), "web-test", tc.pins)
		if (len(tc.want) > 0) != (len(got) == 1) || len(got) > 1 {
			t.Errorf("%s: %q, want a warning containing %q", tc.name, got, tc.want)
			continue
		}
		for _, sub := range tc.want {
			if !strings.Contains(got[0], sub) {
				t.Errorf("%s: %q lacks %q", tc.name, got[0], sub)
			}
		}
	}
}

func TestRefuseShellFlags(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		tool  tool.Tool
		extra []string
		want  bool
	}{
		{"bash -c form", tool.ToolShell, []string{"bash", "-c", "make"}, false},
		{"no arguments", tool.ToolShell, nil, false},
		{"-c first", tool.ToolShell, []string{"-c", "make"}, true},
		{"claude takes flags", tool.ToolClaude, []string{"-p", "hi"}, false},
	} {
		err := refuseShellFlags(&driver.RunOptions{Tool: tc.tool, Extra: tc.extra})
		if (err != nil) != tc.want {
			t.Errorf("%s: %v", tc.name, err)
			continue
		}
		var r sys.Refusal
		if tc.want && (!errors.As(err, &r) || !strings.Contains(r.Try, "bash -c '<command>'")) {
			t.Errorf("%s: %v does not name the bash -c form", tc.name, err)
		}
	}
}

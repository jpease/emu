package docker

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/tool"
)

// A container session with commit hooks mounts the staged directory read-only outside both volumes and points
// core.hooksPath at the mount through the environment, never the clone's config; one without gets neither.
func TestPlanContainerCommitHooks(t *testing.T) {
	slug := repo.SlugFor("/r/s")
	o := driver.RunOptions{Tool: tool.ToolShell, CPUs: "3", Net: proxy.NetLLM, Timeout: sys.Timeout(time.Hour), CommitHook: "just lint"}
	h := containerHost{term: "xterm", pid: 7, now: time.Unix(1795000000, 0), hooks: "/tmp/emu/hooks-7.x"}
	p, err := planContainer(&o, slug, "img", h)
	if err != nil {
		t.Fatal(err)
	}
	image := slices.Index(p.args, "img")
	mount := slices.Index(p.args, "/tmp/emu/hooks-7.x:"+containerHooks+":ro")
	if mount < 1 || p.args[mount-1] != "-v" || mount > image {
		t.Errorf("no read-only hooks mount before the image: %q", p.args)
	}
	opts := strings.Join(p.args[:image], " ")
	for _, want := range []string{"-e GIT_CONFIG_COUNT=1 ", "-e GIT_CONFIG_KEY_0=core.hooksPath ", "-e GIT_CONFIG_VALUE_0=/emu-hooks "} {
		if !strings.Contains(opts, want) {
			t.Errorf("args lack %q: %s", want, opts)
		}
	}
	if strings.HasPrefix(containerHooks, "/work") || strings.HasPrefix(containerHooks, "/home/agent") {
		t.Errorf("hooks at %s lie in a volume", containerHooks)
	}

	o.CommitHook, h.hooks = "", ""
	if p, err = planContainer(&o, slug, "img", h); err != nil {
		t.Fatal(err)
	}
	if joined := strings.Join(p.args, " "); strings.Contains(joined, "emu-hooks") || strings.Contains(joined, "GIT_CONFIG") {
		t.Errorf("a session without commit hooks gets them: %s", joined)
	}
}

// stageHooks writes the hooks with their modes into a temp directory its release removes; nothing without a key.
func TestStageHooks(t *testing.T) {
	c := &config.Config{TmpDir: t.TempDir()}
	dir, release, err := stageHooks(c, &driver.RunOptions{})
	if err != nil || dir != "" {
		t.Fatalf("no keys: %q, %v", dir, err)
	}
	release()
	dir, release, err = stageHooks(c, &driver.RunOptions{CommitMsgHook: "check-msg \"$1\""})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range driver.CommitHooks(&driver.RunOptions{CommitMsgHook: "check-msg \"$1\""}) {
		st, err := os.Stat(filepath.Join(dir, f.Name))
		if err != nil {
			t.Fatal(err)
		}
		b, _ := os.ReadFile(filepath.Join(dir, f.Name))
		if st.Mode().Perm() != f.Mode || string(b) != f.Body {
			t.Errorf("%s: mode %v, body %q; want %v, %q", f.Name, st.Mode().Perm(), b, f.Mode, f.Body)
		}
	}
	release()
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("release left %s: %v", dir, err)
	}
}

// The session's user need not be the owner: the staged hooks keep their modes under a strict umask.
func TestStageHooksUnderAStrictUmask(t *testing.T) {
	defer syscall.Umask(syscall.Umask(0o077))
	o := &driver.RunOptions{CommitMsgHook: "check"}
	dir, release, err := stageHooks(&config.Config{TmpDir: t.TempDir()}, o)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	for _, f := range driver.CommitHooks(o) {
		wantPerm(t, filepath.Join(dir, f.Name), f.Mode)
	}
}

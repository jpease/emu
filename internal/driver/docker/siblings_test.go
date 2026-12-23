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
	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/siblings"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/tool"
)

// The clone is /work/repo, so ../../acme/scripts is /acme/scripts: its own top-level directory, never in the
// workspace volume, HOME or the image's.
func TestContainerSiblingPaths(t *testing.T) {
	got, err := siblingPaths([]string{"../../acme/scripts", "../../other"})
	if err != nil || !slices.Equal(got, []string{"/acme/scripts", "/other"}) {
		t.Errorf("siblingPaths = %v, %v", got, err)
	}
	for _, rel := range []string{"../x/y", "../repo", "../.emu-verify-repo", "../../usr/local", "../../tmp/x", "../../home/agent/x", "../../etc", "../../emu-context", "../../..", "../../../../work"} {
		if _, err := siblingPaths([]string{rel}); err == nil {
			t.Errorf("%s: placed in the container without an error", rel)
		}
	}
}

// An entry one level up lands at /work/NAME, beside the clone, as a read-only bind mount nested in the workspace
// volume; a name emu uses there and anything deeper in /work stay refused.
func TestContainerSiblingBesideTheRepo(t *testing.T) {
	got, err := siblingPaths([]string{"../tools", "../../acme/scripts", "../../work/other"})
	if err != nil || !slices.Equal(got, []string{"/work/tools", "/acme/scripts", "/work/other"}) {
		t.Errorf("siblingPaths = %v, %v", got, err)
	}
	a := siblingArgs("/state/siblings/app-1", got[:2])
	want := []string{"-v", "/state/siblings/app-1/0:/work/tools:ro", "-v", "/state/siblings/app-1/1:/acme/scripts:ro"}
	if !slices.Equal(a, want) {
		t.Errorf("args = %q, want %q", a, want)
	}
	for _, name := range siblings.WorkReserved {
		if _, err := siblingPaths([]string{"../" + name}); err == nil {
			t.Errorf("../%s: placed in /work", name)
		}
	}
	for _, rel := range []string{"../tools/sub", "../../work", "../../work/tools/sub", "../../work/repo"} {
		if _, err := siblingPaths([]string{rel}); err == nil {
			t.Errorf("%s: placed in /work", rel)
		}
	}
}

func TestSiblingArgsMountReadOnly(t *testing.T) {
	a := siblingArgs("/state/siblings/app-1", []string{"/acme/scripts", "/b"})
	want := []string{"-v", "/state/siblings/app-1/0:/acme/scripts:ro", "-v", "/state/siblings/app-1/1:/b:ro"}
	if !slices.Equal(a, want) {
		t.Errorf("args = %q, want %q", a, want)
	}
}

// The siblings are bind mounts of the session's own container only: the export, status and helper containers mount
// the volumes alone, so a sibling copy is never exported.
func TestSiblingsOnlyInTheSessionContainer(t *testing.T) {
	slug := repo.SlugFor("/r/s")
	o := driver.RunOptions{Tool: tool.ToolShell, CPUs: "3", Net: proxy.NetLLM, Timeout: sys.Timeout(time.Hour)}
	mount := "/state/siblings/s/0:/acme/scripts:ro"
	h := containerHost{term: "xterm", pid: 7, now: time.Unix(1795000000, 0), siblings: []string{"-v", mount}}
	p, err := planContainer(&o, slug, "img", h)
	if err != nil {
		t.Fatal(err)
	}
	if i := slices.Index(p.args, mount); i < 1 || p.args[i-1] != "-v" || i > slices.Index(p.args, "img") {
		t.Errorf("no read-only sibling mount before the image: %q", p.args)
	}
	for name, a := range map[string][]string{
		"export": dockerArgs(importer.ExportJob{Out: "/o", Limit: 1}, "emu-ws-s", "img"),
		"probe":  probeDockerArgs("img", ProbeJob{volume: "emu-ws-s"}),
		"helper": helperArgs(),
	} {
		if strings.Contains(strings.Join(a, " "), "/acme") || strings.Contains(strings.Join(a, " "), "siblings") {
			t.Errorf("%s mounts a sibling: %q", name, a)
		}
	}
	p, _ = planContainer(&o, slug, "img", containerHost{term: "xterm", pid: 7, now: time.Unix(1795000000, 0)})
	if strings.Contains(strings.Join(p.args, " "), "siblings") {
		t.Errorf("a session without siblings mounts one: %q", p.args)
	}
}

// refreshSiblings stages numbered copies read-only and replaces what an earlier session staged.
func TestRefreshSiblingsStagesAndReplaces(t *testing.T) {
	base, _ := filepath.EvalSymlinks(t.TempDir())
	root := filepath.Join(base, "org", "repo")
	scripts := filepath.Join(base, "org", "scripts")
	for _, d := range []string{root, scripts} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(scripts, "gate.sh"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	c := &config.Config{StateDir: filepath.Join(base, "state")}
	slug := repo.SlugFor(root)
	plan, err := siblings.Check(root, t.TempDir(), nil, []string{"../scripts"})
	if err != nil {
		t.Fatal(err)
	}
	if err := refreshSiblings(c, nil, slug, plan); err != nil {
		t.Fatal(err)
	}
	staged := filepath.Join(siblingStage(c, slug), "0", "gate.sh")
	fi, err := os.Stat(staged)
	if err != nil || fi.Mode().Perm()&0o222 != 0 || fi.Mode().Perm()&0o111 == 0 {
		t.Fatalf("staged %v, %v", fi, err)
	}
	for _, d := range []string{filepath.Join(c.StateDir, "siblings"), siblingStage(c, slug)} {
		if st, err := os.Stat(d); err != nil || st.Mode().Perm() != 0o700 {
			t.Errorf("%s: %v, %v; want 0700", d, st, err)
		}
	}
	if st, err := os.Stat(filepath.Join(siblingStage(c, slug), "0")); err != nil || st.Mode().Perm() != 0o755 {
		t.Errorf("leaf: %v, %v; want 0755", st, err)
	}
	if err := refreshSiblings(c, nil, slug, siblings.Plan{}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(siblingStage(c, slug)); !os.IsNotExist(err) {
		t.Errorf("a policy without siblings leaves the old copies: %v", err)
	}
}

// Under a strict umask the bind mount's source and what lies below it are readable by any uid; the stage and its
// parent stay the owner's alone.
func TestSiblingStageUnderAStrictUmask(t *testing.T) {
	base, _ := filepath.EvalSymlinks(t.TempDir())
	root := filepath.Join(base, "org", "repo")
	sub := filepath.Join(base, "org", "scripts", "lib")
	for _, d := range []string{root, sub} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(sub, "gate.sh"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	c := &config.Config{StateDir: filepath.Join(base, "state")}
	slug := repo.SlugFor(root)
	plan, err := siblings.Check(root, t.TempDir(), nil, []string{"../scripts"})
	if err != nil {
		t.Fatal(err)
	}
	defer syscall.Umask(syscall.Umask(0o077))
	if err := refreshSiblings(c, nil, slug, plan); err != nil {
		t.Fatal(err)
	}
	leaf := filepath.Join(siblingStage(c, slug), "0")
	wantPerm(t, leaf, 0o755)
	wantPerm(t, filepath.Join(leaf, "lib"), 0o755)
	wantPerm(t, filepath.Join(c.StateDir, "siblings"), 0o700)
	wantPerm(t, siblingStage(c, slug), 0o700)
}

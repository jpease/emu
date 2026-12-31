package vm

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// hostTools answers the host programs a provision asks for its inputs.
type hostTools struct{ xcodeBuild string }

func (h *hostTools) run(_ context.Context, name string, args []string, cio cmdIO) error {
	out := ""
	switch filepath.Base(name) {
	case "xcode-select":
		out = "/Applications/Xcode.app/Contents/Developer\n"
	case "plutil":
		out = h.xcodeBuild + "\n"
	case "xcrun":
		out = `{"A":{"runtimeIdentifier":"com.apple.CoreSimulator.SimRuntime.iOS-27-2","build":"24C1","version":"27.2",` +
			`"path":"/r","state":"Ready","platformIdentifier":"com.apple.platform.iphonesimulator"}}`
	}
	_, err := io.WriteString(cio.stdout, out)
	return err
}

// A golden is stale once an input of a provision differs from those in its name: emu's guest scripts, or the host's
// Xcode.
func TestGoldenStaleFollowsTheProvisionInputs(t *testing.T) {
	r := newRig(t)
	e := goldenEnv(r)
	tools := &hostTools{xcodeBuild: "27C47"}
	e.fx.r = tools
	for _, f := range []string{filepath.Join(guestDir, provisionScript), filepath.Join(guestDir, agentScript), ompSettingsFile,
		registryAttributesFile, cargoConfigFile} {
		b, err := os.ReadFile(filepath.Join("..", "..", "..", f))
		if err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(r.c.Root, f), string(b))
	}
	writeFile(t, e.keys.adminUser(), "admin\n")
	writeFile(t, e.keys.known(), "emu-vm ssh-ed25519 AAAA\n")
	writeFile(t, e.keys.agent()+".pub", "ssh-ed25519 BBBB\n")
	in, err := e.inputs(context.Background(), "admin")
	if err != nil {
		t.Fatal(err)
	}
	gs := []string{goldenName(time.Now(), in.digest())}
	check := func(what string, want bool) {
		t.Helper()
		if got, err := e.goldenStale(context.Background(), gs); got != want || err != nil {
			t.Errorf("%s: stale %v, %v; want %v", what, got, err, want)
		}
	}
	check("the same inputs", false)
	tools.xcodeBuild = "27D1"
	check("another Xcode", true)
	tools.xcodeBuild = "27C47"
	writeFile(t, filepath.Join(r.c.Root, guestDir, agentScript), "changed")
	check("another agent.sh", true)
}

// The clones an upgrade must not leave behind: a started one never exported, one with no record of its start, and one
// whose vm_dir is missing. An exported clone holds nothing the store lacks.
func TestUnexportedClones(t *testing.T) {
	r := newRig(t)
	r.seed()
	r.seedStore()
	exported := r.leftoverClone(997)
	w := r.d.ws(r.slug)
	m, err := w.readMeta()
	if err != nil {
		t.Fatal(err)
	}
	m.Exported = filepath.Base(exported)
	if err := w.writeMeta(m); err != nil {
		t.Fatal(err)
	}
	unexported := func() []UnexportedClone {
		t.Helper()
		out, err := unexportedClones(context.Background(), r.c, r.d)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	if got := unexported(); len(got) != 0 {
		t.Errorf("an exported clone is reported: %+v", got)
	}
	leftover, unstarted := r.leftoverClone(998), r.unstartedClone(999)
	got := unexported()
	if len(got) != 2 || got[0].Clone != leftover || got[0].Unrecorded || got[1].Clone != unstarted || !got[1].Unrecorded {
		t.Errorf("got %+v, want %s and, unrecorded, %s", got, leftover, unstarted)
	}
	if got[0].Workspace.Repo != r.root {
		t.Errorf("repo %q, want %q", got[0].Workspace.Repo, r.root)
	}
	r.unmount()
	if got := unexported(); len(got) != 1 || !got[0].Away {
		t.Errorf("vm_dir missing: got %+v, want one clone out of reach", got)
	}
}

// A build bundle serves a build VM only with its host key pin and a guest that answers ssh over vsock.
func TestHasBuildBundle(t *testing.T) {
	r := newRig(t)
	if HasBuildBundle(r.c) {
		t.Error("an empty vm_dir has a build bundle")
	}
	b := images{dir: r.vmDir}.golden(linuxBuildName("sha256:aaaaaaaaaaaa1", linuxDefaultDisk))
	writeFile(t, filepath.Join(b, "Disk.img"), "")
	writeFile(t, goldenKnownHosts(b), "")
	if HasBuildBundle(r.c) {
		t.Error("a bundle without ssh over vsock counts")
	}
	if err := markSSHOverVsock(b); err != nil {
		t.Fatal(err)
	}
	if !HasBuildBundle(r.c) {
		t.Error("the build bundle is not found")
	}
}

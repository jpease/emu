package vm

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/homewatch"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/workspace"
)

// A Linux VM boots with an ssh socket of its own and every connection goes through it; nothing of the macOS guest's
// network is asked for: no MAC, no vm-pf, no lease, neighbour or bridge. The socket's directory goes with the VM.
func TestLinuxBootReachesItsGuestOverItsOwnSocket(t *testing.T) {
	r := newRig(t)
	r.useTmp(shortTmp(t))
	r.d.plat = &linux
	r.d.fx.leases = func() ([]byte, error) { t.Error("read the DHCP leases"); return nil, errors.New("no leases") }
	r.d.fx.neighbour = func(context.Context, string) (string, error) {
		t.Error("read the neighbour table")
		return "", errors.New("no table")
	}
	r.d.fx.bridge = func() bool { t.Error("looked for vmnet's bridge"); return false }
	r.labels[linuxLayout.filterProbe()] = "ssh ready"
	r.labels[linuxSessionID] = "give id"
	r.replies = map[string]string{"give id": goldenHostKey + " emu-session\n"}
	golden := filepath.Join(r.vmDir, testLinuxGolden)
	s := r.d.newSession(context.Background(), sessionPlan{slug: r.slug, vmDir: r.vmDir, golden: golden,
		size: vmSize{cpus: 2, memGB: 2}, deadline: r.clk.now(), admin: login{user: linuxAdmin, key: "/k"}})
	defer s.close()
	if err := s.boot(context.Background(), "", "session", false); err != nil {
		t.Fatal(err)
	}
	args := r.starts[0].args
	i := slices.Index(args, "--ssh-socket")
	if i < 0 || args[i+1] != s.sock || filepath.Dir(filepath.Dir(s.sock)) != r.c.TmpDir {
		t.Fatalf("emu-vm run %q; want --ssh-socket in a directory of its own under %s", args, r.c.TmpDir)
	}
	if fi, err := os.Stat(filepath.Dir(s.sock)); err != nil || fi.Mode().Perm() != 0o700 {
		t.Errorf("the socket's directory: %v, %v; want 0700", fi, err)
	}
	ssh := s.g.args(r.d.agent(), sshMode{}, "true")
	if !slices.Contains(ssh, "ProxyCommand="+sshVia(r.d.exe(), s.sock)) || !slices.Contains(ssh, "ProxyUseFdpass=yes") {
		t.Errorf("ssh %q; want it through the VM's socket", ssh)
	}
	s.teardown(context.Background(), false)
	if exists(filepath.Dir(s.sock)) {
		t.Error("the socket's directory was left")
	}
	want := []string{"emu-vm clone", "start emu-vm run", "ssh ssh ready", "ssh give id", "signal emu-vm TERM", "signal emu-vm TERM",
		"remove " + filepath.Base(s.clone)}
	if got := r.log(); !slices.Equal(got, want) {
		t.Errorf("events\n got %q\nwant %q", got, want)
	}
}

// ssh hands the ProxyCommand to a shell and expands "%" in it: a path with either's special characters arrives whole.
func TestSSHViaQuotesItsPaths(t *testing.T) {
	exe, sock := "/a dir/it's/emu-vm", "/t/50%h/ssh.sock"
	out, err := exec.Command("/bin/sh", "-c", "printf '%s\\n' "+strings.ReplaceAll(sshVia(exe, sock), "%%", "%")).Output()
	if err != nil || string(out) != exe+"\nssh-connect\n"+sock+"\n" {
		t.Errorf("the shell reads %q, %v", out, err)
	}
	if strings.Contains(strings.ReplaceAll(sshVia(exe, sock), "%%", ""), "%") {
		t.Errorf("%s: a lone %% is left for ssh to expand", sshVia(exe, sock))
	}
}

// The image's entrypoint writes into the tools' context files when a container starts, so a Linux guest runs one before
// its HOME is listed.
func TestLinuxGuestIsListedAfterTheEntrypoint(t *testing.T) {
	r := newRig(t)
	r.useTmp(shortTmp(t))
	r.d.plat = &linux
	p := sessionPlan{slug: r.slug, vmDir: r.vmDir, golden: filepath.Join(r.vmDir, testLinuxGolden), size: vmSize{cpus: 2, memGB: 2},
		deadline: r.clk.now(), admin: login{user: linuxAdmin, key: "/k"}, image: "sha256:x", ghContext: "/ctx", tty: true, docker: true}
	c := p.container()
	c.tty, c.docker = false, false
	r.labels[linuxLayout.filterProbe()] = "ssh ready"
	r.labels[linuxSessionID] = "give id"
	r.labels[linuxLayout.containerCommand(c, []string{"/bin/true"})] = "entrypoint"
	r.labels[linuxLayout.watchedCommand(homewatch.Home)] = "list home"
	r.labels[linuxLayout.watchedCommand(homewatch.Clone)] = "list clone"
	r.replies = map[string]string{"give id": goldenHostKey + " emu-session\n", "list home": testTar(t, map[string]string{"./.bashrc": "image"}), "list clone": testTar(t, nil)}
	s := r.d.newSession(context.Background(), p)
	defer s.close()
	if err := s.boot(context.Background(), "", "session", false); err != nil {
		t.Fatal(err)
	}
	s.push = s.g
	if err := s.listWatched(context.Background()); err != nil {
		t.Fatal(err)
	}
	s.recordWatched()
	if !inOrder(r.log(), []string{"ssh entrypoint", "ssh list home", "ssh list clone"}) {
		t.Errorf("events %q", r.log())
	}
	b, err := os.ReadFile(workspace.HomeManifestPath(r.c, r.slug))
	if err != nil || !strings.Contains(string(b), `"linux-vm"`) || !strings.Contains(string(b), ".bashrc") {
		t.Errorf("manifest %s, %v", b, err)
	}
	s.teardown(context.Background(), false)
}

// A session clone whose guest answers only over a network device still holds the session's work: the recovery refuses
// without booting it or deleting it, and says which emu can export it.
func TestRecoveryKeepsAClonePredatingVsock(t *testing.T) {
	r := newRig(t)
	r.d.plat = &linux
	clone := linux.clones(r.vmDir).path(r.slug, 999)
	if err := os.MkdirAll(clone, 0o700); err != nil {
		t.Fatal(err)
	}
	err := r.d.recoverClone(context.Background(), sessionPlan{slug: r.slug, vmDir: r.vmDir}, clone)
	if err == nil || !strings.Contains(err.Error(), "its work is still in it") || !strings.Contains(err.Error(), "emu import") {
		t.Errorf("recovery: %v", err)
	}
	if !exists(clone) || len(r.log()) != 0 {
		t.Errorf("clone there %v, events %q; want it kept and nothing booted", exists(clone), r.log())
	}
}

// A proxy VM an earlier emu left running has no ssh socket: a session is told to stop it rather than failing at its
// first connection to it.
func TestRunningProxyVMWithoutItsSocketIsRefused(t *testing.T) {
	r := newRig(t)
	pv := r.d.proxyVM()
	if _, _, err := pv.guest(); err != nil {
		t.Fatalf("with its socket: %v", err)
	}
	if err := os.Remove(pv.sshSock()); err != nil {
		t.Fatal(err)
	}
	var ref sys.Refusal
	if _, err := pv.ensure(context.Background()); !errors.As(err, &ref) || ref.Try != "emu vm proxy stop" {
		t.Errorf("ensure: %v; want a refusal naming emu vm proxy stop", err)
	}
}

// The self-check's look at what leads out of a Linux guest: a NIC and a default route do, up or down; the loopback and
// Docker's bridges do not; a guest it cannot look at does not pass.
func TestLinuxUplinks(t *testing.T) {
	const (
		routeHead = "Iface\tDestination\tGateway \tFlags\tRefCnt\tUse\tMetric\tMask\t\tMTU\tWindow\tIRTT\n"
		docker0   = "docker0\t000011AC\t00000000\t0001\t0\t0\t0\t0000FFFF\t0\t0\t0\n"
		viaNIC    = "enp0s1\t00000000\t0140A8C0\t0003\t0\t0\t1024\t00000000\t0\t0\t0\n"
		zero6     = "00000000000000000000000000000000"
		none6     = zero6 + " 00 " + zero6 + " 00 " + zero6 + " ffffffff 00000001 00000000 00200200       lo\n"
		default6  = zero6 + " 00 " + zero6 + " 00 fe800000000000000000000000000001 00000400 00000001 00000000 00000003   enp0s1\n"
	)
	for _, tc := range []struct {
		name, route, route6 string
		links               []string // an interface; "NAME/device" for one with a device
		want                string
	}{
		{"a Linux VM of emu's", routeHead + docker0, none6, []string{"lo", "docker0", "br-1", "veth0"}, ""},
		{"no IPv6", routeHead, "", []string{"lo"}, ""},
		{"a NIC, down", routeHead, none6, []string{"lo", "enp0s1/device"}, "the network device enp0s1\n"},
		{"a NIC, up", routeHead + viaNIC, none6 + default6, []string{"lo", "enp0s1/device"},
			"the network device enp0s1\na default route on enp0s1\nan IPv6 default route on enp0s1\n"},
		{"a tunnel's default route", routeHead + strings.ReplaceAll(viaNIC, "enp0s1", "tun0"), none6, []string{"lo", "tun0"}, "a default route on tun0\n"},
		{"no routes to read", "", none6, []string{"lo"}, "its interfaces and routes cannot be read\n"},
		{"no interfaces to read", routeHead, none6, nil, "its interfaces and routes cannot be read\n"},
	} {
		root := t.TempDir()
		for _, l := range tc.links {
			if err := os.MkdirAll(filepath.Join(root, "sys/class/net", l), 0o700); err != nil {
				t.Fatal(err)
			}
		}
		if tc.route != "" {
			writeFile(t, filepath.Join(root, "proc/net/route"), tc.route)
		}
		if tc.route6 != "" {
			writeFile(t, filepath.Join(root, "proc/net/ipv6_route"), tc.route6)
		}
		out, err := exec.Command("/bin/bash", "-euo", "pipefail", "-c", linuxUplinks+"\nuplinks \"$1\"", "emu", root).CombinedOutput()
		if err != nil || string(out) != tc.want {
			t.Errorf("%s: %q, %v; want %q", tc.name, out, err, tc.want)
		}
	}
}

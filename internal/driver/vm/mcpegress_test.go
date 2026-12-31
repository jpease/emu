package vm

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/proxy"
)

// emu mcp tools and emu mcp file reach the proxy VM's mcp listener through a socket only they hold: an ssh of the proxy
// VM's admin forwards it for as long as the caller does, and nothing of it stays behind.
func TestMCPEgress(t *testing.T) {
	r := keyRig(t, "UNRELATED=1")
	ensured := false
	r.d.ensureProxy = func(context.Context, *config.Config) error { ensured = true; return nil }
	var spec procSpec
	var p *fakeProc
	r.d.fx.start = starterFunc(func(s procSpec) (proc, error) {
		spec, p = s, &fakeProc{r: r, ch: make(chan struct{})}
		writeFile(t, sidecarSocket(s), "") // the socket ssh would listen on
		in := s.io.stdin.(*os.File)
		fd, err := syscall.Dup(int(in.Fd())) // the caller closes its copy once start returns
		if err != nil {
			return nil, err
		}
		f := os.NewFile(uintptr(fd), "forward stdin")
		go func(p *fakeProc) {
			_, _ = io.Copy(io.Discard, f)
			_ = f.Close()
			p.exit(0)
		}(p)
		return p, nil
	})

	sock, stop, err := r.d.MCPEgress(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !ensured {
		t.Error("the proxy VM was not started before the forward")
	}
	forward := spec.args[slices.Index(spec.args, "-L")+1]
	if forward != sock+":127.0.0.1:"+strconv.Itoa(proxy.SquidPortMCP) || slices.Contains(spec.args, "-R") ||
		!strings.Contains(spec.args[slices.Index(spec.args, "-l")+1], linuxAdmin) {
		t.Errorf("forward %q of %q", forward, spec.args)
	}
	dir := filepath.Dir(sock)
	if fi, err := os.Stat(dir); err != nil || fi.Mode().Perm() != 0o700 || filepath.Dir(dir) != r.c.TmpDir {
		t.Errorf("socket %s is not in a 0700 directory of EMU_TMP: %v %v", sock, fi, err)
	}
	if exited(p) {
		t.Fatal("the forward ended while the caller held it")
	}
	stop()
	if !exited(p) {
		t.Error("the forward runs on after stop")
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("%s stays after stop: %v", dir, err)
	}
}

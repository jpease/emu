package service

import (
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func TestServiceCheck(t *testing.T) {
	ok := Service{Name: "db", Image: "postgres:17", Port: 5432, Env: []string{"POSTGRES_PASSWORD=postgres"}, Ready: "pg_isready -U postgres"}
	for _, image := range []string{"redis", "redis:7", "postgres:17-alpine", "ghcr.io/owner/app/db:1.2", "localhost:5000/x", "Registry.Example:443/x",
		"redis@sha256:" + strings.Repeat("a", 64), "redis:7@sha256:" + strings.Repeat("a", 64)} {
		s := ok
		s.Image = image
		if err := s.Check(); err != nil {
			t.Errorf("image %q: %v", image, err)
		}
	}
	for name, tc := range map[string]struct {
		edit func(*Service)
		want string
	}{
		"name":          {func(s *Service) { s.Name = "-db" }, "name"},
		"image option":  {func(s *Service) { s.Image = "--privileged" }, "image"},
		"image empty":   {func(s *Service) { s.Image = "" }, "image"},
		"image spaces":  {func(s *Service) { s.Image = "redis --privileged" }, "image"},
		"image digest":  {func(s *Service) { s.Image = "redis@sha256:abc" }, "image"},
		"no port":       {func(s *Service) { s.Port = 0 }, "port"},
		"low port":      {func(s *Service) { s.Port = 80 }, "from 1024 to 65535"},
		"high port":     {func(s *Service) { s.Port = 65536 }, "from 1024 to 65535"},
		"emu's port":    {func(s *Service) { s.Port = 3128 }, "emu's own"},
		"env name":      {func(s *Service) { s.Env = []string{"A B=1"} }, "env"},
		"env newline":   {func(s *Service) { s.Env = []string{"X=a\nb"} }, "env"},
		"ready newline": {func(s *Service) { s.Ready = "a\nb" }, "ready"},
		"ready empty":   {func(s *Service) { s.Ready = " " }, "ready"},
	} {
		s := ok
		tc.edit(&s)
		if err := s.Check(); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, want it to contain %q", name, err, tc.want)
		}
	}
}

// fakeDocker is a docker CLI for the start script: it logs its arguments and answers by service image or container.
const fakeDocker = `#!/bin/bash
printf '%s\n' "$*" >>"$LOG"
shift 2 # -H HOST
case "$1" in
  pull) [ "$3" != gone:1 ] || { echo "Error response from daemon: not found" >&2; exit 1; } ;;
  run) case "$*" in *busy:1) echo "port is already allocated" >&2; exit 125 ;; esac ;;
  inspect) case "$4" in *-crash) echo "false 3" ;; *) echo "true 0" ;; esac ;;
  logs) echo "first"; printf 'config \033[31mbroken\n' ;;
  exec) case "$2" in *-late) echo "still loading"; exit 1 ;; esac ;;
esac
`

// start runs the start script over fakeDocker and returns what is not ready and the docker commands it ran.
func start(t *testing.T, services ...Service) ([]string, string) {
	t.Helper()
	if _, err := exec.LookPath("timeout"); err != nil {
		t.Skip("no timeout(1)")
	}
	dir := t.TempDir()
	docker, log := filepath.Join(dir, "docker"), filepath.Join(dir, "log")
	if err := os.WriteFile(docker, []byte(fakeDocker), 0o700); err != nil {
		t.Fatal(err)
	}
	args := append([]string{"-c", StartScript}, Args(docker, "unix:///s", 1, services)...)
	cmd := exec.Command("bash", args...)
	cmd.Env = append(os.Environ(), "LOG="+log)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	ran, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	return NotReady(string(out), services), string(ran)
}

// The script starts every service on the loopback with its environment, and names each that cannot be pulled, cannot
// start, exits, or is not ready in time, with why. One that fails does not hide another.
func TestStartScript(t *testing.T) {
	problems, ran := start(t,
		Service{Name: "ok", Image: "redis:7", Port: 6379, Env: []string{"A=one two", "B="}, Ready: "redis-cli ping"},
		Service{Name: "gone", Image: "gone:1", Port: 6380, Ready: "true"},
		Service{Name: "busy", Image: "busy:1", Port: 6381, Ready: "true"},
		Service{Name: "crash", Image: "redis:7", Port: 6382, Ready: "true"},
		Service{Name: "late", Image: "redis:7", Port: 6383, Ready: "check it"})
	want := []string{
		"gone: cannot pull gone:1: Error response from daemon: not found",
		"busy: cannot start: port is already allocated",
		"crash: it exited with status 3: config [31mbroken",
		"late: not ready after 1s: still loading",
	}
	if !slices.Equal(problems, want) {
		t.Errorf("not ready:\n%q\nwant\n%q", problems, want)
	}
	for _, line := range []string{
		"-H unix:///s pull -q redis:7",
		"-H unix:///s run -d --pull never --name emu-service-ok -p 127.0.0.1:6379:6379 -e A=one two -e B= redis:7",
		"-H unix:///s exec emu-service-ok /bin/sh -c redis-cli ping",
		"-H unix:///s exec emu-service-late /bin/sh -c check it",
	} {
		if !strings.Contains(ran, line+"\n") {
			t.Errorf("docker was not run with %q:\n%s", line, ran)
		}
	}
}

// Without a ready command a service is ready once its port keeps a connection open. A port nothing answers behind takes
// the connection and closes it at once, as Docker's port forward does, and is not ready.
func TestStartScriptPortProbe(t *testing.T) {
	listen := func(serve func(net.Conn)) int {
		l, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = l.Close() })
		go func() {
			for {
				c, err := l.Accept()
				if err != nil {
					return
				}
				go serve(c)
			}
		}()
		return l.Addr().(*net.TCPAddr).Port
	}
	quiet := listen(func(net.Conn) {})
	greets := listen(func(c net.Conn) { _, _ = c.Write([]byte("hello\n")) })
	closes := listen(func(c net.Conn) { _ = c.Close() })
	problems, _ := start(t, Service{Name: "quiet", Image: "a", Port: quiet}, Service{Name: "greets", Image: "a", Port: greets},
		Service{Name: "closes", Image: "a", Port: closes})
	if want := []string{"closes: not ready after 1s: nothing answers on 127.0.0.1:" + strconv.Itoa(closes)}; !slices.Equal(problems, want) {
		t.Errorf("not ready %q, want %q", problems, want)
	}
}

// A service the script says nothing about, as when it was cut short, is not taken for ready.
func TestNotReadyMissingAnswer(t *testing.T) {
	if got := NotReady("a\t\n", []Service{{Name: "a"}, {Name: "b"}}); !slices.Equal(got, []string{"b: emu could not tell whether it started"}) {
		t.Errorf("not ready %q", got)
	}
}

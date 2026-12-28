//go:build integration

package docker

import (
	"bufio"
	"fmt"
	"net"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jpease/emu/internal/service"
)

// The script that starts a repo's declared services (service.StartScript), over this host's Docker in place of a
// session's own engine. Once it returns, Redis, declared without a ready command, answers on 127.0.0.1, PostgreSQL has
// passed its own, and a service whose port nothing listens on is named as not ready.
func TestDeclaredServicesAnswer(t *testing.T) {
	needDocker(t)
	docker, err := exec.LookPath("docker")
	if err != nil {
		t.Fatal(err)
	}
	host, err := exec.Command(docker, "context", "inspect", "-f", "{{.Endpoints.docker.Host}}").Output()
	if err != nil {
		t.Fatalf("the engine's address: %v", err)
	}
	freePort := func() int {
		l, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = l.Close() }()
		return l.Addr().(*net.TCPAddr).Port
	}
	redis := service.Service{Name: "it-redis", Image: "redis:8", Port: 6379}
	port := freePort()
	db := service.Service{Name: "it-db", Image: "postgres:17-alpine", Port: port, Ready: "pg_isready -h 127.0.0.1 -U postgres",
		Env: []string{"PGPORT=" + strconv.Itoa(port), "POSTGRES_PASSWORD=postgres"}}
	silent := service.Service{Name: "it-silent", Image: "redis:8", Port: freePort()} // Redis listens on 6379 in it
	services := []service.Service{redis, db, silent}
	for _, s := range services {
		box := "emu-service-" + s.Name
		_ = exec.Command(docker, "rm", "-f", "-v", box).Run()
		t.Cleanup(func() { _ = exec.Command(docker, "rm", "-f", "-v", box).Run() })
	}
	args := append([]string{"-c", service.StartScript}, service.Args(docker, strings.TrimSpace(string(host)), 40, services)...)
	out, err := exec.Command("bash", args...).Output()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	want := []string{fmt.Sprintf("it-silent: not ready after 40s: nothing answers on 127.0.0.1:%d", silent.Port)}
	if got := service.NotReady(string(out), services); !slices.Equal(got, want) {
		t.Fatalf("not ready %q, want %q", got, want)
	}
	c, err := net.DialTimeout("tcp4", "127.0.0.1:6379", 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	_ = c.SetDeadline(time.Now().Add(5 * time.Second))
	_, _ = c.Write([]byte("PING\r\n"))
	if reply, err := bufio.NewReader(c).ReadString('\n'); err != nil || reply != "+PONG\r\n" {
		t.Errorf("Redis answered %q, %v", reply, err)
	}
}

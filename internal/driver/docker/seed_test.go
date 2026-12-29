package docker

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
)

// seedInFakeDocker runs ensureSeeded in dir for a new one-commit repository there, which commits as Owner, and returns
// its error and the calls the fake docker got.
func seedInFakeDocker(t *testing.T, ctx context.Context, dir string, hostIdentity bool) (calls string, err error) {
	t.Helper()
	host := filepath.Join(dir, "repo")
	for _, a := range [][]string{{"init", "-q", "-b", "main", host}, {"-C", host, "-c", "user.name=t", "-c", "user.email=t@t",
		"-c", "commit.gpgsign=false", "commit", "-q", "--allow-empty", "-m", "x"},
		{"-C", host, "config", "user.name", "Owner"}, {"-C", host, "config", "user.email", "owner@example.com"}} {
		if out, err := exec.Command("git", a...).CombinedOutput(); err != nil {
			t.Fatalf("git %q: %v\n%s", a, err, out)
		}
	}
	c := &config.Config{Image: "img", TmpDir: filepath.Join(dir, "tmp"), StateDir: filepath.Join(dir, "state")}
	slug := repo.SlugFor(host)
	_, err = ensureSeeded(c, ctx, workspaceVolume(slug), driver.SeedSpec{Root: repo.Path{Root: host}, Slug: slug, HostIdentity: hostIdentity})
	b, readErr := os.ReadFile(filepath.Join(dir, "calls"))
	if readErr != nil {
		t.Fatal(readErr)
	}
	return string(b), err
}

// The clone commits as agent; with HostIdentity (policy host_git_identity) it commits as the host repo does.
func TestSeedIdentity(t *testing.T) {
	for _, tc := range []struct {
		name string
		host bool
		want string
	}{
		{"default", false, "GIT_NAME=agent -e GIT_EMAIL=agent@localhost "},
		{"host", true, "GIT_NAME=Owner -e GIT_EMAIL=owner@example.com "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, child := inFakeDocker(t, "[ \"$1 $2\" != 'volume inspect' ] || exit 1\n[ \"$1\" != run ] || echo \"$*\" >> \"$dir/calls\"\nexit 0\n")
			if !child {
				return
			}
			calls, err := seedInFakeDocker(t, context.Background(), dir, tc.host)
			if err != nil || !strings.Contains(calls, tc.want) {
				t.Errorf("err %v; the seed lacks %q:\n%s", err, tc.want, calls)
			}
		})
	}
}

func assertWorkspaceUntouched(t *testing.T, calls string) {
	t.Helper()
	for _, bad := range []string{"volume rm", "volume create", "run "} {
		if strings.Contains(calls, bad) {
			t.Errorf("docker %s ran on a workspace emu could not look at:\n%s", bad, calls)
		}
	}
}

func TestSeedLeavesAWorkspaceItCannotSee(t *testing.T) {
	dir, child := inFakeDocker(t, "case \"$1 $2\" in 'volume inspect'|'volume ls') kill -INT $PPID; sleep 0.2; exit 130 ;; esac\n")
	if !child {
		return
	}
	ctx, release := signal.NotifyContext(context.Background(), syscall.SIGINT)
	defer release()
	calls, err := seedInFakeDocker(t, ctx, dir, false)
	var exit sys.ExitError
	if !errors.As(err, &exit) || exit.Code != 130 {
		t.Errorf("err = %v, want exit 130", err)
	}
	assertWorkspaceUntouched(t, calls)
}

func TestSeedRefusesWhenTheVolumeCheckFails(t *testing.T) {
	dir, child := inFakeDocker(t, "[ \"$1\" = volume ] && [ ! -e \"$dir/failed\" ] && { : > \"$dir/failed\"; exit 1; }\nexit 0\n")
	if !child {
		return
	}
	calls, err := seedInFakeDocker(t, context.Background(), dir, false)
	var exit sys.ExitError
	if err == nil || errors.As(err, &exit) && exit.Code == 130 {
		t.Errorf("err = %v, want a failure that is not an interrupt", err)
	}
	assertWorkspaceUntouched(t, calls)
}

func TestSeedRemovesTheVolumeItCreatedWhenSeedingFails(t *testing.T) {
	dir, child := inFakeDocker(t, "[ \"$1\" = run ] && exit 1\nexit 0\n")
	if !child {
		return
	}
	calls, err := seedInFakeDocker(t, context.Background(), dir, false)
	if err == nil {
		t.Error("a failed seed returned no error")
	}
	if n := strings.Count(calls, "volume rm "); n != 1 {
		t.Errorf("volume rm ran %d times, want once:\n%s", n, calls)
	}
}

func TestSeededFromStatus(t *testing.T) {
	for _, tc := range []struct {
		code    int
		seeded  bool
		wantErr bool
	}{
		{0, true, false},
		{1, false, false},
		{125, false, true},
		{127, false, true},
		{143, false, true},
	} {
		got, err := seededFromStatus(tc.code)
		if got != tc.seeded || (err != nil) != tc.wantErr {
			t.Errorf("seededFromStatus(%d) = %v, %v", tc.code, got, err)
		}
	}
}

func TestVolumeIdentityError(t *testing.T) {
	slug := repo.SlugFor("/w/app")
	labelled := map[string]string{"emu.repo": "/w/app", rootsLabel: "aaa"}
	if err := volumeIdentityError(context.Background(), slug, labelled, "/w/app", "aaa"); err != nil {
		t.Errorf("same repo refused: %v", err)
	}
	err := volumeIdentityError(context.Background(), slug, labelled, "/w/app", "bbb")
	if err == nil || !strings.Contains(err.Error(), "was seeded from /w/app") || !strings.Contains(err.Error(), "emu rm "+slug.String()) {
		t.Errorf("another repo at the same path: %v", err)
	}
	// A volume made before the label existed is trusted; the host record adopts it.
	if err := volumeIdentityError(context.Background(), slug, map[string]string{"emu.repo": "/w/app"}, "/w/app", "bbb"); err != nil {
		t.Errorf("legacy volume refused: %v", err)
	}
}

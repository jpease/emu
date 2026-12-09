package docker

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
)

func verifyJob() importer.VerifyJob {
	return importer.VerifyJob{Repo: "/host/repo", Slug: repo.SlugFor("/host/repo"), Ref: "refs/agent/s/feat", Branch: "feat",
		Commit: strings.Repeat("c", 40), Command: "just check-repo", Image: "web-test", CPUs: "2", Mem: sys.Mem(4 * sys.GiB), Shm: sys.Mem(sys.GiB)}
}

// The verify container is export's profile with a session's caps: no network, every hardening flag, the repo's
// session image, and nothing of the host. The tree arrives as a bundle on stdin; no bind mount, no HOME or workspace
// volume and no provider key reaches it.
func TestVerifyArgs(t *testing.T) {
	job := verifyJob()
	image := sessionImage("emu:latest", job.Image)
	args := verifyArgs(job, "emu-verify-x", image, Deadline(1795000000), nil)
	at := slices.Index(args, image)
	if image != "emu-web-test:latest" || at < 0 {
		t.Fatalf("image %q not in %q", image, args)
	}
	opts, cmd := args[:at], args[at:]
	joined := "\x00" + strings.Join(opts, "\x00") + "\x00"
	for _, want := range [][]string{
		{"run", "--rm", "-i"},
		{"--network", "none"},
		{"--cpus", "2"}, {"--shm-size", "1024m"}, {"--memory", "4096m"}, {"--memory-swap", "4096m"}, {"--pids-limit", "2048"},
		hardenArgs(),
		{"--mount", "type=volume,destination=/work"},
		{"--tmpfs", "/home/agent:size=1g,mode=1777,exec"},
		{"--label", deadlineLabel + "=1795000000"},
		{"--label", slugLabel(job.Slug)},
	} {
		if !strings.Contains(joined, "\x00"+strings.Join(want, "\x00")+"\x00") {
			t.Errorf("verify container lacks %q: %q", want, opts)
		}
	}
	for i, a := range opts {
		switch {
		case a == "-v" || a == "--volume" || strings.HasPrefix(a, "--volume="):
			t.Errorf("verify container mounts %q", opts[i+1])
		case strings.Contains(a, "source=") || strings.Contains(a, "src=") || strings.Contains(a, "type=bind"):
			t.Errorf("verify container mounts a host path: %q", a)
		case strings.Contains(a, "emu-ws-") || strings.Contains(a, "emu-home-"):
			t.Errorf("verify container gets a session volume: %q", a)
		case a == "-e" && opts[i+1] != "LANG=C.UTF-8" && opts[i+1] != "EMU_VERIFY=1":
			t.Errorf("verify container gets environment %q", opts[i+1])
		case a == "--env" || a == "--env-file" || a == "--privileged" || a == "--cap-add":
			t.Errorf("verify container gets %s", a)
		}
	}
	if want := []string{image, "bash", "-c", driver.VerifyScript, "emu", "refs/agent/s/feat", "feat", job.Commit, "just check-repo", "", "", strconv.Itoa(importer.ReportMax + 1)}; !slices.Equal(cmd, want) {
		t.Errorf("command = %q, want %q", cmd, want)
	}
	// The policy's report path is the script's sixth argument, and only the policy sets it.
	job.Report = importer.ReportSpec{Format: "junit", Path: "build/junit.xml"}
	if got := driver.VerifyScriptArgs(job); got[6] != "build/junit.xml" || got[7] != strconv.Itoa(importer.ReportMax+1) {
		t.Errorf("script arguments = %q", got)
	}
}

// The history a verify run starts from is mounted read-only at /seed, and nothing else of the host is.
func TestVerifyMountsTheSeedReadOnly(t *testing.T) {
	job := verifyJob()
	job.Seed = importer.VerifySeed{Dir: t.TempDir(), Tips: []string{strings.Repeat("a", 40)}}
	d := Driver{Config: &config.Config{}}
	mounts, release, err := d.verifyMounts(context.Background(), job, t.TempDir())
	defer release()
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"-v", job.Seed.Dir + ":/seed:ro"}; !slices.Equal(mounts, want) {
		t.Errorf("mounts = %q, want %q", mounts, want)
	}
}

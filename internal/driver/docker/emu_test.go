package docker

import (
	"strings"
	"testing"

	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/repo"
)

// The hardening flags are the product; pin them.
func TestContainerArgsHardening(t *testing.T) {
	o := &driver.RunOptions{Tool: "claude", CPUs: "3", Net: "dev"}
	a, err := containerArgs(o, nil, "xterm-256color", SessionID{s: "n"}, repo.SlugFor("/r/slug"), true, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	joined := " " + strings.Join(a, " ") + " "
	for _, must := range []string{" --cap-drop ALL ", " no-new-privileges ", " --read-only ", " --user 1000:1000 ",
		" --network n-net ", " --memory 6144m ", " --memory-swap 6144m ", " --pids-limit 2048 ", " HTTPS_PROXY=http://emu-proxy:3129 ", " -it ",
		" --label emu.session=n "} {
		if !strings.Contains(joined, must) {
			t.Errorf("missing %q in %s", must, joined)
		}
	}
	if strings.Contains(joined, "--privileged") || strings.Contains(joined, "docker.sock") {
		t.Error("container must not be privileged or see the docker socket")
	}
}

func TestContainerArgsLLMProfile(t *testing.T) {
	a, err := containerArgs(&driver.RunOptions{Tool: "claude", CPUs: "3", Net: proxy.NetLLM}, nil, "xterm-256color", SessionID{s: "n"}, repo.SlugFor("/r/s"), false, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	joined := " " + strings.Join(a, " ") + " "
	for _, must := range []string{" --network n-net ", " HTTPS_PROXY=http://emu-proxy:3128 "} {
		if !strings.Contains(joined, must) {
			t.Errorf("missing %q in %s", must, joined)
		}
	}
	if strings.Contains(joined, ":3129") {
		t.Errorf("llm session must not reference the dev listener: %s", joined)
	}
}

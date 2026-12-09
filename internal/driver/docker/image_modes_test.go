package docker

import (
	"io/fs"
	"regexp"
	"strings"
	"testing"

	shipped "github.com/jpease/emu"
)

// The rust stage must take group and other write off the two trees the final stage copies: the official image ships
// them world-writable, and --read-only alone would then be all that keeps the agent user from replacing cargo or
// rustc. The built image is checked by TestImageHasNoWorldWritableFiles (integration).
func TestDockerfileRustStageDropsGroupAndOtherWrite(t *testing.T) {
	b, err := fs.ReadFile(shipped.Assets, "image/Dockerfile")
	if err != nil {
		t.Fatal(err)
	}
	stages := regexp.MustCompile(`(?m)^FROM `).Split(string(b), -1)
	var rust string
	for _, s := range stages {
		if strings.Contains(strings.SplitN(s, "\n", 2)[0], " AS rust") {
			rust = s
		}
	}
	if rust == "" {
		t.Fatal("image/Dockerfile has no rust stage")
	}
	for _, tree := range []string{"/usr/local/rustup", "/usr/local/cargo"} {
		ok := false
		for _, l := range strings.Split(rust, "\n") {
			if strings.HasPrefix(l, "RUN ") && strings.Contains(l, "chmod -R go-w") && strings.Contains(l, tree) {
				ok = true
			}
		}
		if !ok {
			t.Errorf("the rust stage does not run `chmod -R go-w` on %s", tree)
		}
		if !regexp.MustCompile(`COPY --from=rust\s+` + tree + `\s`).Match(b) {
			t.Errorf("the final stage no longer copies %s from the rust stage; update this test", tree)
		}
	}
}

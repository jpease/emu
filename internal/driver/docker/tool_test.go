package docker

import (
	"slices"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/tool"
)

func TestContainerArgsPassNamesOnly(t *testing.T) {
	a, err := containerArgs(&driver.RunOptions{Tool: tool.ToolCodex, CPUs: "3", Net: "dev"}, []string{"OPENAI_API_KEY=secret"}, "xterm-256color", SessionID{s: "n"}, repo.SlugFor("/r/s"), false, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(a, "OPENAI_API_KEY") || strings.Contains(strings.Join(a, " "), "secret") {
		t.Errorf("want -e OPENAI_API_KEY with no value in argv: %v", a)
	}
}

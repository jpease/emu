package taskctl

import (
	"regexp"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/guide"
)

// The guide's "Task tools are not in this session" section names every tool the lead agent has, so a session knows
// which ones to stop at. The section must name each of tools() and nothing else the surface does not have.
func TestGuideSectionNamesExactlyTheLeadTools(t *testing.T) {
	const heading = "## Task tools are not in this session"
	start := strings.Index(guide.Linux, heading)
	if start < 0 {
		t.Fatalf("guide lacks %q", heading)
	}
	section := guide.Linux[start+len(heading):]
	if end := strings.Index(section, "\n## "); end >= 0 {
		section = section[:end]
	}

	known := map[string]bool{}
	for _, tool := range tools() {
		known[tool.name] = true
		if !strings.Contains(section, "`"+tool.name+"`") {
			t.Errorf("guide section lacks tool %q", tool.name)
		}
	}
	for _, m := range regexp.MustCompile("`((?:task|issue|outbox)_[a-z_]+)`").FindAllStringSubmatch(section, -1) {
		if !known[m[1]] {
			t.Errorf("guide section names %q, which is not on the control surface", m[1])
		}
	}
}

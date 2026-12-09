package importer

import (
	"bytes"
	"strings"
	"testing"
)

func TestReviewJSONAllowedActions(t *testing.T) {
	host, _ := importedBranch(t)
	useScanner(t, &fakeScanner{missing: true})
	heads, err := importedHeads(host, "refs/agent/s")
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := reviewJSON(&out, host, "main", heads, Acceptance{}, nil, ownScope); err != nil {
		t.Fatal(err)
	}
	doc := decodeReview(t, out.Bytes())
	if len(doc.AllowedActions) != 1 || doc.AllowedActions[0].Action != "import" || doc.AllowedActions[0].Command != "emu import "+host {
		t.Errorf("repo actions = %+v", doc.AllowedActions)
	}
	b := doc.Branches[0]
	// The branch carries .claude/settings.json, which blocks an import without --accept-risky; its actions are review and
	// land (whose confirmation lists the change), never the override.
	if len(b.Blocking) == 0 {
		t.Fatalf("fixture is not blocked: %+v", b)
	}
	if len(b.AllowedActions) != 2 || b.AllowedActions[0].Action != "review" || b.AllowedActions[0].Command != "emu review --branch feat "+host ||
		b.AllowedActions[1].Command != "emu land --branch feat "+host {
		t.Errorf("branch actions = %+v", b.AllowedActions)
	}
	for _, a := range append(doc.AllowedActions, b.AllowedActions...) {
		for _, bad := range []string{"--accept-risky", "--yes", "--force", "--allow"} {
			if strings.Contains(a.Command, bad) {
				t.Errorf("action %+v carries %s", a, bad)
			}
		}
	}
}

package cli

import (
	"strings"
	"testing"

	"github.com/jpease/emu/internal/mcpgw"
	"github.com/jpease/emu/internal/policy"
)

func toolObjects(t *testing.T, js ...string) []*mcpgw.Object {
	t.Helper()
	var out []*mcpgw.Object
	for _, j := range js {
		v, err := mcpgw.Decode([]byte(j))
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, v.(*mcpgw.Object))
	}
	return out
}

// Approving a server's tools names each repo whose pins miss them all.
func TestPinWarningsNameTheRepo(t *testing.T) {
	p, err := policy.ParsePolicy("p.toml", `
[mcp_server.tracker]
url = "https://mcp.example.com/mcp"
read = ["get_issue", "whoami"]
[repo."/a"]
mcp = ["tracker"]
[repo."/a".mcp_pins.tracker]
repository = ["x/a"]
[repo."/b"]
mcp = ["tracker"]
[repo."/b".mcp_pins.tracker]
repositry = ["x/b"]
`)
	if err != nil {
		t.Fatal(err)
	}
	approved := map[string]mcpgw.Approval{"get_issue": {Hash: "h", Props: []string{"repository"}}, "whoami": {Hash: "h"}}
	got := pinWarnings(p, "tracker", approved)
	if len(got) != 1 || !strings.Contains(got[0], `[repo."/b"]`) || !strings.Contains(got[0], `"repositry"`) {
		t.Errorf("warnings %q: want one, for /b", got)
	}
}

func TestMCPToolList(t *testing.T) {
	tools := toolObjects(t,
		`{"name":"get_issue","description":"Get one\u001b[2J issue\nsecond line","annotations":{"readOnlyHint":true},"inputSchema":{"type":"object","properties":{"repository":{"type":"string"}}}}`,
		`{"name":"create_comment","description":"Comment"}`,
		`{"name":"search","annotations":{"readOnlyHint":true}}`,
		`{"name":"delete_repo"}`,
		`{"name":"plain"}`,
	)
	s := mcpgw.Server{Name: "tracker", Read: []string{"get_issue", "plain"}, Write: []string{"create_comment"}}
	approved := map[string]mcpgw.Approval{"plain": {Hash: "stale"}}
	names, err := approveTools(tools, s, approved, []string{"get_issue"})
	if err != nil || strings.Join(names, ",") != "get_issue" {
		t.Fatalf("approve: %v %v", names, err)
	}
	if a := approved["get_issue"]; len(a.Hash) != 64 || strings.Join(a.Props, ",") != "repository" {
		t.Errorf("approval = %+v", a)
	}
	if _, err := approveTools(tools, s, approved, []string{"delete_repo"}); err == nil {
		t.Error("a hidden tool was approved")
	}
	if _, err := approveTools(tools, s, approved, []string{"nope"}); err == nil {
		t.Error("an unknown tool was approved")
	}
	var b strings.Builder
	writeToolList(&b, tools, s, approved)
	out := b.String()
	for _, want := range []string{
		"get_issue                        read    approved",
		"server claims (hints only): readOnlyHint",
		"create_comment                   write   not approved",
		"plain                            read    changed since approval",
		"delete_repo                      hidden  -",
		`# read = ["search"]`,
		`# write = ["delete_repo"]`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "\x1b") || strings.Contains(out, "second line") {
		t.Errorf("description not cleaned to one line:\n%s", out)
	}
}

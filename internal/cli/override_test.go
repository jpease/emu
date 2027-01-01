package cli

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/emu"
	"github.com/jpease/emu/internal/ghctx"
	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/policy"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
)

// The three security overrides (emu denied --allow --yes, emu outbox --file --yes, emu import --accept-risky) need
// a person at a terminal: each refuses without a terminal on stdin or stdout and under --no-input, and passes when
// unattended_overrides names it. At a terminal they pass with no policy. emu import --accept-secrets needs the person whatever policy says.
func TestOverridesNeedATerminal(t *testing.T) {
	none, err := policy.ParsePolicy("policy.toml", "")
	if err != nil {
		t.Fatal(err)
	}
	const unattended = "unattended_overrides = [\"allow\"]\n[repo.\"/\"]\nunattended_overrides = [\"accept-risky\", \"outbox\"]\n"
	named, err := policy.ParsePolicy("policy.toml", unattended)
	if err != nil {
		t.Fatal(err)
	}
	target := ghctx.Repo{Owner: "acme", Name: "tracker"}
	for name, con := range map[string]sys.Console{
		"no terminal":           {In: strings.NewReader(""), Out: io.Discard, OutTTY: true},
		"stdout not a terminal": {In: strings.NewReader(""), Out: io.Discard, TTY: true},
		"--no-input":            {In: strings.NewReader(""), Out: io.Discard, TTY: true, OutTTY: true, NoInput: true},
		"at a terminal":         {In: strings.NewReader(""), Out: io.Discard, TTY: true, OutTTY: true},
	} {
		atTerminal := name == "at a terminal"
		check := func(what string, err error, pass bool) {
			t.Helper()
			var r sys.Refusal
			switch {
			case pass && err != nil:
				t.Errorf("%s, %s: %v, want it let through", what, name, err)
			case !pass && (!errors.As(err, &r) || !strings.Contains(r.What, "needs a person at a terminal")):
				t.Errorf("%s, %s: %v, want a refusal needing a terminal", what, name, err)
			}
		}

		c := allowConfig(t)
		allow := deniedAllowCommand{host: "new.example", net: proxy.NetDev, yes: true}
		check("denied --allow --yes", allow.run(c, con, io.Discard), atTerminal)
		if err := os.WriteFile(filepath.Join(c.ConfigDir, policy.PolicyFile), []byte(unattended), 0o600); err != nil {
			t.Fatal(err)
		}
		check("denied --allow --yes, policy allow", (deniedAllowCommand{host: "other.example", net: proxy.NetDev, yes: true}).run(c, con, io.Discard), true)

		ob := outbox{root: repo.Path{Root: "/r"}, target: target, unattended: none.Unattended("/r", policy.OverrideOutbox)}
		check("outbox --file --yes", ob.file(true, someReviewed, con), atTerminal)
		ob.unattended = named.Unattended("/", policy.OverrideOutbox)
		check("outbox --file --yes, policy outbox", ob.file(true, someReviewed, con), true)

		const review = "git -C /r log -p HEAD..abc"
		risky, secrets, both := importer.Overrides{Risky: true}, importer.Overrides{Secrets: true}, importer.Overrides{Risky: true, Secrets: true}
		check("import --accept-risky", emu.ImportOverride(con, none, "/r")(risky, review), atTerminal)
		check("import --accept-risky, policy accept-risky", emu.ImportOverride(con, named, "/")(risky, review), true)
		// No policy lets a secret through without a person.
		check("import --accept-secrets", emu.ImportOverride(con, none, "/r")(secrets, review), atTerminal)
		check("import --accept-secrets, policy accept-risky", emu.ImportOverride(con, named, "/")(secrets, review), atTerminal)
		check("import with both, policy accept-risky", emu.ImportOverride(con, named, "/")(both, review), atTerminal)
		// A repo's table names only that repo's overrides.
		check("import --accept-risky, another repo", emu.ImportOverride(con, named, "/other")(risky, review), atTerminal)
	}
}

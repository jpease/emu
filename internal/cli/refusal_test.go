package cli

import (
	"bytes"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/emu"
	"github.com/jpease/emu/internal/ghctx"
	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/policy"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/workspace"
)

// fixCommands are the first words of a try line: a command the user can run, never prose. git is the read-only
// review of a blocked import, whose branches are not written where emu review reads them.
var fixCommands = []string{"emu", "sudo", "brew", "git", "${EDITOR:-vi}"}

func runnable(try string) bool {
	return slices.Contains(fixCommands, strings.Fields(try + " ")[0])
}

// Every refusal that can be provoked here with fakes names a command to run: error, then try.
func TestRefusalsNameACommand(t *testing.T) {
	c := allowConfig(t)
	ob := outbox{root: repo.Path{Root: "/r"}, target: ghctx.Repo{Owner: "acme", Name: "tracker"}}
	noTerm := sys.Console{In: strings.NewReader("y\n"), Out: &bytes.Buffer{}}
	noInput := sys.Console{In: strings.NewReader("y\n"), Out: &bytes.Buffer{}, TTY: true, NoInput: true}
	allow := deniedAllowCommand{host: "new.example", net: proxy.NetDev}
	live := workspace.LiveError{Slug: repo.SlugFor("/r/a")}
	liveSession := workspace.LiveError{Slug: repo.SlugFor("/r/a"), Sessions: []string{"emu-claude-a-1"}}
	ws := workspace.Info{Kind: workspace.KindContainer, Slug: repo.SlugFor("/r/a")}
	for _, tc := range []struct {
		name string
		err  error
	}{
		{"denied --allow, no terminal", allow.run(c, noTerm, &bytes.Buffer{})},
		{"denied --allow, --no-input", allow.run(c, noInput, &bytes.Buffer{})},
		{"outbox --file, no terminal", ob.file(false, reviewedSet{}, noTerm)},
		{"outbox --file, --no-input", ob.file(false, reviewedSet{}, noInput)},
		{"outbox --file, no issues_repo", (outbox{root: repo.Path{Root: "/r"}}).file(true, someReviewed, noTerm)},
		{"workspace lock held", live},
		{"workspace session live", liveSession},
		{"rm of unimported work", workspace.Removable(ws, workspace.WorkState{Commits: 1}, false, "emu rm --force a")},
		{"rm of unmeasurable work", workspace.Removable(ws, workspace.WorkState{Unknown: "x"}, false, "emu rm --force a")},
	} {
		var r sys.Refusal
		switch {
		case !errors.As(tc.err, &r):
			t.Errorf("%s: %v is not a sys.Refusal", tc.name, tc.err)
		case r.What == "" || !runnable(r.Try):
			t.Errorf("%s: what %q, try %q; want a message and a command to run", tc.name, r.What, r.Try)
		case !strings.HasSuffix(tc.err.Error(), "\n  try: "+r.Try):
			t.Errorf("%s: %q does not end with its try line", tc.name, tc.err)
		}
	}
}

// issueRef is a decision (D-153) or issue (#187) number, which a user cannot resolve.
var issueRef = regexp.MustCompile(`\bD-[0-9]+|#[0-9]+`)

// Refusal sites are found in the source: every sys.Refuse names a command up front, and nothing builds a try line
// by hand, which would escape that check.
func TestEveryRefuseSiteNamesACommand(t *testing.T) {
	root := filepath.Join("..", "..")
	fset := token.NewFileSet()
	sites := 0
	err := filepath.WalkDir(filepath.Join(root, "internal"), func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		f, err := parser.ParseFile(fset, path, src, 0)
		if err != nil {
			return err
		}
		if !strings.HasSuffix(path, filepath.Join("sys", "refusal.go")) {
			for _, pos := range handBuiltTries(f) {
				t.Errorf("%s builds a try line by hand; use sys.Refuse", fset.Position(pos))
			}
		}
		ast.Inspect(f, func(n ast.Node) bool {
			if call, ok := n.(*ast.CallExpr); ok && (isSysSelector(call.Fun, "Refuse") || isSysSelector(call.Fun, "RefuseNoTry")) {
				ast.Inspect(call, func(m ast.Node) bool {
					if lit, ok := m.(*ast.BasicLit); ok && lit.Kind == token.STRING && issueRef.MatchString(lit.Value) {
						t.Errorf("%s: a refusal names a decision or issue number in %s; say it in words", fset.Position(lit.Pos()), lit.Value)
					}
					return true
				})
			}
			call, ok := n.(*ast.CallExpr)
			if !ok || len(call.Args) != 2 || !isSysSelector(call.Fun, "Refuse") {
				return true
			}
			sites++
			if try, lit := leadingLiteral(call.Args[1]); lit && !runnable(try) {
				t.Errorf("%s: sys.Refuse try %q does not start with a command (%v)", fset.Position(call.Pos()), try, fixCommands)
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if sites < 20 {
		t.Errorf("found only %d sys.Refuse sites; the walk is not reaching the sources", sites)
	}
}

// handBuiltTries are the string literals of f that hold a "\n  try:" line, whether written with an escape in an
// interpreted string or with a real newline in a raw one.
func handBuiltTries(f *ast.File) []token.Pos {
	var at []token.Pos
	ast.Inspect(f, func(n ast.Node) bool {
		if lit, ok := n.(*ast.BasicLit); ok && lit.Kind == token.STRING {
			if s, err := strconv.Unquote(lit.Value); err == nil && strings.Contains(s, "\n  try:") {
				at = append(at, lit.Pos())
			}
		}
		return true
	})
	return at
}

func TestHandBuiltTriesSeesEscapedAndRawLines(t *testing.T) {
	for name, src := range map[string]string{
		"escaped": "package p\nvar s = \"why\\n  try: emu up\"\n",
		"raw":     "package p\nvar s = `why\n  try: emu up`\n",
	} {
		f, err := parser.ParseFile(token.NewFileSet(), "x.go", src, 0)
		if err != nil {
			t.Fatal(err)
		}
		if got := handBuiltTries(f); len(got) != 1 {
			t.Errorf("%s: found %d hand-built try lines, want 1", name, len(got))
		}
	}
	f, err := parser.ParseFile(token.NewFileSet(), "x.go", "package p\nvar s = \"no try line here\"\n", 0)
	if err != nil {
		t.Fatal(err)
	}
	if got := handBuiltTries(f); len(got) != 0 {
		t.Errorf("plain literal flagged: %v", got)
	}
}

func isSysSelector(e ast.Expr, name string) bool {
	s, ok := e.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	id, ok := s.X.(*ast.Ident)
	return ok && id.Name == "sys" && s.Sel.Name == name
}

// leadingLiteral is the string literal an expression starts with, if it starts with one; a try built by a call or
// a variable (sys.Rerun, a parameter) is checked where it is built.
func leadingLiteral(e ast.Expr) (string, bool) {
	switch x := e.(type) {
	case *ast.BasicLit:
		s, err := strconv.Unquote(x.Value)
		return s, err == nil
	case *ast.BinaryExpr:
		return leadingLiteral(x.X)
	}
	return "", false
}

// isOverrideTry reports whether a try line hands out a security override (#188): emu import --accept-risky
// and --accept-secrets, emu denied --allow --yes, emu outbox --file --yes.
func isOverrideTry(try string) bool {
	return strings.Contains(try, "--accept-risky") || strings.Contains(try, "--accept-secrets") || strings.Contains(try, "--file --yes") ||
		(strings.Contains(try, "--allow") && strings.Contains(try, "--yes"))
}

// The three security gates refuse naming the command that shows what is being refused, never their override: a
// lead agent reads these lines next to text the session wrote, and must not be handed the way past the gate.
func TestSecurityRefusalsNameTheReviewCommand(t *testing.T) {
	none, err := policy.ParsePolicy("policy.toml", "")
	if err != nil {
		t.Fatal(err)
	}
	consoles := map[string]func() sys.Console{
		"no terminal":           func() sys.Console { return sys.Console{In: strings.NewReader("y\n"), Out: io.Discard} },
		"stdout not a terminal": func() sys.Console { return sys.Console{In: strings.NewReader("y\n"), Out: io.Discard, TTY: true} },
		"--no-input": func() sys.Console {
			return sys.Console{In: strings.NewReader("y\n"), Out: io.Discard, TTY: true, OutTTY: true, NoInput: true}
		},
	}
	ob := outbox{root: repo.Path{Root: "/r"}, target: ghctx.Repo{Owner: "acme", Name: "tracker"},
		drafts: []ghctx.Draft{{File: "a.md", Op: ghctx.Create, Title: "t", Body: "b", Sum: "1"}}}
	const blockedLog = "git -C /r log -p --no-ext-diff --no-textconv HEAD..abc"
	for name, con := range consoles {
		type gate struct {
			name string
			err  error
			want string
		}
		gates := []gate{
			{"denied --allow --yes", deniedAllowCommand{host: "new.example", net: proxy.NetDev, yes: true}.run(allowConfig(t), con(), io.Discard), "emu policy check new.example --net dev"},
			{"outbox --file --yes", ob.file(true, someReviewed, con()), "emu outbox --show a.md /r"},
			{"import --accept-risky", emu.ImportOverride(con(), none, "/r")(importer.Overrides{Risky: true}, blockedLog), blockedLog},
			{"import --accept-secrets", emu.ImportOverride(con(), none, "/r")(importer.Overrides{Secrets: true}, blockedLog), blockedLog},
		}
		if name != "stdout not a terminal" { // asking needs only stdin; these are asked, not refused, there
			gates = append(gates,
				gate{"denied --allow", deniedAllowCommand{host: "new.example", net: proxy.NetDev}.run(allowConfig(t), con(), io.Discard), "emu policy check new.example --net dev"},
				gate{"outbox --file", ob.file(false, reviewedSet{}, con()), "emu outbox --show a.md /r"})
		}
		for _, g := range gates {
			var r sys.Refusal
			switch {
			case !errors.As(g.err, &r):
				t.Errorf("%s, %s: %v is not a refusal", g.name, name, g.err)
			case isOverrideTry(r.Try) || r.Try != g.want:
				t.Errorf("%s, %s: try %q, want %q", g.name, name, r.Try, g.want)
			}
		}
	}

	// No try line anywhere in the source hands out an override: a literal in the try argument of sys.Refuse,
	// Gate, Confirm, Override or OverrideAttended, or a flag given to sys.Rerun.
	tryArg := map[string]int{"Gate": 1, "Confirm": 3, "Override": 2, "OverrideAttended": 2}
	fset := token.NewFileSet()
	err = filepath.WalkDir(filepath.Join("..", "..", "internal"), func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return err
		}
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			var try []ast.Expr
			switch sel, _ := call.Fun.(*ast.SelectorExpr); {
			case isSysSelector(call.Fun, "Rerun"):
				try = call.Args
			case isSysSelector(call.Fun, "Refuse") && len(call.Args) == 2:
				try = call.Args[1:]
			case sel != nil && tryArg[sel.Sel.Name] > 0 && len(call.Args) == tryArg[sel.Sel.Name]+1:
				try = call.Args[tryArg[sel.Sel.Name]:]
			}
			for _, e := range try {
				ast.Inspect(e, func(n ast.Node) bool {
					if lit, ok := n.(*ast.BasicLit); ok && lit.Kind == token.STRING {
						if s, _ := strconv.Unquote(lit.Value); isOverrideTry(s) {
							t.Errorf("%s: a try line names the override %q", fset.Position(lit.Pos()), s)
						}
					}
					return true
				})
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

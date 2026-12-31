package testinstance

import (
	"fmt"
	"go/ast"
	"go/build/constraint"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"testing"
)

const repoRoot = "../.."

// macOnlyPackage has integration tests that boot VMs, which only the macOS recipe runs (DECISIONS D-512).
const macOnlyPackage = "internal/driver/vm"

// process is one `go test` the Linux recipe starts: a part and the packages it is given.
type process struct {
	part     string
	shard    string // set by CI's matrix, never by the recipe
	packages []string
}

// linuxRecipe is the body of the justfile's Linux `integration` recipe.
func linuxRecipe(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(repoRoot, "justfile"))
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?m)^\[linux\]\nintegration:.*\n((?:    .*\n|\n)+)`).FindStringSubmatch(string(b))
	if m == nil {
		t.Fatal("the justfile has no Linux integration recipe")
	}
	return m[1]
}

// recipeProcesses are the processes the recipe's `start` lines start.
func recipeProcesses(recipe string) []process {
	var ps []process
	for _, m := range regexp.MustCompile(`(?m)^ +start (\w+)((?: \./\S+)+)$`).FindAllStringSubmatch(recipe, -1) {
		p := process{part: m[1]}
		for _, f := range strings.Fields(m[2]) {
			p.packages = append(p.packages, strings.TrimPrefix(f, "./"))
		}
		ps = append(ps, p)
	}
	return ps
}

// taggedTests are "package.Test" for every test of the repo that Linux builds only with the integration tag. It reads
// the build constraints itself, so a test integrationTests overlooks is found here.
func taggedTests(t *testing.T) []string {
	t.Helper()
	var tests []string
	err := filepath.WalkDir(repoRoot, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if n := d.Name(); path != repoRoot && (strings.HasPrefix(n, ".") || n == "testdata" || n == "bin") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, "_test.go") {
			return nil
		}
		f, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ParseComments|parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		pkg, err := filepath.Rel(repoRoot, filepath.Dir(path))
		if err != nil {
			return err
		}
		pkg = filepath.ToSlash(pkg)
		if pkg == macOnlyPackage || !needsIntegrationTag(t, f) {
			return nil
		}
		for _, d := range f.Decls {
			if fn, ok := d.(*ast.FuncDecl); ok && fn.Recv == nil && strings.HasPrefix(fn.Name.Name, "Test") && fn.Name.Name != "TestMain" {
				tests = append(tests, pkg+"."+fn.Name.Name)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return tests
}

func needsIntegrationTag(t *testing.T, f *ast.File) bool {
	t.Helper()
	for _, g := range f.Comments {
		for _, c := range g.List {
			if c.Pos() >= f.Package || !constraint.IsGoBuild(c.Text) {
				continue
			}
			x, err := constraint.Parse(c.Text)
			if err != nil {
				t.Fatal(err)
			}
			linux := func(tag string) bool { return slices.Contains([]string{"linux", "unix", "amd64", "gc", "cgo"}, tag) }
			return !x.Eval(linux) && x.Eval(func(tag string) bool { return tag == "integration" || linux(tag) })
		}
	}
	return false
}

// runs are the tests each process selects, as its TestMain does (selectTests).
func runs(t *testing.T, ps []process) [][]string {
	t.Helper()
	root, err := filepath.Abs(repoRoot)
	if err != nil {
		t.Fatal(err)
	}
	var out [][]string
	for _, p := range ps {
		var tests []string
		for _, pkg := range p.packages {
			names, err := selectTests(filepath.Join(root, pkg), p.part, p.shard)
			if err != nil {
				t.Errorf("start %s: %v", p.part, err)
			}
			for _, n := range names {
				tests = append(tests, pkg+"."+n)
			}
		}
		out = append(out, tests)
	}
	return out
}

// splitProblems is what is wrong with running want as the processes of runs: each test must be in exactly one, and no
// process may be empty.
func splitProblems(want []string, runs [][]string) []string {
	var problems []string
	if len(want) == 0 || len(runs) == 0 {
		problems = append(problems, fmt.Sprintf("%d tests in %d processes", len(want), len(runs)))
	}
	count := map[string]int{}
	for i, r := range runs {
		if len(r) == 0 {
			problems = append(problems, fmt.Sprintf("process %d runs no test", i+1))
		}
		for _, n := range r {
			count[n]++
		}
	}
	for _, n := range want {
		if count[n] != 1 {
			problems = append(problems, fmt.Sprintf("%s runs in %d processes, want 1", n, count[n]))
		}
	}
	return problems
}

// Every integration test runs in exactly one process of the Linux recipe, both when it splits them into parts and when
// EMU_IT_INSTANCE makes one process run them all.
func TestLinuxRecipeRunsEveryTestOnce(t *testing.T) {
	recipe := linuxRecipe(t)
	want := taggedTests(t)
	var whole, split []process
	for _, p := range recipeProcesses(recipe) {
		if p.part == partAll {
			whole = append(whole, p)
		} else {
			split = append(split, p)
		}
	}
	for name, ps := range map[string][]process{"whole": whole, "split": split} {
		for _, problem := range splitProblems(want, runs(t, ps)) {
			t.Errorf("%s run: %s", name, problem)
		}
	}
	// A flag that selects tests would take some out after the split was made.
	if m := regexp.MustCompile(`(^|\s)-(test\.)?(run|skip|short)\b`).FindString(recipe); m != "" {
		t.Errorf("the recipe passes%s to go test, which this check does not see", m)
	}
}

func TestSplitProblems(t *testing.T) {
	want := []string{"p.TestA", "p.TestB"}
	for _, tc := range []struct {
		name string
		want []string
		runs [][]string
		bad  string // part of the one problem; "" for none
	}{
		{"each once", want, [][]string{{"p.TestA"}, {"p.TestB"}}, ""},
		{"a gap", want, [][]string{{"p.TestA"}}, "p.TestB runs in 0"},
		{"an overlap", want, [][]string{{"p.TestA", "p.TestB"}, {"p.TestB"}}, "p.TestB runs in 2"},
		{"an empty process", want, [][]string{{"p.TestA", "p.TestB"}, nil}, "process 2 runs no test"},
		{"no tests", nil, [][]string{{"p.TestA"}}, "0 tests"},
		{"no processes", nil, nil, "0 processes"},
	} {
		got := splitProblems(tc.want, tc.runs)
		if tc.bad == "" && len(got) == 0 || tc.bad != "" && len(got) == 1 && strings.Contains(got[0], tc.bad) {
			continue
		}
		t.Errorf("%s: %q, want %q", tc.name, got, tc.bad)
	}
}

// A unit test may start its test binary again. With EMU_IT_INSTANCE exported in full, that child must find a whole
// instance too, not the name without its settings, which panics.
func TestUseDefaultLeavesAWholeInstance(t *testing.T) {
	for _, k := range instanceEnv {
		t.Setenv(k, "x") // restored when the test ends
	}
	t.Setenv(PartEnv, "")
	UseDefault()
	if name, s := instance(os.Getenv); name != "it" || !maps.Equal(s, Instances["it"]) {
		t.Errorf("a child process is instance %q with %v, want it", name, s)
	}
}

func TestSelectTestsRefusesAnUnknownPart(t *testing.T) {
	if _, err := selectTests(filepath.Join(repoRoot, splitPackage), "kyes", ""); err == nil || !strings.Contains(err.Error(), PartEnv) {
		t.Errorf("err = %v, want one naming %s", err, PartEnv)
	}
}

// The run has passed only once each part has; a part run alone never stands for it.
func TestPartPassed(t *testing.T) {
	dir := t.TempDir()
	for _, tc := range []struct {
		part, dir string
		want      bool
	}{{"", "", true}, {partAll, dir, true}, {partKeys, "", false}, {partKeys, dir, false}, {partKeys, dir, false}, {partRest, dir, true}} {
		if got, err := partPassed(tc.part, "", tc.dir); err != nil || got != tc.want {
			t.Errorf("partPassed(%q, %q) = %v, %v; want %v", tc.part, tc.dir, got, err, tc.want)
		}
	}
}

// One that wants the disk alone waits for those sharing it, and keeps new ones out while it waits.
func TestLockDiskTurn(t *testing.T) {
	path := filepath.Join(t.TempDir(), "disk")
	lock := func(how int) *os.File {
		t.Helper()
		f, err := lockDisk(path, how)
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	first, second := lock(syscall.LOCK_SH), lock(syscall.LOCK_SH) // two share it
	type result struct {
		f   *os.File
		err error
	}
	alone := make(chan result, 1)
	go func() {
		f, err := lockDisk(path, syscall.LOCK_EX)
		alone <- result{f, err}
	}()
	// The turn is taken once the goroutine waits for the lock.
	for {
		f, err := openLocked(path+".turn", syscall.LOCK_EX|syscall.LOCK_NB)
		if err != nil {
			break
		}
		_ = f.Close()
	}
	_ = first.Close()
	select {
	case r := <-alone:
		t.Fatalf("held alone while another shares it: %+v", r)
	default:
	}
	_ = second.Close()
	r := <-alone
	if r.err != nil {
		t.Fatal(r.err)
	}
	if f, err := openLocked(path+".lock", syscall.LOCK_SH|syscall.LOCK_NB); err == nil {
		_ = f.Close()
		t.Error("shared while another holds it alone")
	}
	_ = r.f.Close()
	_ = lock(syscall.LOCK_SH).Close()
}

// Two instances' host states share no slot directory, and both see the host's agent CLI overrides, which removing an
// instance's state leaves alone.
func TestOwnHostState(t *testing.T) {
	host := t.TempDir()
	t.Setenv("EMU_HOST_STATE", host)
	override := filepath.Join(host, "clipin", "state.json")
	if err := os.MkdirAll(filepath.Dir(override), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(override, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	a, b := t.TempDir(), t.TempDir()
	for _, dir := range []string{a, b} {
		own, err := ownHostState(dir)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(own, dir) {
			t.Errorf("host state %s is not in %s", own, dir)
		}
		if text, err := os.ReadFile(filepath.Join(own, "clipin", "state.json")); err != nil || string(text) != "{}" {
			t.Errorf("the overrides read as %q, %v", text, err)
		}
	}
	if err := os.RemoveAll(a); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(override); err != nil {
		t.Errorf("removing an instance's state removed the host's overrides: %v", err)
	}
}

// CI runs the parts on runners of their own, some in shards, so the entries of the workflow's matrix must run every test
// exactly once between them: one they leave out would run nowhere and still pass.
func TestWorkflowRunsEveryTestOnce(t *testing.T) {
	b, err := os.ReadFile(filepath.Join(repoRoot, ".github/workflows/linux.yml"))
	if err != nil {
		t.Fatal(err)
	}
	recipe := map[string]process{}
	for _, p := range recipeProcesses(linuxRecipe(t)) {
		recipe[p.part] = p
	}
	var ps []process
	for _, m := range regexp.MustCompile(`(?m)^ {10}- part: (\w+)\n(?: {12}shard: (\S+)\n)?`).FindAllStringSubmatch(string(b), -1) {
		p, ok := recipe[m[1]]
		if !ok {
			t.Fatalf("linux.yml runs part %q, which the recipe does not start", m[1])
		}
		p.shard = m[2]
		ps = append(ps, p)
	}
	for _, problem := range splitProblems(taggedTests(t), runs(t, ps)) {
		t.Errorf("linux.yml: %s", problem)
	}
}

func TestSelectTestsRefusesABadShard(t *testing.T) {
	for _, shard := range []string{"2", "0/2", "3/2", "a/2", "1/0"} {
		if _, err := selectTests(filepath.Join(repoRoot, splitPackage), partRest, shard); err == nil || !strings.Contains(err.Error(), ShardEnv) {
			t.Errorf("%q: err = %v, want one naming %s", shard, err, ShardEnv)
		}
	}
}

// A shard has run only some of its part, so it never stands for the run having passed.
func TestShardNeverPasses(t *testing.T) {
	dir := t.TempDir()
	for _, part := range []string{partKeys, partRest, partAll} {
		if got, err := partPassed(part, "1/2", dir); err != nil || got {
			t.Errorf("partPassed(%q) of a shard = %v, %v; want false", part, got, err)
		}
	}
}

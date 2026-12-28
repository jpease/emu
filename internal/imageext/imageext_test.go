package imageext

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/sys"
)

func TestParseName(t *testing.T) {
	for _, ok := range []string{"web-test", "audio-rust", "a", "x1", "shell-prompt-2"} {
		if n, err := ParseName(ok); err != nil || string(n) != ok {
			t.Errorf("ParseName(%q) = %q, %v", ok, n, err)
		}
	}
	// Each would make emu-<name> an invalid or different Docker repository name, or reach outside images/.
	for _, bad := range []string{"", "Web", "-a", "a-", "a--b", "a_b", "a.b", "a/b", "../x", "a b", strings.Repeat("a", 41)} {
		if _, err := ParseName(bad); err == nil {
			t.Errorf("ParseName(%q) accepted", bad)
		}
	}
	// emu-keyproxy is the key forwarder image emu builds for itself; `emu build` deletes its other tags.
	if _, err := ParseName("keyproxy"); err == nil {
		t.Error("ParseName(keyproxy) accepted")
	}
	if got := Name("web-test").Tag(); got != "emu-web-test:latest" {
		t.Errorf("Tag = %q", got)
	}
	if got := Name("web-test").StagingTag(); got != "emu-web-test:building" {
		t.Errorf("StagingTag = %q", got)
	}
}

func TestParsePins(t *testing.T) {
	pins, err := ParsePins("p", "# header\n\nJUST_VERSION=1.59.0\nSUM_AMD64=abc123  # trailing comment\nIMG=golang:1.27@sha256:00\n")
	want := []Pin{{"JUST_VERSION", "1.59.0"}, {"SUM_AMD64", "abc123"}, {"IMG", "golang:1.27@sha256:00"}}
	if err != nil || !slices.Equal(pins, want) {
		t.Fatalf("ParsePins = %v, %v; want %v", pins, err, want)
	}
	for _, bad := range []string{
		"lower=1", "X=", "X", "X=a b", `X="1"`, "X=1 extra", "BASE=emu:latest", "TARGETARCH=amd64", "X=1\nX=2",
	} {
		if _, err := ParsePins("p", bad); err == nil {
			t.Errorf("ParsePins(%q) accepted", bad)
		}
	}
}

const digest = "sha256:0395f3c3e99a7c16128010a72f0225af6a04a64d0c504b2209c115c65f7cbb3a"

func TestCheckDockerfileAccepts(t *testing.T) {
	for _, tc := range []struct {
		name, text string
		pins       []Pin
	}{
		{"minimal", "ARG BASE\nFROM ${BASE}\nRUN true\n", nil},
		{"$BASE", "# c\nARG BASE\nfrom $BASE\n", nil},
		{"pinned stage via ARG default, redeclared in the stage",
			"ARG BASE\nARG GO_IMAGE=golang@" + digest + "\nFROM ${GO_IMAGE} AS go\nARG GO_IMAGE\nRUN true\nFROM ${BASE}\nCOPY --from=go /x /x\n", nil},
		{"pinned stage via pin", "ARG BASE\nARG IMG\nFROM ${IMG} AS b\nFROM ${BASE}\n", []Pin{{"IMG", "x@" + digest}}},
		{"stage from an earlier stage", "ARG BASE\nFROM ${BASE} AS one\nFROM one AS two\nFROM ${BASE}\n", nil},
		{"pins declared in the stage, continuation with a comment line",
			"ARG BASE\nFROM ${BASE}\nARG V\nARG TARGETARCH\nRUN echo $V \\\n# note\n  && true\n", []Pin{{"V", "1"}}},
		// The heredoc body holds lines that would be refused as instructions.
		{"COPY --from a pinned image and RUN --mount from a stage",
			"ARG BASE\nFROM ${BASE} AS one\nFROM ${BASE}\nCOPY --from=x@" + digest + " /a /a\nCOPY --from=0 /b /b\nRUN --mount=type=bind,from=one,target=/m true\n", nil},
		{"later syntax comment is an ordinary comment", "ARG BASE\nFROM ${BASE}\n# syntax=x\n", nil},
		{"heredoc", "ARG BASE\nFROM ${BASE}\nRUN <<EOF\nFROM ubuntu\nENTRYPOINT x\nEOF\nRUN cat <<<\"x\"\n", nil},
		// None of these opens a heredoc for BuildKit: << is inside a word or quotes, or escaped.
		{"shell left shift", "ARG BASE\nFROM ${BASE}\nRUN n=4; echo $((1<<n))\n", nil},
		{"quoted heredoc opener", "ARG BASE\nFROM ${BASE}\nRUN echo '<<EOF' \"a <<EOF\" \\<<EOF\n", nil},
		{"an unclosed quote opens none", "ARG BASE\nFROM ${BASE}\nRUN echo <<EOF it's\n", nil},
		{"heredoc names and forms", "ARG BASE\nFROM ${BASE}\nRUN cat << END-OF 3<<-\"E F\"\nFROM x\nEND-OF\n\tENTRYPOINT x\nE F\n", nil},
	} {
		if err := CheckDockerfile("Dockerfile", tc.text, tc.pins); err != nil {
			t.Errorf("%s: %v", tc.name, err)
		}
	}
}

func TestCheckDockerfileRefuses(t *testing.T) {
	for _, tc := range []struct {
		name, text string
		pins       []Pin
		want       string
	}{
		{"no FROM", "ARG BASE\n", nil, "no FROM"},
		{"no ARG BASE", "FROM ${BASE}\n", nil, "declare ARG BASE"},
		{"BASE default", "ARG BASE=ubuntu\nFROM ${BASE}\n", nil, "takes no default"},
		{"RUN before FROM", "ARG BASE\nRUN x\nFROM ${BASE}\n", nil, "only ARG may come first"},
		{"final stage not the base", "ARG BASE\nFROM ${BASE} AS b\nFROM debian@" + digest + "\n", nil, "final stage must be FROM ${BASE}"},
		{"final stage with --platform", "ARG BASE\nFROM --platform=linux/amd64 ${BASE}\n", nil, "final stage must be FROM ${BASE}"},
		{"unpinned stage", "ARG BASE\nFROM golang:1.27 AS go\nFROM ${BASE}\n", nil, "pin the image by digest"},
		{"stage ARG without a pinned value", "ARG BASE\nARG IMG=golang:1.27\nFROM ${IMG} AS go\nFROM ${BASE}\n", nil, "pin the image by digest"},
		{"ENTRYPOINT in the final stage", "ARG BASE\nFROM ${BASE}\nENTRYPOINT [\"x\"]\n", nil, "ENTRYPOINT"},
		{"unterminated heredoc hides later instructions", "ARG BASE\nFROM ${BASE}\nRUN cat <<FILE\nENTRYPOINT [\"x\"]\n", nil, "no terminator"},
		{"syntax directive", "# syntax=docker/dockerfile:1\nARG BASE\nFROM ${BASE}\n", nil, "syntax parser directive"},
		{"escape directive", "# escape=`\nARG BASE\nFROM ${BASE}\n", nil, "escape parser directive"},
		{"COPY --from an unpinned image", "ARG BASE\nFROM ${BASE}\nCOPY --from=busybox:latest /bin/x /x\n", nil, "--from=busybox:latest"},
		{"COPY --from an unknown stage index", "ARG BASE\nFROM ${BASE}\nCOPY --from=1 /x /x\n", nil, "--from=1"},
		{"RUN --mount from an unpinned image", "ARG BASE\nFROM ${BASE}\nRUN --mount=type=bind,from=busybox,target=/m true\n", nil, "--from=busybox"},
		{"pin no ARG reads", "ARG BASE\nFROM ${BASE}\n", []Pin{{"V", "1"}}, "pin V is not declared"},
		{"ARG without default or pin", "ARG BASE\nFROM ${BASE}\nARG V_SHA256\n", nil, "ARG V_SHA256 has no default and no pin"},
	} {
		err := CheckDockerfile("Dockerfile", tc.text, tc.pins)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v; want an error containing %q", tc.name, err, tc.want)
		}
	}
}

// The shipped templates are what an owner copies and builds; each must pass the checks emu build makes.
func TestShippedTemplatesLoad(t *testing.T) {
	root := filepath.Join("..", "..")
	templates := TemplatesDir(root)
	entries, err := os.ReadDir(templates)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		names = append(names, e.Name())
		cfg := t.TempDir()
		dst := Dir(cfg, Name(e.Name()))
		if err := os.CopyFS(dst, os.DirFS(filepath.Join(templates, e.Name()))); err != nil {
			t.Fatal(err)
		}
		ext, err := Load(cfg, Name(e.Name()), templates)
		if err != nil {
			t.Errorf("template %s: %v", e.Name(), err)
			continue
		}
		args := ext.BuildArgs("emu:latest", "sha256:b")
		if !slices.Contains(args, "emu-"+e.Name()+":building") {
			t.Errorf("template %s: build args %q lack the tag", e.Name(), args)
		}
	}
	if want := []string{"audio-rust", "dotnet", "java", "moon", "neovim-lua", "python-dev", "ruby", "shell-prompt", "web-test"}; !slices.Equal(names, want) {
		t.Errorf("templates %q, want %q", names, want)
	}
}

// A plain emu build rebuilds what Defined lists: each directory under images/, sorted, never a stray file; no images
// directory is no extensions, not an error.
func TestDefined(t *testing.T) {
	cfg := t.TempDir()
	if got, err := Defined(cfg); err != nil || got != nil {
		t.Fatalf("no images dir: %q, %v", got, err)
	}
	for _, d := range []string{"web-test", "audio-rust", "Bad_Name"} {
		if err := os.MkdirAll(filepath.Join(cfg, DirName, d), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(cfg, DirName, "notes.txt"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := Defined(cfg)
	if want := []string{"Bad_Name", "audio-rust", "web-test"}; err != nil || !slices.Equal(got, want) {
		t.Errorf("Defined = %q, %v; want %q", got, err, want)
	}
}

func TestLoadNamesWhatIsMissing(t *testing.T) {
	cfg := t.TempDir()
	templates := filepath.Join(t.TempDir(), "extensions")
	if err := os.MkdirAll(filepath.Join(templates, "web-test"), 0o755); err != nil {
		t.Fatal(err)
	}
	_, err := Load(cfg, "web", templates)
	if err == nil || !strings.Contains(err.Error(), "cp -R") || !strings.Contains(err.Error(), "web-test") {
		t.Errorf("undefined extension: %v; want the templates named with a cp -R hint", err)
	}
	// A requested name that is a template is the one the hint copies, into a parent the hint creates.
	if err := os.MkdirAll(filepath.Join(templates, "a-first"), 0o755); err != nil {
		t.Fatal(err)
	}
	_, err = Load(cfg, "web-test", templates)
	want := "mkdir -p " + sys.ShellQuote(filepath.Dir(Dir(cfg, "web-test"))) + " && cp -R " +
		sys.ShellQuote(filepath.Join(templates, "web-test")) + " "
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("template-named extension: %v; want %q", err, want)
	}
	dir := Dir(cfg, "web")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, DockerfileName), []byte("ARG BASE\nFROM ${BASE}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(cfg, "web", templates); err == nil || !strings.Contains(err.Error(), PinsName) {
		t.Errorf("no pins file: %v; want it named", err)
	}
}

func TestBuildArgs(t *testing.T) {
	t.Setenv("BUILDX_BUILDER", "")
	e := Extension{Name: "web", Dir: "/c/images/web", Def: "sha256:def", Pins: []Pin{{"A", "1"}, {"B_SHA256", "ff"}}}
	want := []string{"build", "--label", "emu=1", "--label", "emu.image=web", "--label", "emu.base=sha256:base", "--label", "emu.def=sha256:def",
		"--label", "emu.pin.A=1", "--label", "emu.pin.B_SHA256=ff",
		"--build-arg", "BASE=emu:latest", "--build-arg", "A=1", "--build-arg", "B_SHA256=ff",
		"-t", "emu-web:building", "/c/images/web"}
	if got := e.BuildArgs("emu:latest", "sha256:base"); !slices.Equal(got, want) {
		t.Errorf("BuildArgs =\n %q\nwant\n %q", got, want)
	}
}

func TestDefDigest(t *testing.T) {
	dir := t.TempDir()
	write := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(DockerfileName, "ARG BASE\nFROM ${BASE}\n")
	write(PinsName, "A=1\n")
	write("ctx.txt", "one")
	d0, err := DefDigest(dir)
	if err != nil {
		t.Fatal(err)
	}
	if d1, _ := DefDigest(dir); d1 != d0 {
		t.Error("digest is not stable")
	}
	for _, f := range []struct{ name, text string }{{DockerfileName, "ARG BASE\nFROM ${BASE}\nRUN true\n"}, {PinsName, "A=2\n"}, {"ctx.txt", "two"}, {"new.txt", "x"}} {
		before, _ := DefDigest(dir)
		write(f.name, f.text)
		if after, _ := DefDigest(dir); after == before {
			t.Errorf("editing %s left the digest unchanged", f.name)
		}
	}
}

func TestJudge(t *testing.T) {
	img := func(label string, layers ...string) *imageInfo {
		i := &imageInfo{ID: "sha256:" + strings.Join(layers, "")}
		i.Config.Labels = map[string]string{LabelImage: label}
		i.RootFS.Layers = layers
		return i
	}
	// ext is an extension image on base: layers appended, labels recording the base's ID and the definition.
	ext := func(label, baseID, def string, layers ...string) *imageInfo {
		i := img(label, layers...)
		i.Config.Labels[LabelBase], i.Config.Labels[LabelDef] = baseID, def
		return i
	}
	base := img("", "l1", "l2")
	for _, tc := range []struct {
		name      string
		def       string
		base, ext *imageInfo
		want      State
	}{
		{"current", "d1", base, ext("web", base.ID, "d1", "l1", "l2", "l3"), Current},
		{"definition not readable", "", base, ext("web", base.ID, "d1", "l1", "l2", "l3"), Current},
		{"missing", "d1", base, nil, Missing},
		{"tagged by hand", "d1", base, img("", "l1", "l2", "l3"), Foreign},
		{"another extension's label", "d1", base, ext("api", base.ID, "d1", "l1", "l2", "l3"), Foreign},
		{"base rebuilt since", "d1", img("", "l1", "l2x"), ext("web", base.ID, "d1", "l1", "l2", "l3"), Stale},
		{"base config-only change: same layers, new ID", "d1", &imageInfo{ID: "sha256:new", RootFS: base.RootFS},
			ext("web", base.ID, "d1", "l1", "l2", "l3"), Stale},
		{"built on a pulled image", "d1", base, ext("web", base.ID, "d1", "p1", "p2", "l3"), Stale},
		{"no base to compare with", "d1", nil, ext("web", "x", "d1", "l1"), Stale},
		{"no base label", "d1", base, img("web", "l1", "l2", "l3"), Stale},
		{"edited definition", "d2", base, ext("web", base.ID, "d1", "l1", "l2", "l3"), Edited},
		{"built before emu.def existed", "d1", base, ext("web", base.ID, "", "l1", "l2", "l3"), Edited},
	} {
		if got := judge("web", tc.def, tc.base, tc.ext); got != tc.want {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
	if Missing.Err("web") == nil || Foreign.Err("web") == nil || Stale.Err("web") != nil || Edited.Err("web") != nil || Current.Err("web") != nil {
		t.Error("only a missing or foreign image refuses a session")
	}
	if Stale.Warning("web", "emu:latest") == "" || Edited.Warning("web", "emu:latest") == "" || Current.Warning("web", "emu:latest") != "" {
		t.Error("only a stale or edited image warns")
	}
	if !strings.Contains(Edited.Short("web"), "edited since build") {
		t.Errorf("Edited.Short = %q", Edited.Short("web"))
	}
}

// FuzzInstructions: the parser never panics, and finds at least the FROM and ENTRYPOINT lines a line-by-line scan
// finds before the first line that could open a heredoc (after it, bodies are skipped by design).
func FuzzInstructions(f *testing.F) {
	for _, seed := range []string{
		"ARG BASE\nFROM ${BASE}\nRUN <<EOF\nFROM x\nEOF\nENTRYPOINT [\"x\"]\n",
		"FROM a \\\n# c\n AS b\nRUN echo \"<<X\"\n", "# syntax=x\nFROM a", "\\", "RUN <<-\"E\"\n\tE", "",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, text string) {
		ins, _ := instructions(text)
		want := 0
		lines := strings.Split(text, "\n")
		for i, l := range lines {
			if strings.Contains(l, "<<") {
				break
			}
			l = strings.TrimSpace(l)
			if i > 0 && strings.HasSuffix(strings.TrimSpace(lines[i-1]), `\`) {
				continue // a continuation line is part of the previous instruction
			}
			if fs := strings.Fields(l); len(fs) > 0 && !strings.HasPrefix(l, "#") && (strings.EqualFold(fs[0], "FROM") || strings.EqualFold(fs[0], "ENTRYPOINT")) {
				want++
			}
		}
		got := 0
		for _, in := range ins {
			if in.cmd == "FROM" || in.cmd == "ENTRYPOINT" {
				got++
			}
		}
		if got < want {
			t.Errorf("found %d FROM/ENTRYPOINT instructions, a line scan finds %d in %q", got, want, text)
		}
	})
}

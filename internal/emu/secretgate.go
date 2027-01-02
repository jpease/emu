package emu

import (
	"fmt"
	"math"
	"path/filepath"
	"strings"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/homeseed"
	"github.com/jpease/emu/internal/importer"
	repopkg "github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
)

// scanFiles is the scan of files a session gets a copy of; tests replace it.
var scanFiles = importer.ScanFiles

// maxFindingLines caps the findings one message lists.
const maxFindingLines = 20

// checkCopies scans what a start copies from the host, once every check by name has passed: a secret in a home_seed,
// siblings or context file refuses the start, and one in an include path is a warning.
func checkCopies(c *config.Config, root repopkg.Path, r resolvedRun) error {
	files := append(r.homeSeed.Sources(), r.siblings.Seed.Sources()...)
	for _, p := range r.context {
		// No size limit: a context path has none, so all of it is copied.
		in, _, err := p.Files(root, math.MaxInt64)
		if err != nil {
			return err
		}
		for _, f := range in {
			files = append(files, homeseed.Source{Label: repopkg.ContextLabel, Path: filepath.Join(root.String(), f), Dest: filepath.ToSlash(f)})
		}
	}
	unscanned, err := refuseSecrets(c, files)
	if err != nil {
		return err
	}
	skipped, err := warnIncludes(c, root, r.include)
	if err != nil {
		return err
	}
	if unscanned || skipped {
		noteUnscanned()
	}
	return nil
}

// noteUnscanned says that the host has no gitleaks.
func noteUnscanned() {
	sys.Note("files copied from the host were not scanned for secrets: gitleaks is not installed")
}

// refuseSecrets is the refusal when gitleaks finds a secret in files, or cannot scan them. skipped: the host has no
// gitleaks.
func refuseSecrets(c *config.Config, files []homeseed.Source) (skipped bool, err error) {
	s := scanSources(c, files)
	switch {
	case s.Failure != "":
		return false, sys.RefuseNoTry("cannot scan the files to copy for secrets: " + sys.SanitizeLine(s.Failure))
	case len(s.Findings) > 0:
		return false, sys.RefuseNoTry("gitleaks found a secret in the files to copy (values not shown)\n" +
			findingLines(s.Findings, func(i int) string { return files[i].Label + " " + files[i].Path }) +
			"\n  fix: remove the secret, or list narrower paths")
	}
	return s.Skipped, nil
}

func scanSources(c *config.Config, files []homeseed.Source) importer.FileScan {
	scan := make([]importer.ScanFile, len(files))
	for i, f := range files {
		scan[i] = importer.ScanFile{Name: f.Dest, Path: f.Path}
	}
	return scanFiles(c, scan)
}

// findingLines lists fs, a line each, with the file as name gives it.
func findingLines(fs []importer.FileFinding, name func(file int) string) string {
	var lines []string
	for i, f := range fs {
		if i == maxFindingLines {
			lines = append(lines, fmt.Sprintf("  and %d more", len(fs)-i))
			break
		}
		lines = append(lines, fmt.Sprintf("  %s:%d  %s", sys.SanitizeLine(name(f.File)), f.Line, sys.SanitizeLine(f.Rule)))
	}
	return strings.Join(lines, "\n")
}

// warnIncludes warns about each include path that carries a deny-listed name, a nested .git or a secret gitleaks finds.
// It only informs: include is the owner's explicit choice. A path that holds more than homeseed.MaxSize is not scanned.
// skipped: the host has no gitleaks.
func warnIncludes(c *config.Config, root repopkg.Path, paths []repopkg.IncludePath) (skipped bool, err error) {
	names := make([]string, len(paths))
	var files []importer.ScanFile
	var of []int // the include path each file belongs to
	for i, p := range paths {
		if names[i], err = repopkg.DeniedContent(root, p); err != nil {
			return false, err
		}
		in, ok, err := p.Files(root, int64(homeseed.MaxSize))
		if err != nil {
			return false, err
		}
		if !ok {
			sys.Note("include %s was not scanned for secrets: it holds more than %s", p, sys.Size(homeseed.MaxSize))
			continue
		}
		for _, f := range in {
			files, of = append(files, importer.ScanFile{Name: filepath.ToSlash(f), Path: filepath.Join(root.String(), f)}), append(of, i)
		}
	}
	s := scanFiles(c, files)
	if s.Failure != "" {
		sys.Warn("cannot scan the include paths for secrets: %s", sys.SanitizeLine(s.Failure))
	}
	found := make([][]importer.FileFinding, len(paths))
	for _, f := range s.Findings {
		found[of[f.File]] = append(found[of[f.File]], f)
	}
	for i, p := range paths {
		what := names[i]
		if len(found[i]) > 0 {
			if what == "" {
				what = "a secret"
			}
			what += "\n  gitleaks found (values not shown):\n" + findingLines(found[i], func(f int) string { return files[f].Name })
		}
		if what != "" {
			sys.Warn("include %s will be copied into the session with %s", p, what)
		}
	}
	return s.Skipped, nil
}

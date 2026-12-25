package emu

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/jpease/emu/internal/imageext"
	"github.com/jpease/emu/internal/sys"
)

// maxPinSource bounds how much of a compose file or lockfile the pin check reads.
const maxPinSource = 16 << 20

// pinSource is one file a repo pins a version in: the regexp's first group is the version.
type pinSource struct {
	file string
	re   *regexp.Regexp
}

// pinCheck pairs an extension pin with where the repo states the same version. The sources are tried in order; the
// first file that exists and matches decides. major compares the major version only.
type pinCheck struct {
	pin     string
	what    string // what the repo's value is, for the warning
	major   bool
	sources []pinSource
}

var pinChecks = []pinCheck{
	{pin: "POSTGRES_MAJOR", what: "the postgres image in the repo's compose file", major: true, sources: []pinSource{
		{"docker-compose.yml", composePostgres}, {"compose.yaml", composePostgres}, {"compose.yml", composePostgres},
	}},
	{pin: "PLAYWRIGHT_VERSION", what: "@playwright/test in the repo's lockfile", sources: []pinSource{
		{"pnpm-lock.yaml", regexp.MustCompile(`@playwright/test@(\d+\.\d+\.\d+[^\s'"():]*)`)},
		{"package-lock.json", regexp.MustCompile(`"node_modules/@playwright/test":\s*\{\s*"version":\s*"([^"]+)"`)},
		{"yarn.lock", regexp.MustCompile(`(?m)^"?@playwright/test@[^\n]*:\n\s+version:? "?([^"\s]+)`)},
	}},
}

var composePostgres = regexp.MustCompile(`(?m)^\s*image:\s*["']?(?:[\w.:/-]*/)?postgres:(\d+)`)

// firstGroup is re's first group in the file at path (read up to maxPinSource bytes); "" when the file is absent or
// does not match.
func firstGroup(path string, re *regexp.Regexp) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer func() { _ = f.Close() }()
	b, err := io.ReadAll(io.LimitReader(f, maxPinSource))
	if err != nil {
		return ""
	}
	if m := re.FindSubmatch(b); m != nil {
		return string(m[1])
	}
	return ""
}

// pinDrift is one warning per pin of the extension n whose built value (pins, from the image's labels) disagrees with
// the repo at root. A pin the image lacks, or a file the repo lacks, is skipped.
func pinDrift(root string, n imageext.Name, pins map[string]string) []string {
	var out []string
	for _, c := range pinChecks {
		built, ok := pins[c.pin]
		if !ok {
			continue
		}
		var want string
		for _, s := range c.sources {
			if want = firstGroup(filepath.Join(root, s.file), s.re); want != "" {
				break
			}
		}
		if want == "" {
			continue
		}
		have := built
		if c.major {
			have = majorOf(built)
		}
		if have != want {
			out = append(out, n.Tag()+" was built with "+c.pin+"="+built+", but "+c.what+" has "+want+
				"\n  fix: set "+c.pin+" in ~/.config/emu/images/"+string(n)+"/pins, then rebuild\n"+sys.TryLine("emu build "+string(n)))
		}
	}
	return out
}

// majorOf is the part of a version before its first dot.
func majorOf(v string) string {
	major, _, _ := strings.Cut(v, ".")
	return major
}

// warnPinDrift prints pinDrift's warnings for the session image n of the repo at root.
func warnPinDrift(ctx context.Context, im imageext.Images, root string, n imageext.Name) {
	for _, w := range pinDrift(root, n, im.BuiltPins(ctx, n)) {
		sys.Note("%s", w)
	}
}

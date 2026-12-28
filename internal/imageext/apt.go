package imageext

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/jpease/emu/internal/docker"
	"github.com/jpease/emu/internal/sys"
)

// An apt extension is the image extension emu generates from a repo's policy key apt (D-740): the base image and the
// Debian packages the key lists. It has no directory. Its name holds a digest of its Dockerfile, so a changed list, or a
// Dockerfile a new emu writes differently, is another image, and an image of that name needs no check against the list.

// aptPrefix starts an apt extension's name; aptDigits hex digits of the digest follow.
const (
	aptPrefix = "apt-"
	aptDigits = 12
)

var (
	aptName = regexp.MustCompile(fmt.Sprintf(`^%s[0-9a-f]{%d}$`, aptPrefix, aptDigits))
	// aptPackage is a binary package name (Debian Policy 5.6.7). A trailing dash is left out: apt-get reads "NAME-" as an
	// order to remove NAME.
	aptPackage = regexp.MustCompile(`^[a-z0-9][a-z0-9+.-]{0,126}[a-z0-9+.]$`)
)

// AptPackages checks names as Debian package names and returns them sorted, each once.
func AptPackages(names []string) ([]string, error) {
	for _, n := range names {
		if !aptPackage.MatchString(n) {
			return nil, fmt.Errorf("%q is not a Debian package name: lower-case letters, digits, +, - and ., two or more, "+
				"with no version or architecture", n)
		}
	}
	return slices.Compact(slices.Sorted(slices.Values(names))), nil
}

// Apt is the extension that installs packages (AptPackages) on the base image. They are unpinned, like the base image's
// own. Pattern-Only stops apt-get from reading a name it does not know as a regular expression.
func Apt(packages []string) Extension {
	df := `ARG BASE
FROM ${BASE}
USER root
RUN set -eu; \
    apt-get update; \
    apt-get install -y --no-install-recommends -o APT::Cmd::Pattern-Only=true -- ` + strings.Join(packages, " ") + `; \
    rm -rf /var/lib/apt/lists/*
USER agent
`
	sum := sha256.Sum256([]byte(df))
	digest := hex.EncodeToString(sum[:])
	return Extension{Name: Name(aptPrefix + digest[:aptDigits]), Dockerfile: df, Def: "sha256:" + digest}
}

// IsApt reports whether n is an apt extension's name.
func (n Name) IsApt() bool { return aptName.MatchString(string(n)) }

// StaleApt picks from tags the images of apt extensions that defined does not name: those of lists no repo has now.
func StaleApt(tags, defined []string) []string {
	var out []string
	for _, tag := range tags {
		rest, ours := strings.CutPrefix(tag, repoPrefix())
		name, latest := strings.CutSuffix(rest, ":latest")
		if ours && latest && Name(name).IsApt() && !slices.Contains(defined, name) {
			out = append(out, tag)
		}
	}
	return out
}

// PruneApt removes the StaleApt images from the host's Docker. One a container still uses stays, with a note.
func PruneApt(defined []string) error {
	out, err := docker.Docker("image", "ls", "--filter", "label=emu=1", "--filter", "reference="+repoPrefix()+aptPrefix+"*",
		"--format", "{{.Repository}}:{{.Tag}}").Output()
	if err != nil {
		return err
	}
	for _, ref := range StaleApt(strings.Fields(string(out)), defined) {
		if msg, err := docker.Docker("image", "rm", ref).CombinedOutput(); err != nil {
			sys.Note("kept %s: %s", ref, strings.TrimSpace(string(msg)))
		}
	}
	return nil
}

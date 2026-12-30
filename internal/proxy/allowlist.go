package proxy

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/jpease/emu/internal/goproxy"
)

// Host is an exact DNS name for the egress allowlist. It is only constructed by parseHost, so holding one
// means it has no wildcard, scheme, port or path, and is not an IP literal.
type Host string

// ParseHost validates one host the way an allowlist line is: exact hostname, lower-cased.
func ParseHost(s string) (Host, error) { return parseHost(s) }

// parseHost applies the rules in the header of proxy/allow-*.txt: exact hostnames only. The proxy matches by
// name (dstdomain -n), so IP literals could never match and are refused here instead of silently ignored.
func parseHost(s string) (Host, error) {
	switch {
	case strings.ContainsAny(s, " \t"):
		return "", errors.New("whitespace in host")
	case strings.Contains(s, "*"):
		return "", errors.New("wildcards are not allowed; list exact hosts")
	case strings.Contains(s, "://"):
		return "", errors.New("scheme not allowed; give the bare hostname")
	case strings.ContainsAny(s, "/?@"):
		return "", errors.New("path, query or user info not allowed; give the bare hostname")
	case strings.Contains(s, ":"):
		return "", errors.New("ports and IPv6 literals are not allowed (CONNECT is port 443 only)")
	case strings.HasPrefix(s, "."):
		return "", errors.New("leading dot (subdomain match) not allowed; list exact hosts")
	}
	h := strings.ToLower(s)
	labels := strings.Split(h, ".")
	if len(labels) < 2 {
		return "", errors.New("need a fully qualified name")
	}
	for _, l := range labels {
		if !validLabel(l) {
			return "", fmt.Errorf("invalid DNS label %q", l)
		}
	}
	if last := labels[len(labels)-1]; last[0] < 'a' || last[0] > 'z' {
		return "", errors.New("IP literals and numeric names are not allowed")
	}
	if len(h) > 253 {
		return "", errors.New("name longer than 253 characters")
	}
	return Host(h), nil
}

func validLabel(l string) bool {
	if l == "" || len(l) > 63 || l[0] == '-' || l[len(l)-1] == '-' {
		return false
	}
	for _, r := range l {
		letter, digit := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z', r >= '0' && r <= '9'
		if !letter && !digit && r != '-' {
			return false
		}
	}
	return true
}

// ParseHosts reads a user allowlist: one host per line, `#` starts a comment, blank lines are ignored. Every
// bad line is reported as "name:line: reason".
func ParseHosts(name, text string) ([]Host, error) {
	var hosts []Host
	var errs []error
	for i, line := range strings.Split(text, "\n") {
		line, _, _ = strings.Cut(line, "#")
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		h, err := parseHost(line)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s:%d: %q: %w", name, i+1, line, err))
			continue
		}
		hosts = append(hosts, h)
	}
	return hosts, errors.Join(errs...)
}

// baseEntries is the set of dstdomain entries of an allowlist file.
func baseEntries(base string) map[string]bool {
	set := map[string]bool{}
	for _, line := range strings.Split(base, "\n") {
		line, _, _ = strings.Cut(line, "#")
		if line = strings.TrimSpace(line); line != "" {
			set[strings.ToLower(line)] = true
		}
	}
	return set
}

// covered reports whether set already allows h: exactly, or through a ".parent" entry. Squid warns about and
// drops entries that a broader one covers.
func covered(set map[string]bool, h Host) bool { return coveringEntry(set, h) != "" }

// coveringEntry is the entry of set that allows h (h itself, or the ".parent" entry), or "".
func coveringEntry(set map[string]bool, h Host) string {
	if set[string(h)] {
		return string(h)
	}
	for i := 0; i < len(h); i++ {
		if h[i] == '.' && set[string(h[i:])] {
			return string(h[i:])
		}
	}
	return ""
}

// mergeAllowlist is the base allowlist file followed by the extra hosts it does not already allow, each once.
func mergeAllowlist(base string, extras []Host) string {
	set := baseEntries(base)
	var add []string
	for _, h := range extras {
		if !covered(set, h) {
			set[string(h)] = true
			add = append(add, string(h))
		}
	}
	if len(add) == 0 {
		return base
	}
	if !strings.HasSuffix(base, "\n") {
		base += "\n"
	}
	return base + "\n" + extrasHeader + strings.Join(add, "\n") + "\n"
}

// extrasHeader introduces the policy's extra hosts in a rendered allowlist.
const extrasHeader = "# Added from allow_dev / allow_llm in the user's policy.toml.\n"

// registryHosts are the hosts D-117 took off the dev list, and those of Hex (D-714), Maven Central, the Gradle plugin
// portal, RubyGems and NuGet (D-741) that take uploads: the read-only registry proxy serves their packages, so a session
// installs from them without being able to publish there. upload.pypi.org is where PyPI takes uploads; test.pypi.org is
// a second index that takes its own.
var registryHosts = []Host{"registry.npmjs.org", "registry.yarnpkg.com", "pypi.org", "files.pythonhosted.org",
	"upload.pypi.org", "test.pypi.org",
	"crates.io", "index.crates.io", "static.crates.io", "hex.pm", "central.sonatype.com",
	"ossrh-staging-api.central.sonatype.com", goproxy.GradlePluginsHost, goproxy.RubyGemsHost, "www.nuget.org"}

// imageHosts are the hosts of the image registries emu's read-only image route serves, Docker Hub and ghcr.io (D-430,
// D-746), so a Docker engine pulls from them without being able to push there.
var imageHosts = []Host{goproxy.ImageHost, goproxy.ImageTokenHost, goproxy.ImageCDNHost, goproxy.ImageCloudFrontHost,
	goproxy.ImageR2Host, goproxy.GHCRHost, goproxy.GHCRBlobHost}

// RegistryHost reports whether h is one of the registry hosts D-117 keeps off every session's list, or one of the
// image registries' hosts the image route serves (D-430). A repo table may not list one (D-182): a session that reached
// it directly could publish or push to it.
func RegistryHost(h Host) bool {
	return slices.Contains(registryHosts, h) || slices.Contains(imageHosts, h)
}

// RegistryHostError is why a repo table may not list registry host h, in words (D-117, D-182, D-430).
func RegistryHostError(h Host) error {
	if slices.Contains(imageHosts, h) {
		return fmt.Errorf("%s is an image registry host; a repo table may not list it\n  pull through emu's read-only image route, with the docker key", h)
	}
	return fmt.Errorf("%s is a registry host; a repo table may not list it\n  sessions install packages through emu's read-only registry proxy", h)
}

// RegistryHostWarning is what listing registry host h in the global allow_dev or allow_llm opens, in words. The owner
// may list one there (D-182).
func RegistryHostWarning(h Host) string {
	if slices.Contains(imageHosts, h) {
		return fmt.Sprintf("%s is an image registry host; a session that reaches it directly can push there with any token it finds\n  the docker key pulls through emu's read-only image route without it", h)
	}
	return fmt.Sprintf("%s is a registry host; a session that reaches it directly can publish there with any token it finds\n  sessions install packages through emu's read-only registry proxy without it", h)
}

// gitHubHosts are GitHub's hosts, which the registry proxy reads for dev sessions (D-710). Unlike a registry host, the
// owner may list one: the tools that connect to it themselves then work, and a session can push there.
var gitHubHosts = []Host{goproxy.GitHubHost, goproxy.GitHubArchiveHost, goproxy.GitHubRawHost, goproxy.GitHubObjectsHost,
	goproxy.GitHubReleaseAssetsHost, goproxy.GitHubMediaHost, goproxy.GitHubCloudHost, goproxy.GitHubCloudS3Host}

// IsGitHub reports whether h is one of GitHub's hosts that dev sessions read through the registry proxy.
func IsGitHub(h Host) bool { return slices.Contains(gitHubHosts, h) }

// GitHubNote is what a person who finds GitHub refused should know.
const GitHubNote = "dev reads GitHub through emu's registry proxy, which forwards no push"

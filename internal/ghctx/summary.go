package ghctx

import (
	"fmt"
	"html"
	"maps"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/jpease/emu/internal/sys"
)

var (
	urlRe     = regexp.MustCompile(`(?i)https?://[^\s)>\]"'<]+`)
	mentionRe = regexp.MustCompile("(?:^|[^\\w`/@])@([A-Za-z0-9][A-Za-z0-9-]*(?:/[A-Za-z0-9_-]+)?)")
	// noSchemeRe is a link target that starts at its host: in a Markdown link, a definition or an href.
	noSchemeRe = regexp.MustCompile(`(?i)(?:\]\(\s*<?|\]:[\s>]*<?|\bhref\s*=\s*["']?)(//[^\s)>\]"'<]+)`)
	// definitionRe is a Markdown definition, [label]: address, also in a quote or a list. The address may be on the next
	// line.
	definitionRe = regexp.MustCompile(`(?m)^[ \t>*+\-\d.)]*\[((?:[^\[\]\\]|\\.)+)\]:[\s>]*(?:<([^>\n]*)>|([^\s<]\S*))`)
	inlineRe     = regexp.MustCompile(`^\(\s*(?:<([^>\n]*)>|([^\s)]*))`)
	imageTagRe   = regexp.MustCompile(`(?i)<(?:img|source)\b(?:"[^"]*"|'[^']*'|[^"'>])*`)
	srcRe        = regexp.MustCompile(`(?i)\b(src|srcset)\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s"'>]+))`)
	srcsetSizeRe = regexp.MustCompile(`^[0-9.]+[wxh]$`)
	escapeRe     = regexp.MustCompile("\\\\([!-/:-@\\[-`{-~])")
)

// summarize lists what a body carries besides visible text, one line each and only when there is something: link
// hosts, images with their hosts (GitHub's image proxy fetches them when the issue is viewed, so a path can carry
// data), @mentions and HTML comments (not rendered on GitHub).
func summarize(body string) string {
	var b strings.Builder
	images := bodyImages(body)
	imgs, imgHosts := map[string]bool{}, map[string]bool{}
	for _, addresses := range images {
		for _, u := range addresses {
			imgs[u] = true
			imgHosts[hostOf(u)] = true
		}
	}
	links := urlRe.FindAllString(body, -1)
	for _, m := range noSchemeRe.FindAllStringSubmatch(body, -1) {
		links = append(links, m[1])
	}
	linkHosts := map[string]bool{}
	for _, u := range links {
		if !imgs[u] {
			linkHosts[hostOf(u)] = true
		}
	}
	mentions := map[string]bool{}
	for _, m := range mentionRe.FindAllStringSubmatch(body, -1) {
		mentions["@"+m[1]] = true
	}
	if len(linkHosts) > 0 {
		fmt.Fprintf(&b, "links:  %s\n", joined(linkHosts))
	}
	if len(images) > 0 {
		fmt.Fprintf(&b, "images: %d (%s)\n", len(images), joined(imgHosts))
	}
	if len(mentions) > 0 {
		fmt.Fprintf(&b, "mentions: %s\n", joined(mentions))
	}
	if n := strings.Count(body, "<!--"); n > 0 {
		fmt.Fprintf(&b, "HTML comments: %d (not rendered on GitHub)\n", n)
	}
	return b.String()
}

// bodyImages is the addresses of each image in body, as written: Markdown images, with the address in place or in a
// definition, and the images of img and source tags. An image has more than one address when a srcset or two
// definitions of its label give them. Text in a code block counts as if it were rendered.
func bodyImages(body string) [][]string {
	images := markdownImages(body)
	for _, tag := range imageTagRe.FindAllString(body, -1) {
		var addresses []string
		for _, m := range srcRe.FindAllStringSubmatch(tag, -1) {
			v := m[2] + m[3] + m[4]
			if strings.EqualFold(m[1], "src") {
				addresses = append(addresses, v)
				continue
			}
			for _, f := range strings.Fields(v) {
				if f = strings.TrimSuffix(f, ","); !srcsetSizeRe.MatchString(f) {
					addresses = append(addresses, f)
				}
			}
		}
		if len(addresses) > 0 {
			images = append(images, addresses)
		}
	}
	return images
}

// markdownImages is the addresses of each Markdown image in body: ![text](address), and ![text][label], ![label][] and
// ![label] with a definition of the label.
func markdownImages(body string) [][]string {
	defined := map[string][]string{}
	for _, m := range definitionRe.FindAllStringSubmatch(body, -1) {
		l := label(m[1])
		defined[l] = append(defined[l], m[2]+m[3])
	}
	closing := closingBrackets(body)
	var images [][]string
	for i := 0; i+1 < len(body); i++ {
		end, ok := closing[i+1]
		if body[i] != '!' || !ok {
			continue
		}
		rest := body[end+1:]
		if m := inlineRe.FindStringSubmatch(rest); m != nil {
			images = append(images, []string{m[1] + m[2]})
			continue
		}
		name := body[i+2 : end]
		if refEnd, ok := closing[end+1]; ok && refEnd > end+2 {
			name = body[end+2 : refEnd]
		}
		if addresses := defined[label(name)]; addresses != nil {
			images = append(images, addresses)
		}
	}
	return images
}

// closingBrackets maps the offset of each [ in s to that of the ] that closes it. An escaped bracket is text.
func closingBrackets(s string) map[int]int {
	closing := map[int]int{}
	var open []int
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case '[':
			open = append(open, i)
		case ']':
			if n := len(open); n > 0 {
				closing[open[n-1]] = i
				open = open[:n-1]
			}
		}
	}
	return closing
}

// label is a definition's label as Markdown compares it: without regard to case and to the amount of white space.
func label(s string) string { return strings.ToLower(strings.Join(strings.Fields(s), " ")) }

// hostOf is the host of an address as a body writes it, with escapes and HTML entities, or "(relative)" for an image
// that names no host.
func hostOf(raw string) string {
	u, err := url.Parse(html.UnescapeString(escapeRe.ReplaceAllString(raw, "$1")))
	if err != nil || u.Host == "" {
		return "(relative)"
	}
	return sys.SanitizeLine(strings.ToLower(u.Host))
}

func joined(set map[string]bool) string {
	return strings.Join(slices.Sorted(maps.Keys(set)), ", ")
}

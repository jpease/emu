package ghctx

import "fmt"

// Exposed reports whether a tracker's visibility, as RepoVisibility reads it, may let strangers write its text.
// Only PRIVATE and INTERNAL are taken as closed: a visibility gh could not state counts as open.
func Exposed(visibility string) bool { return visibility != "PRIVATE" && visibility != "INTERNAL" }

// ExposureLine is the warning for staging the text of repo (visibility vis) into a session on network profile net.
func ExposureLine(repo Repo, vis, net string) string {
	is := "is public"
	if vis != "PUBLIC" {
		is = "has an unreadable visibility, treated as public"
	}
	return fmt.Sprintf("issues_repo %s %s: its text can be written by anyone; this session is on --net %s (use --net llm)", repo, is, net)
}

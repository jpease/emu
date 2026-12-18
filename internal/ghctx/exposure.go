package ghctx

import "fmt"

// Exposed reports whether a tracker's visibility, as RepoVisibility reads it, may let strangers write its text.
// Only PRIVATE and INTERNAL are taken as closed: a visibility gh could not state counts as open.
func Exposed(visibility string) bool { return visibility != "PRIVATE" && visibility != "INTERNAL" }

// ExposureLine is the warning for staging the text of repo (visibility vis) into a session on network profile net. A
// task has no --net flag: its network is the policy's task_net, so task says that key instead.
func ExposureLine(repo Repo, vis, net string, task bool) string {
	is := "is public"
	if vis != "PUBLIC" {
		is = "has an unreadable visibility, treated as public"
	}
	if task {
		return fmt.Sprintf("issues_repo %s %s: its text can be written by anyone; this task is on task_net %q (set task_net = \"llm\")", repo, is, net)
	}
	return fmt.Sprintf("issues_repo %s %s: its text can be written by anyone; this session is on --net %s (use --net llm)", repo, is, net)
}

package emu

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/ghctx"
	"github.com/jpease/emu/internal/keyproxy"
	"github.com/jpease/emu/internal/policy"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/sys"
)

func TestParseRunGitHubContextFlags(t *testing.T) {
	t.Parallel()
	o, err := ParseRun([]string{"--issue", "12", "shell", "--issue", "13", "--pr", "4", "--issues"})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(o.Issues, []int{12, 13}) || !slices.Equal(o.PRs, []int{4}) || !o.IssueList {
		t.Errorf("issues %v prs %v list %v", o.Issues, o.PRs, o.IssueList)
	}
	for _, bad := range []string{"0", "-3", "12abc", "#12", ""} {
		if _, err := ParseRun([]string{"--issue", bad, "shell"}); err == nil {
			t.Errorf("--issue %q accepted", bad)
		}
	}
}

// Nothing is fetched, and no gh runs, unless the run asks for it and the repo's policy names its issues_repo.
func TestStageGitHubContextRefusals(t *testing.T) {
	t.Parallel()
	c := &config.Config{TmpDir: t.TempDir(), ConfigDir: "/cfg"}
	dir, cleanup, err := stageGitHubContext(context.Background(), c, &driver.RunOptions{}, nil, false)
	if err != nil || dir != "" || cleanup == nil {
		t.Errorf("a run without --issue: %q %v", dir, err)
	}
	cleanup()
	if _, _, err := stageGitHubContext(context.Background(), c, &driver.RunOptions{Issues: []int{1}}, nil, false); err == nil ||
		!strings.Contains(err.Error(), `issues_repo = "owner/name"`) {
		t.Errorf("without issues_repo: %v", err)
	}
	// The refusal names the policy file of the configured config dir, quoted in the try line.
	c.ConfigDir = "/my cfg"
	_, _, err = stageGitHubContext(context.Background(), c, &driver.RunOptions{Issues: []int{1}, RepoArg: "/r/app"}, nil, false)
	if err == nil || !strings.Contains(err.Error(), "/my cfg/policy.toml") || !strings.Contains(err.Error(), "try: ${EDITOR:-vi} '/my cfg/policy.toml'") {
		t.Errorf("without issues_repo, config dir elsewhere: %v", err)
	}
}

// fakeGH answers by the first two arguments: a visibility, a token header, and a tracker item. item is gh issue view's
// JSON (a bare issue 1 of acme/tracker when empty) and assoc the REST API's author_association of the issue.
type fakeGH struct {
	visibility string
	scopes     string
	item       string
	assoc      string
	calls      []string
}

// issueItem is gh issue view's JSON for issue 1 of repo, with one comment for each association given.
func issueItem(repo string, commentAssocs ...string) string {
	comments := make([]string, len(commentAssocs))
	for i, a := range commentAssocs {
		comments[i] = `{"author":{"login":"mallory"},"authorAssociation":"` + a + `","body":"c"}`
	}
	return `{"number":1,"title":"t","state":"OPEN","url":"https://github.com/` + repo + `/issues/1","comments":[` + strings.Join(comments, ",") + `]}`
}

func (f *fakeGH) Run(_ context.Context, _ []byte, args ...string) ([]byte, error) {
	f.calls = append(f.calls, strings.Join(args, " "))
	if args[0] == "api" && strings.HasPrefix(args[1], "repos/") {
		return []byte(f.assoc), nil
	}
	switch args[0] + " " + args[1] {
	case "repo view":
		return []byte(`{"visibility":"` + f.visibility + `"}`), nil
	case "api -i":
		return []byte("HTTP/2.0 200 OK\nX-Oauth-Scopes: " + f.scopes + "\n\n{}"), nil
	case "issue view":
		if f.item != "" {
			return []byte(f.item), nil
		}
		return []byte(`{"number":1,"title":"t","state":"OPEN","url":"https://github.com/acme/tracker/issues/1"}`), nil
	}
	return nil, errors.New("unexpected gh call")
}

func (f *fakeGH) fetched() bool {
	for _, c := range f.calls {
		if strings.HasPrefix(c, "issue view") {
			return true
		}
	}
	return false
}

func TestStageGitHubContextWarnsOrRefusesOnPublicTracker(t *testing.T) {
	repo, err := ghctx.ParseRepo("acme/tracker")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name       string
		vis        string
		net        proxy.NetProfile
		yolo       bool
		unattended bool
		allow      bool
		refuse     bool
		warn       bool
		lookup     bool // the run asks gh for the visibility
	}{
		{"llm skips the lookup", "PUBLIC", proxy.NetLLM, true, true, false, false, false, false},
		{"dev manual public warns", "PUBLIC", proxy.NetDev, false, false, false, false, true, true},
		{"dev yolo public refused", "PUBLIC", proxy.NetDev, true, false, false, true, true, true},
		{"dev schedule public refused", "PUBLIC", proxy.NetDev, false, true, false, true, true, true},
		{"dev yolo public opted in warns", "PUBLIC", proxy.NetDev, true, true, true, false, true, true},
		{"dev yolo private silent", "PRIVATE", proxy.NetDev, true, true, false, false, false, true},
		{"dev yolo internal silent", "INTERNAL", proxy.NetDev, true, true, false, false, false, true},
		{"unreadable visibility counts as public", "", proxy.NetDev, true, false, false, true, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := &config.Config{TmpDir: t.TempDir(), ConfigDir: "/cfg"}
			gh := &fakeGH{visibility: tc.vis}
			o := &driver.RunOptions{Issues: []int{1}, IssuesRepo: repo, Net: tc.net, Yolo: tc.yolo, AllowPublicTracker: tc.allow}
			r, w, _ := os.Pipe()
			stderr := os.Stderr
			os.Stderr = w
			dir, cleanup, err := stageGitHubContext(context.Background(), c, o, gh, tc.unattended)
			os.Stderr = stderr
			_ = w.Close()
			buf := make([]byte, 1<<16)
			n, _ := r.Read(buf)
			got := string(buf[:n])
			if err == nil {
				defer cleanup()
			}
			if tc.refuse {
				if err == nil || !strings.Contains(err.Error(), "is public") && !strings.Contains(err.Error(), "treated as public") || dir != "" {
					t.Errorf("want a refusal and nothing staged: dir %q err %v", dir, err)
				}
			} else if err != nil || !gh.fetched() {
				t.Errorf("want the context staged: err %v fetched %v", err, gh.fetched())
			}
			line := "issues_repo acme/tracker is public: anyone can write its text (--net dev; use --net llm)"
			if tc.vis != "PUBLIC" {
				line = "issues_repo acme/tracker has an unreadable visibility, treated as public: anyone can write its text (--net dev; use --net llm)"
			}
			if has := strings.Contains(got, line); has != tc.warn {
				t.Errorf("warning present %v, want %v; stderr %q", has, tc.warn, got)
			}
			if looked := slices.ContainsFunc(gh.calls, func(c string) bool { return strings.HasPrefix(c, "repo view") }); looked != tc.lookup {
				t.Errorf("visibility lookup %v, want %v", looked, tc.lookup)
			}
		})
	}
}

// A request for numbered issues is not refused outright on a public tracker outside --net llm when nothing can ask: emu
// reads who wrote each issue and comment, and stages them only when every part is by an owner, member or collaborator.
// A pull request or the --issues list has no such attribution, so those keep the outright refusal before any fetch, and
// allow_public_tracker still lets anything through.
func TestStageGitHubContextLetsAnOwnersIssuesThroughAPublicTracker(t *testing.T) {
	repo, _ := ghctx.ParseRepo("acme/tracker")
	for _, tc := range []struct {
		name    string
		item    string
		assoc   string
		prs     []int
		list    bool
		allow   bool
		want    string // "" for staged
		fetched bool
	}{
		{"owner's issue and member's comment", issueItem("acme/tracker", "MEMBER", "COLLABORATOR"), "OWNER", nil, false, false, "", true},
		{"a stranger's comment", issueItem("acme/tracker", "MEMBER", "NONE"), "OWNER", nil, false, false, "comment 2 of issue #1 is by an author associated as NONE", true},
		{"a contributor's issue", issueItem("acme/tracker"), "CONTRIBUTOR", nil, false, false, "issue #1 is by an author associated as CONTRIBUTOR", true},
		{"an issue whose association gh did not give", issueItem("acme/tracker"), "", nil, false, false, "issue #1 is by an author associated as unknown", true},
		{"a stranger's comment with the policy opt-in", issueItem("acme/tracker", "NONE"), "OWNER", nil, false, true, "", true},
		{"an owner's issue with a pull request", issueItem("acme/tracker"), "OWNER", []int{2}, false, false, "is public", false},
		{"an owner's issue with the open list", issueItem("acme/tracker"), "OWNER", nil, true, false, "is public", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := &config.Config{TmpDir: t.TempDir(), ConfigDir: "/cfg"}
			gh := &fakeGH{visibility: "PUBLIC", item: tc.item, assoc: tc.assoc}
			o := &driver.RunOptions{Issues: []int{1}, PRs: tc.prs, IssueList: tc.list, IssuesRepo: repo, Net: proxy.NetDev, Yolo: true, AllowPublicTracker: tc.allow}
			r, w, _ := os.Pipe()
			stderr := os.Stderr
			os.Stderr = w
			dir, cleanup, err := stageGitHubContext(context.Background(), c, o, gh, true)
			os.Stderr = stderr
			_ = w.Close()
			_ = r.Close()
			if err == nil {
				defer cleanup()
			}
			if tc.want == "" && (err != nil || dir == "") || tc.want != "" && (err == nil || dir != "" || !strings.Contains(err.Error(), tc.want)) {
				t.Errorf("dir %q err %v; want %q", dir, err, tc.want)
			}
			if tc.want != "" && err != nil && strings.Contains(err.Error(), "mallory") {
				t.Errorf("a stranger's login is in the refusal: %v", err)
			}
			if gh.fetched() != tc.fetched {
				t.Errorf("fetched %v, want %v", gh.fetched(), tc.fetched)
			}
		})
	}
}

// A refusal for the strangers' parts of a task's issues names the policy key that sets its network and, past the first
// few, how many more there were.
func TestRefuseStrangersCapsTheListAndTriesThePolicyKey(t *testing.T) {
	t.Parallel()
	repo, _ := ghctx.ParseRepo("acme/tracker")
	o := &driver.RunOptions{IssuesRepo: repo, Net: proxy.NetDev, RepoArg: "/r/app", Task: true}
	var parts []string
	for i := 1; i <= maxStrangersShown+3; i++ {
		parts = append(parts, fmt.Sprintf("comment %d of issue #1 is by an author associated as NONE", i))
	}
	err := refuseStrangers(o, "LINE", parts)
	rf := sys.RefusalOf(err.Error())
	if !strings.HasPrefix(rf.What, "LINE\n  refused") || !strings.Contains(rf.What, "comment 5 of issue #1") || strings.Contains(rf.What, "comment 6 of issue #1") ||
		!strings.Contains(rf.What, " and 3 more") || !strings.Contains(rf.What, "\n  fix: task_net = \"llm\" in [repo.\"/r/app\"]") || rf.Try != "" {
		t.Errorf("refusal %q, try %q", rf.What, rf.Try)
	}
}

// A task's refusal names the policy key that sets its network on a fix line, being an edit and not a command, since
// --net is not an option of a task; a session's try line still names --net llm.
func TestTrackerRefusalNamesTaskNetForATask(t *testing.T) {
	t.Parallel()
	repo, _ := ghctx.ParseRepo("acme/tracker")
	for _, tc := range []struct {
		name string
		task bool
		want string
		not  string
	}{
		{"task", true, `task_net = "llm" in [repo."/r/app"]`, "emu run --net llm"},
		{"session", false, "emu run --net llm", "task_net"},
	} {
		o := &driver.RunOptions{IssuesRepo: repo, Net: proxy.NetDev, Yolo: true, RepoArg: "/r/app", Task: tc.task}
		_, err := checkTracker(context.Background(), &fakeGH{visibility: "PUBLIC"}, o, true, false)
		if err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), tc.not) {
			t.Errorf("%s: err %v", tc.name, err)
			continue
		}
		rf := sys.RefusalOf(err.Error())
		if warning, _, _ := strings.Cut(rf.What, "\n"); strings.Contains(warning, "--net") == tc.task || (rf.Try == "") != tc.task {
			t.Errorf("%s: the warning names --net for a task or omits it for a session, or the try line is wrong: %v", tc.name, err)
		}
	}
}

// Provider-side web tools and a claude login made in the session reach past --net llm, so on llm the rule applies as on
// dev, and what it prints does not offer --net llm as the way out. code_execution and llm_registry (D-641) leave the
// session exempt.
func TestStageGitHubContextTreatsAWidenedLLMSessionAsDev(t *testing.T) {
	repo, _ := ghctx.ParseRepo("acme/tracker")
	web := []keyproxy.ProviderTool{keyproxy.WebSearch, keyproxy.WebFetch}
	for _, tc := range []struct {
		name   string
		o      driver.RunOptions
		vis    string
		cannot bool   // the run cannot ask
		names  string // what the warning says widens the session; "" for no visibility lookup
		refuse bool
	}{
		{"web tools, unattended", driver.RunOptions{ProviderTools: web}, "PUBLIC", true, "provider_tools web_search web_fetch", true},
		{"one web tool, yolo", driver.RunOptions{ProviderTools: web[1:], Yolo: true}, "PUBLIC", false, "provider_tools web_fetch", true},
		{"web tools, attended", driver.RunOptions{ProviderTools: web}, "PUBLIC", false, "provider_tools web_search web_fetch", false},
		{"web tools, opted in", driver.RunOptions{ProviderTools: web, AllowPublicTracker: true}, "PUBLIC", true, "provider_tools web_search web_fetch", false},
		{"web tools, private tracker", driver.RunOptions{ProviderTools: web}, "PRIVATE", true, "", false},
		{"own login, yolo", driver.RunOptions{OwnLogin: true, Yolo: true}, "PUBLIC", false, "claude_login", true},
		{"claude_login not in effect", driver.RunOptions{ClaudeLogin: true}, "PUBLIC", true, "", false},
		{"code execution alone", driver.RunOptions{ProviderTools: []keyproxy.ProviderTool{keyproxy.CodeExecution}}, "PUBLIC", true, "", false},
		{"llm_registry", driver.RunOptions{LLMRegistry: true}, "PUBLIC", true, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := &config.Config{TmpDir: t.TempDir(), ConfigDir: "/cfg"}
			o := tc.o
			o.Issues, o.IssuesRepo, o.Net = []int{1}, repo, proxy.NetLLM
			gh := &fakeGH{visibility: tc.vis}
			var err error
			out := captureStderr(t, func() {
				var cleanup func()
				if _, cleanup, err = stageGitHubContext(context.Background(), c, &o, gh, tc.cannot); err == nil {
					cleanup()
				}
			})
			if (err != nil) != tc.refuse {
				t.Fatalf("err %v, want a refusal %v", err, tc.refuse)
			}
			if err != nil {
				out += err.Error()
				if !strings.Contains(err.Error(), "allow_public_tracker") {
					t.Errorf("the refusal does not name the key that lifts it: %v", err)
				}
			}
			if warned := strings.Contains(out, "is public"); warned != (tc.names != "") || !strings.Contains(out, tc.names) {
				t.Errorf("want a warning naming %q: %q", tc.names, out)
			}
			if strings.Contains(out, "use --net llm") || strings.Contains(out, "emu run --net llm") {
				t.Errorf("--net llm is offered to a session that has it: %q", out)
			}
		})
	}
}

// On dev a widened session's way out is both: the llm profile and no widening key.
func TestTrackerRefusalOnDevNamesTheWideningKeyToo(t *testing.T) {
	t.Parallel()
	repo, _ := ghctx.ParseRepo("acme/tracker")
	for task, net := range map[bool]string{false: "use --net llm", true: `task_net = "llm"`} {
		o := &driver.RunOptions{IssuesRepo: repo, Net: proxy.NetDev, Task: task, ProviderTools: []keyproxy.ProviderTool{keyproxy.WebFetch}}
		_, err := checkTracker(context.Background(), &fakeGH{visibility: "PUBLIC"}, o, true, false)
		if err == nil || !strings.Contains(err.Error(), net) || !strings.Contains(err.Error(), "remove web_fetch from provider_tools") {
			t.Errorf("task %v: err %v", task, err)
		}
	}
}

// emu run knows that the session uses its own login before it stages the tracker's text.
func TestRunRefusesAPublicTrackerForAnOwnLogin(t *testing.T) {
	r := newTwoWorkspaces(t)
	table := fmt.Sprintf("[repo.%q]\nclaude_login = true\nissues_repo = \"acme/tracker\"\n", r.host)
	bin := t.TempDir()
	if err := errors.Join(os.WriteFile(filepath.Join(r.c.ConfigDir, policy.PolicyFile), []byte(table), 0o600),
		os.WriteFile(filepath.Join(bin, "gh"), []byte("#!/bin/sh\necho '{\"visibility\":\"PUBLIC\"}'\n"), 0o755)); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	o, err := ParseRun([]string{"--net", "llm", "--yolo", "--issues", "claude", r.host})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = RunTrial(context.Background(), r.c, o); err == nil || !strings.Contains(err.Error(), "is public") || !strings.Contains(err.Error(), "claude_login") {
		t.Errorf("err %v; want the public tracker refused for the session's own login", err)
	}
	if len(r.b.ran) != 0 {
		t.Error("the session ran")
	}
}

func TestStageGitHubContextWarnsOnWideTokenScopes(t *testing.T) {
	repo, _ := ghctx.ParseRepo("acme/tracker")
	for scopes, warn := range map[string]bool{"repo, workflow": true, "public_repo": false} {
		c := &config.Config{TmpDir: t.TempDir(), ConfigDir: "/cfg"}
		gh := &fakeGH{visibility: "PRIVATE", scopes: scopes}
		r, w, _ := os.Pipe()
		stderr := os.Stderr
		os.Stderr = w
		_, cleanup, err := stageGitHubContext(context.Background(), c, &driver.RunOptions{Issues: []int{1}, IssuesRepo: repo, Net: proxy.NetLLM}, gh, false)
		os.Stderr = stderr
		_ = w.Close()
		buf := make([]byte, 1<<16)
		n, _ := r.Read(buf)
		if err != nil {
			t.Fatal(err)
		}
		cleanup()
		if has := strings.Contains(string(buf[:n]), "token has the repo and workflow scope"); has != warn {
			t.Errorf("scopes %q: warned %v, want %v; %q", scopes, has, warn, buf[:n])
		}
	}
}

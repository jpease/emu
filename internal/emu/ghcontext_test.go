package emu

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/ghctx"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/sys"
)

func TestParseRunGitHubContextFlags(t *testing.T) {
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
	c := &config.Config{TmpDir: t.TempDir(), ConfigDir: "/cfg"}
	dir, cleanup, err := stageGitHubContext(context.Background(), c, &driver.RunOptions{}, nil, false)
	if err != nil || dir != "" || cleanup == nil {
		t.Errorf("a run without --issue: %q %v", dir, err)
	}
	cleanup()
	if _, _, err := stageGitHubContext(context.Background(), c, &driver.RunOptions{Issues: []int{1}}, nil, false); err == nil ||
		!strings.Contains(err.Error(), `set issues_repo = "owner/name"`) {
		t.Errorf("without issues_repo: %v", err)
	}
}

// fakeGH answers by the first two arguments: a visibility, a token header, and a tracker item.
type fakeGH struct {
	visibility string
	scopes     string
	calls      []string
}

func (f *fakeGH) Run(_ context.Context, _ []byte, args ...string) ([]byte, error) {
	f.calls = append(f.calls, strings.Join(args, " "))
	switch args[0] + " " + args[1] {
	case "repo view":
		return []byte(`{"visibility":"` + f.visibility + `"}`), nil
	case "api -i":
		return []byte("HTTP/2.0 200 OK\nX-Oauth-Scopes: " + f.scopes + "\n\n{}"), nil
	case "issue view":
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
				if err == nil || !strings.Contains(err.Error(), "is public") && !strings.Contains(err.Error(), "treated as public") || dir != "" || gh.fetched() {
					t.Errorf("want a refusal before any fetch: dir %q err %v fetched %v", dir, err, gh.fetched())
				}
			} else if err != nil || !gh.fetched() {
				t.Errorf("want the context staged: err %v fetched %v", err, gh.fetched())
			}
			line := "issues_repo acme/tracker is public: its text can be written by anyone; this session is on --net dev (use --net llm)"
			if tc.vis != "PUBLIC" {
				line = "issues_repo acme/tracker has an unreadable visibility, treated as public: its text can be written by anyone; this session is on --net dev (use --net llm)"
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

// A task's refusal names the policy key that sets its network, since --net is not an option of a task; a session's still
// names --net llm.
func TestTrackerRefusalTryLineNamesTaskNetForATask(t *testing.T) {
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
		err := checkTracker(context.Background(), &fakeGH{visibility: "PUBLIC"}, o, true)
		if err == nil || !strings.Contains(sys.RefusalOf(err.Error()).Try, tc.want) || strings.Contains(sys.RefusalOf(err.Error()).Try, tc.not) {
			t.Errorf("%s: err %v", tc.name, err)
		}
		if err != nil && strings.Contains(sys.RefusalOf(err.Error()).What, "--net") == tc.task {
			t.Errorf("%s: the warning in the refusal names --net for a task, or omits it for a session: %v", tc.name, err)
		}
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
		if has := strings.Contains(string(buf[:n]), "token carries the repo and workflow scope"); has != warn {
			t.Errorf("scopes %q: warned %v, want %v; %q", scopes, has, warn, buf[:n])
		}
	}
}

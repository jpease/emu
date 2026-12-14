package policy

import (
	"slices"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/ghctx"
)

// The keys of emu land --push are repo-only and checked: push_remote as a git remote name, push_repo as owner/name,
// ci_paths as literal paths; another repo's table gives a repo none of them, and emu policy show lists them.
func TestPushKeys(t *testing.T) {
	p, err := ParsePolicy("p.toml", "[repo.\"/r/app\"]\npush_remote = \"origin\"\npush_repo = \"acme/app\"\npush_allow_ci_changes = true\nci_paths = [\"ci/\", \".gitlab-ci.yml\"]\n")
	if err != nil {
		t.Fatal(err)
	}
	k := p.Repo("/r/app")
	if k.PushRemote != "origin" || k.PushRepo != (ghctx.Repo{Owner: "acme", Name: "app"}) || !k.PushAllowCI || !slices.Equal(k.CIPaths, []string{"ci", ".gitlab-ci.yml"}) {
		t.Errorf("Repo() = %+v", k)
	}
	if o := p.Repo("/r/other"); o.PushRemote != "" || !o.PushRepo.IsZero() || o.PushAllowCI || o.CIPaths != nil {
		t.Errorf("another repo got %+v", o)
	}
	want := []Effective{{"push_remote", "origin", FromRepo}, {"push_repo", "acme/app", FromRepo}, {"push_allow_ci_changes", "true", FromRepo},
		{"ci_paths", "ci .gitlab-ci.yml", FromRepo}}
	if got := p.PushSettings("/r/app"); !slices.Equal(got, want) {
		t.Errorf("PushSettings = %v; want %v", got, want)
	}
	half, err := ParsePolicy("p.toml", "[repo.\"/r/app\"]\npush_remote = \"origin\"\n")
	if err != nil {
		t.Fatal(err)
	}
	if got := half.PushSettings("/r/app"); len(got) != 1 || !strings.Contains(got[0].Value, "push_repo unset") {
		t.Errorf("PushSettings with push_remote alone = %v", got)
	}
	for _, tc := range []struct{ name, text, want string }{
		{"global push_remote", `push_remote = "origin"`, "push_remote: only allowed inside a [repo"},
		{"global push_repo", `push_repo = "a/b"`, "push_repo: only allowed inside a [repo"},
		{"global allow", `push_allow_ci_changes = true`, "push_allow_ci_changes: only allowed inside a [repo"},
		{"global ci_paths", `ci_paths = ["ci"]`, "ci_paths: only allowed inside a [repo"},
		{"remote as an option", "[repo.\"/r\"]\npush_remote = \"--upload-pack=x\"", `[repo."/r"]: push_remote:`},
		{"remote with a slash", "[repo.\"/r\"]\npush_remote = \"a/b\"", `[repo."/r"]: push_remote:`},
		{"repo as a URL", "[repo.\"/r\"]\npush_repo = \"https://github.com/a/b\"", `[repo."/r"]: push_repo:`},
		{"ci_paths glob", "[repo.\"/r\"]\nci_paths = [\"ci/*.yml\"]", `[repo."/r"]: ci_paths:`},
	} {
		if _, err := ParsePolicy("p.toml", tc.text); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err %v, want it to contain %q", tc.name, err, tc.want)
		}
	}
}

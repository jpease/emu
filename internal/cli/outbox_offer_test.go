package cli

import (
	"testing"

	"github.com/jpease/emu/internal/ghctx"
	"github.com/jpease/emu/internal/repo"
)

// The session-end offer counts what --file would offer: drafts already filed do not count, and a route whose repo has
// no issues_repo is reported so the owner is told instead of asked.
func TestOutboxOfferCountsReadyDrafts(t *testing.T) {
	root := repo.Path{Root: "/r"}
	tracker := ghctx.Repo{Owner: "acme", Name: "tracker"}
	drafts := []ghctx.Draft{
		{File: "a.md", Op: ghctx.Create, Title: "Task: a", Body: "b", Sum: "1"},
		{File: "b.md", Op: ghctx.Create, Title: "Task: b", Body: "b", Sum: "2"},
	}
	for _, tc := range []struct {
		name      string
		obs       []outbox
		ready     int
		unsetWant bool
	}{
		{"none", []outbox{{root: root, target: tracker}}, 0, false},
		{"two ready", []outbox{{root: root, target: tracker, drafts: drafts}}, 2, false},
		{"one already filed", []outbox{{root: root, target: tracker, drafts: drafts, filed: ghctx.Filed{"1": "u"}}}, 1, false},
		{"no issues_repo", []outbox{{root: root, drafts: drafts}}, 2, true},
	} {
		ready, unset := outboxOffer(tc.obs)
		if ready != tc.ready || unset != tc.unsetWant {
			t.Errorf("%s: ready=%d unset=%v, want %d %v", tc.name, ready, unset, tc.ready, tc.unsetWant)
		}
	}
}

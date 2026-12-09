package ghctx

import (
	"context"
	"slices"
	"strings"
)

// wideScopes are the classic-token scopes that reach beyond what staging and filing issues need: repo is every
// repository's code, workflow is its Actions files.
var wideScopes = []string{"repo", "workflow"}

// WideScopes reads the scopes of the token gh uses (the X-OAuth-Scopes header of gh api -i /) and returns those of
// wideScopes it carries. A fine-grained token or an app token sends no such header and returns none, as does a gh
// that cannot say: this is a nudge toward a narrow token, not a gate.
func WideScopes(ctx context.Context, gh Runner) []string {
	raw, err := gh.Run(ctx, nil, "api", "-i", "/")
	if err != nil {
		return nil
	}
	var out []string
	for l := range strings.Lines(string(raw)) {
		l = strings.TrimSpace(l)
		if l == "" {
			break // the end of the headers
		}
		name, v, ok := strings.Cut(l, ":")
		if !ok || !strings.EqualFold(name, "x-oauth-scopes") {
			continue
		}
		for s := range strings.SplitSeq(v, ",") {
			if s = strings.TrimSpace(s); slices.Contains(wideScopes, s) && !slices.Contains(out, s) {
				out = append(out, s)
			}
		}
	}
	return out
}

package keyproxy

import (
	"encoding/base64"
	"encoding/json"
	"strings"
)

// The headers the ChatGPT route sets from the held access token's claims, as omp's openai-codex provider sets them from
// its own token (pi-catalog 19.3.0 wire/codex.ts getCodexAccountId, getCodexResidency): the session holds a
// placeholder, which carries no claims.
const (
	chatgptAccountHeader   = "chatgpt-account-id"
	chatgptResidencyHeader = "x-openai-internal-codex-residency"
	// chatgptAuthClaim is the claim object a ChatGPT access token carries its account and residency in.
	chatgptAuthClaim = "https://api.openai.com/auth"
	// unconstrainedResidency is the residency of an account that is not pinned to a region; the backend refuses it as a
	// header, so it is never sent.
	unconstrainedResidency = "no_constraint"
)

// codexClaimHeaders reads the account id and the data residency from token's payload, the token being a JWT the host
// got from the owner's login; nothing is verified, as the token is the host's and only its upstream checks it. A token
// that is no JWT, or a claim that could not be a header value, gives no header for it.
func codexClaimHeaders(token string) [][2]string {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return nil
	}
	b, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[1], "="))
	if err != nil {
		return nil
	}
	var payload map[string]json.RawMessage
	if json.Unmarshal(b, &payload) != nil {
		return nil
	}
	var auth struct {
		Account *string `json:"chatgpt_account_id"`
		Data    *string `json:"chatgpt_data_residency"`
		Compute *string `json:"chatgpt_compute_residency"`
	}
	if raw, ok := payload[chatgptAuthClaim]; !ok || json.Unmarshal(raw, &auth) != nil {
		return nil
	}
	var out [][2]string
	if auth.Account != nil && headerValue(*auth.Account) {
		out = append(out, [2]string{chatgptAccountHeader, *auth.Account})
	}
	// The first residency claim present decides, so an unconstrained data residency is not overridden by a compute one.
	for _, c := range []*string{auth.Data, auth.Compute} {
		if c == nil || strings.TrimSpace(*c) == "" {
			continue
		}
		if r := strings.TrimSpace(*c); r != unconstrainedResidency && headerValue(r) {
			out = append(out, [2]string{chatgptResidencyHeader, r})
		}
		break
	}
	return out
}

// headerValue reports whether v is a non-empty run of the characters a key may hold (CheckKey), which every account id
// and region name fits.
func headerValue(v string) bool { return v != "" && CheckKey(v) == nil }

package policy

import (
	"strings"
	"testing"
)

func TestUnattendedOverridesParse(t *testing.T) {
	p, err := ParsePolicy("p", "unattended_overrides = [\"allow\"]\n[repo.\"/r\"]\nunattended_overrides = [\"accept-risky\", \"outbox\"]\n")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		root, override string
		want           bool
	}{
		{"/r", OverrideAcceptRisky, true}, {"/r", OverrideOutbox, true}, {"", OverrideAllow, true},
		{"/other", OverrideAcceptRisky, false}, {"/other", OverrideOutbox, false}, {"/other", OverrideAllow, true},
	} {
		if got := p.Unattended(tc.root, tc.override); got != tc.want {
			t.Errorf("Unattended(%q, %q) = %v, want %v", tc.root, tc.override, got, tc.want)
		}
	}
	empty, err := ParsePolicy("p", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range []string{OverrideAcceptRisky, OverrideOutbox, OverrideAllow} {
		if empty.Unattended("/r", o) {
			t.Errorf("%s is unattended with no policy", o)
		}
	}
}

func TestUnattendedOverridesRejectUnknownAndMisplacedValues(t *testing.T) {
	for text, want := range map[string]string{
		"unattended_overrides = [\"force\"]\n":                                           `unknown override "force"`,
		"[repo.\"/r\"]\nunattended_overrides = [\"accept_risky\"]\n":                     `unknown override "accept_risky"`,
		"unattended_overrides = [\"outbox\"]\n":                                          `"outbox" is only allowed inside a [repo`,
		"unattended_overrides = [\"accept-risky\"]\n":                                    `"accept-risky" is only allowed inside a [repo`,
		"unattended_overrides = [\"accept-secrets\"]\n":                                  `"accept-secrets" is not allowed: emu import --accept-secrets always needs a person`,
		"[repo.\"/r\"]\nunattended_overrides = [\"accept-risky\", \"accept-secrets\"]\n": `"accept-secrets" is not allowed: emu import --accept-secrets always needs a person`,
		"[repo.\"/r\"]\nunattended_overrides = [\"allow\"]\n":                            `"allow" is only allowed outside [repo] tables`,
		"unattended_overrides = \"allow\"\n":                                             "unattended_overrides",
	} {
		if _, err := ParsePolicy("p", text); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: err = %v, want %q", text, err, want)
		}
	}
}

func TestUnattendedOverridesShow(t *testing.T) {
	p, err := ParsePolicy("p", "unattended_overrides = [\"allow\"]\n[repo.\"/r\"]\nunattended_overrides = [\"outbox\"]\n")
	if err != nil {
		t.Fatal(err)
	}
	got := FormatEffective(p.UnattendedSetting("/r"))
	for _, want := range []string{"unattended_overrides allow", "# policy\n", "unattended_overrides outbox", "# policy [repo]\n"} {
		if !strings.Contains(got, want) {
			t.Errorf("show lacks %q:\n%s", want, got)
		}
	}
	empty, _ := ParsePolicy("p", "")
	if got := FormatEffective(empty.UnattendedSetting("/r")); !strings.Contains(got, "every override needs a terminal") || !strings.Contains(got, "# default") {
		t.Errorf("default show = %q", got)
	}
}

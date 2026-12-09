package policy

import (
	"strings"
	"testing"
)

func TestPolicyQuiet(t *testing.T) {
	p, err := ParsePolicy("policy.toml", "quiet = \"22:00-07:00\"\n")
	if err != nil || p.Quiet.String() != "22:00-07:00" {
		t.Fatalf("ParsePolicy = %v, %v", p, err)
	}
	if got := p.QuietSetting(); got != (Effective{"quiet", "22:00-07:00", FromGlobal}) {
		t.Errorf("QuietSetting = %+v", got)
	}
	none, err := ParsePolicy("policy.toml", "")
	if err != nil || none.QuietSetting() != (Effective{"quiet", "(none)", FromDefault}) {
		t.Errorf("unset: %+v, %v", none, err)
	}
	for text, want := range map[string]string{
		"quiet = \"22:00\"\n":                      "quiet:",
		"quiet = \"07:00-07:00\"\n":                "quiet:",
		"quiet = 5\n":                              "quiet",
		"[repo.\"/r\"]\nquiet = \"01:00-02:00\"\n": "unknown key",
	} {
		if _, err := ParsePolicy("policy.toml", text); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: err %v, want %q", text, err, want)
		}
	}
}

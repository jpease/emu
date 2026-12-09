package policy

import (
	"slices"
	"strings"
	"testing"
)

// verify is per repo: import and review read it through Repo, policy show lists it with its source, and no other repo
// gets it.
func TestPolicyVerify(t *testing.T) {
	p, err := ParsePolicy("p.toml", "[repo.\"/r\"]\nverify = \"just check-repo\\t# tabs are fine\"\n[repo.\"/other\"]\ntool = \"codex\"\n")
	if err != nil {
		t.Fatal(err)
	}
	if got := p.Repo("/r/").Verify; got != "just check-repo\t# tabs are fine" {
		t.Errorf("Repo(/r).Verify = %q", got)
	}
	if got := p.VerifySetting("/r"); !slices.Equal(got, []Effective{{"verify", "just check-repo\t# tabs are fine", FromRepo}}) {
		t.Errorf("policy show = %+v", got)
	}
	for _, root := range []string{"/other", "/elsewhere"} {
		if p.Repo(root).Verify != "" || p.VerifySetting(root) != nil {
			t.Errorf("verify leaked to %s", root)
		}
	}
}

func TestPolicyVerifyRejects(t *testing.T) {
	for _, tc := range []struct{ name, text, want string }{
		// The host owner picks the check per repo; a global one would run in every repo's imports.
		{"global", `verify = "make check"`, "verify: only allowed inside a [repo"},
		{"empty", "[repo.\"/r\"]\nverify = \"\"", "verify: must be a command, not empty"},
		{"blank", "[repo.\"/r\"]\nverify = \"  \\t \"", "verify: must be a command, not empty"},
		{"newline", "[repo.\"/r\"]\nverify = \"true\\ncurl evil\"", "verify: must be one line"},
		{"carriage return", "[repo.\"/r\"]\nverify = \"true\\rx\"", "verify: must be one line"},
		{"NUL", "[repo.\"/r\"]\nverify = \"true\\u0000x\"", "verify: must be one line"},
		{"escape", "[repo.\"/r\"]\nverify = \"true\\u001b[2J\"", "verify: must be one line"},
		{"C1 control", "[repo.\"/r\"]\nverify = \"true\\u009b\"", "verify: must be one line"},
		{"not a string", "[repo.\"/r\"]\nverify = [\"just\", \"check\"]", "verify"},
	} {
		if _, err := ParsePolicy("p.toml", tc.text); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v; want an error containing %q", tc.name, err, tc.want)
		}
	}
}

// verify_report is per repo and only next to verify: Repo gives the checked FORMAT:PATH and policy show lists it with
// its source; a path that leaves the checkout, an unknown format, a global key and a key without verify are refused.
func TestPolicyVerifyReport(t *testing.T) {
	p, err := ParsePolicy("p.toml", "[repo.\"/r\"]\nverify = \"just test\"\nverify_report = \"junit:./build//junit.xml\"\n[repo.\"/other\"]\nverify = \"just test\"\n")
	if err != nil {
		t.Fatal(err)
	}
	if got := p.Repo("/r").VerifyReport; got.Format != "junit" || got.Path != "build/junit.xml" {
		t.Errorf("Repo(/r).VerifyReport = %+v", got)
	}
	want := []Effective{{"verify", "just test", FromRepo}, {"verify_report", "junit:build/junit.xml", FromRepo}}
	if got := p.VerifySetting("/r"); !slices.Equal(got, want) {
		t.Errorf("policy show = %+v", got)
	}
	if !p.Repo("/other").VerifyReport.IsZero() {
		t.Error("verify_report leaked to another repo")
	}
	for _, tc := range []struct{ name, text, want string }{
		{"global", `verify_report = "junit:r.xml"`, "verify_report: only allowed inside a [repo"},
		{"without verify", "[repo.\"/r\"]\nverify_report = \"junit:r.xml\"", "verify_report: needs a verify command"},
		{"unknown format", "[repo.\"/r\"]\nverify = \"x\"\nverify_report = \"tap:r.tap\"", "verify_report: unknown report format"},
		{"no format", "[repo.\"/r\"]\nverify = \"x\"\nverify_report = \"r.xml\"", "verify_report: must be FORMAT:PATH"},
		{"escapes the checkout", "[repo.\"/r\"]\nverify = \"x\"\nverify_report = \"junit:../r.xml\"", "verify_report: the path must not contain"},
		{"absolute", "[repo.\"/r\"]\nverify = \"x\"\nverify_report = \"junit:/etc/passwd\"", "verify_report: the path must be relative"},
	} {
		if _, err := ParsePolicy("p.toml", tc.text); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v; want an error containing %q", tc.name, err, tc.want)
		}
	}
}

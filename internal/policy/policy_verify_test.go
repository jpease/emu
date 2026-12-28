package policy

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jpease/emu/internal/driver"
)

// verify is per repo: import and review read it through Repo, policy show lists it with its source and the default time
// limit, and no other repo gets it.
func TestPolicyVerify(t *testing.T) {
	p, err := ParsePolicy("p.toml", "[repo.\"/r\"]\nverify = \"just check-repo\\t# tabs are fine\"\n[repo.\"/other\"]\ntool = \"codex\"\n")
	if err != nil {
		t.Fatal(err)
	}
	if got := p.Repo("/r/").Verify; got != "just check-repo\t# tabs are fine" {
		t.Errorf("Repo(/r).Verify = %q", got)
	}
	want := []Effective{{"verify", "just check-repo\t# tabs are fine", FromRepo}, {"verify_timeout", "30m", FromDefault}}
	if got := p.VerifySetting("/r"); !slices.Equal(got, want) {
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
	want := []Effective{{"verify", "just test", FromRepo}, {"verify_timeout", "30m", FromDefault}, {"verify_report", "junit:build/junit.xml", FromRepo}}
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

// verify_timeout and verify_allow (D-191) are per repo and only next to verify: Repo gives the limit and the checked
// hosts, policy show lists them with their source, and another repo gets neither. A limit outside 5m to 4h, a bad
// duration, a host the global allowlists refuse or a registry host D-117 took off the dev list is refused.
func TestPolicyVerifyTimeoutAndAllow(t *testing.T) {
	p, err := ParsePolicy("p.toml", "[repo.\"/r\"]\nverify = \"just test\"\nverify_timeout = \"2h\"\nverify_allow = [\"playwright.azureedge.net\", \" \", \"Cdn.Example.com\"]\n"+
		"[repo.\"/other\"]\nverify = \"just test\"\n")
	if err != nil {
		t.Fatal(err)
	}
	keys := p.Repo("/r")
	if keys.VerifyTimeout.Duration() != 2*time.Hour || !slices.Equal(hostNames(keys.VerifyAllow), []string{"playwright.azureedge.net", "cdn.example.com"}) {
		t.Errorf("Repo(/r) = %v, %v", keys.VerifyTimeout, keys.VerifyAllow)
	}
	want := []Effective{{"verify", "just test", FromRepo}, {"verify_timeout", "2h", FromRepo}, {"verify_allow", "playwright.azureedge.net cdn.example.com", FromRepo}}
	if got := p.VerifySetting("/r"); !slices.Equal(got, want) {
		t.Errorf("policy show = %+v", got)
	}
	var o driver.RunOptions
	p.Apply(&o, "/r", driver.Defaults{})
	if !slices.Equal(o.VerifyAllow, keys.VerifyAllow) {
		t.Errorf("a session's verify_allow = %v, want %v", o.VerifyAllow, keys.VerifyAllow)
	}
	if other := p.Repo("/other"); other.VerifyTimeout != 0 || other.VerifyAllow != nil {
		t.Errorf("verify_timeout or verify_allow leaked to another repo: %+v", other)
	}
	for _, limit := range []string{"5m", "4h", "300s", "240m"} {
		if _, err := ParsePolicy("p.toml", "[repo.\"/r\"]\nverify = \"x\"\nverify_timeout = \""+limit+"\""); err != nil {
			t.Errorf("verify_timeout %s: %v", limit, err)
		}
	}
	for _, tc := range []struct{ name, text, want string }{
		{"global timeout", `verify_timeout = "1h"`, "verify_timeout: only allowed inside a [repo"},
		{"global allow", `verify_allow = ["a.example.com"]`, "verify_allow: only allowed inside a [repo"},
		{"timeout without verify", "[repo.\"/r\"]\nverify_timeout = \"1h\"", "verify_timeout: needs a verify command"},
		{"allow without verify", "[repo.\"/r\"]\nverify_allow = [\"a.example.com\"]", "verify_allow: needs a verify command"},
		{"below the floor", "[repo.\"/r\"]\nverify = \"x\"\nverify_timeout = \"4m\"", "verify_timeout: 4m is out of range: from 5m to 4h"},
		{"above the ceiling", "[repo.\"/r\"]\nverify = \"x\"\nverify_timeout = \"241m\"", "verify_timeout: 241m is out of range"},
		{"not a duration", "[repo.\"/r\"]\nverify = \"x\"\nverify_timeout = \"an hour\"", "verify_timeout: bad duration"},
		{"zero", "[repo.\"/r\"]\nverify = \"x\"\nverify_timeout = \"0\"", "verify_timeout: bad duration"},
		{"wildcard", "[repo.\"/r\"]\nverify = \"x\"\nverify_allow = [\"*.example.com\"]", "verify_allow: \"*.example.com\": wildcards are not allowed"},
		{"IP literal", "[repo.\"/r\"]\nverify = \"x\"\nverify_allow = [\"10.0.0.1\"]", "verify_allow: \"10.0.0.1\""},
		{"registry host", "[repo.\"/r\"]\nverify = \"x\"\nverify_allow = [\"registry.npmjs.org\"]", "verify_allow: registry.npmjs.org is a registry host"},
	} {
		if _, err := ParsePolicy("p.toml", tc.text); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v; want an error containing %q", tc.name, err, tc.want)
		}
	}
}

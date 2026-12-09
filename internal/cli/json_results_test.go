package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/policy"
)

// emu doctor --json lists every check of the text report, with the fix of each missing one, and agrees with the text
// on the exit status: an error (exit 1) exactly when a required check is missing.
func TestDoctorJSON(t *testing.T) {
	env := healthy("linux")
	env.Image = func(context.Context) error { return errGone }
	env.EnvFile = func() (string, error) { return "/home/u/.config/emu/env", errGone }
	checks := runDoctor(context.Background(), env)

	var out bytes.Buffer
	err := reportDoctor(&out, checks, true)
	if err == nil || !strings.Contains(err.Error(), "1 required check(s) failed") {
		t.Fatalf("err = %v, want the failed-check error that exits 1", err)
	}
	var doc doctorDoc
	dec := json.NewDecoder(&out)
	dec.DisallowUnknownFields()
	if derr := dec.Decode(&doc); derr != nil {
		t.Fatal(derr)
	}
	if doc.OK || doc.Failed != 1 || len(doc.Checks) != len(checks) {
		t.Fatalf("doc = %+v", doc)
	}
	byName := map[string]doctorCheckDoc{}
	for _, c := range doc.Checks {
		byName[c.Name] = c
	}
	if c := byName["image"]; c.State != "missing" || !c.Required || c.Fix != "emu build refresh" || c.Route != doctorContainer {
		t.Errorf("image = %+v", c)
	}
	if c := byName["env file"]; c.State != "missing" || c.Required || c.Fix == "" {
		t.Errorf("env file = %+v (missing but not required)", c)
	}
	if c := byName["docker CLI"]; c.State != "ok" || c.Fix != "" {
		t.Errorf("docker CLI = %+v", c)
	}

	// Healthy host: ok, no error, [] never null.
	out.Reset()
	if err := reportDoctor(&out, runDoctor(context.Background(), healthy("linux")), true); err != nil {
		t.Fatalf("healthy host: %v", err)
	}
	if !strings.Contains(out.String(), `"ok": true`) || !strings.Contains(out.String(), `"failed": 0`) || strings.Contains(out.String(), "null") {
		t.Errorf("healthy host:\n%s", out.String())
	}
}

// Detail is the host's tools' text on one line.
func TestDoctorJSONSanitizesDetail(t *testing.T) {
	env := healthy("linux")
	env.Docker = func(_ context.Context, args ...string) (string, error) {
		return "1.2.3\x1b[31m\nforged: line\n", nil
	}
	d := docOf(runDoctor(context.Background(), env))
	for _, c := range d.Checks {
		if strings.ContainsAny(c.Detail, "\x1b\n") {
			t.Errorf("%s: detail %q has control characters", c.Name, c.Detail)
		}
	}
}

// emu policy check --json is the text report as data: one result per profile and tool in the same order, and a denied
// host is an answer with exit 0, not an error.
func TestPolicyCheckJSON(t *testing.T) {
	c := allowConfig(t)
	p, err := policy.LoadPolicy(c.ConfigDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		host    string
		allowed map[string]bool // "profile tool"
	}{
		{"mine.example", map[string]bool{"dev claude": true, "dev shell": true, "llm claude": false, "mcp ": false}},
		{"nowhere.example", map[string]bool{"dev claude": false, "llm codex": false, "mcp ": false}},
		{"api.anthropic.com", map[string]bool{"llm claude": true, "llm omp": true, "llm codex": false}},
	} {
		cmd, err := ParseCommand([]string{"policy", "check", "--json", tc.host})
		if err != nil {
			t.Fatal(err)
		}
		var text, js bytes.Buffer
		o := cmd.(policyCheckCommand)
		if err := o.report(&text, c, p); err != nil {
			t.Fatal(err)
		}
		if err := o.reportJSON(&js, c, p); err != nil {
			t.Fatalf("a denied host must not be an error: %v", err)
		}
		var doc policyCheckDoc
		dec := json.NewDecoder(&js)
		dec.DisallowUnknownFields()
		if err := dec.Decode(&doc); err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(strings.TrimSuffix(text.String(), "\n"), "\n")
		if doc.Host != tc.host || len(doc.Results) != len(lines) {
			t.Fatalf("%s: doc = %+v, text %q", tc.host, doc, lines)
		}
		for i, r := range doc.Results {
			if !strings.HasSuffix(lines[i], r.Detail) || strings.HasPrefix(lines[i], r.Profile+" ") == false {
				t.Errorf("%s: result %d %+v does not match line %q", tc.host, i, r, lines[i])
			}
			if want, ok := tc.allowed[r.Profile+" "+r.Tool]; ok && r.Allowed != want {
				t.Errorf("%s: %s %s allowed = %v, want %v", tc.host, r.Profile, r.Tool, r.Allowed, want)
			}
			if r.Allowed && !r.ForwarderOnly && (r.Source == "" || r.Entry == "") || !r.Allowed && (r.Source != "" || r.Entry != "") {
				t.Errorf("%s: result %+v: source and entry are set exactly when an entry decides it", tc.host, r)
			}
		}
	}
	// api.anthropic.com is the forwarder's host for omp: allowed only through it.
	cmd, _ := ParseCommand([]string{"policy", "check", "--json", "--net", "llm", "--tool", "omp", "api.anthropic.com"})
	var js bytes.Buffer
	if err := cmd.(policyCheckCommand).reportJSON(&js, c, p); err != nil {
		t.Fatal(err)
	}
	var doc policyCheckDoc
	if err := json.Unmarshal(js.Bytes(), &doc); err != nil || len(doc.Results) != 1 || !doc.Results[0].ForwarderOnly || !doc.Results[0].Allowed {
		t.Errorf("omp via the forwarder: %+v, %v", doc, err)
	}
}

package instance

import (
	"slices"
	"strings"
	"testing"
)

func TestCheck(t *testing.T) {
	for _, ok := range []string{"", "it", "a", "x1", "0", strings.Repeat("a", 20)} {
		if err := Check(ok); err != nil {
			t.Errorf("Check(%q) = %v, want nil", ok, err)
		}
	}
	for _, bad := range []string{"IT", "a-b", "a_b", "a.b", "a b", "é", strings.Repeat("a", 21), "../x"} {
		if err := Check(bad); err == nil || !strings.Contains(err.Error(), Env) {
			t.Errorf("Check(%q) = %v, want a refusal naming %s", bad, err, Env)
		}
	}
}

// The default instance keeps every name emu used before instances existed; a named one gets its own.
func TestNames(t *testing.T) {
	for _, tc := range []struct {
		name, prefix, image string
	}{
		{"", "emu-", "emu-goproxy"},
		{"it", "emu-it-", "emu-it.emu-goproxy"},
	} {
		if got := PrefixOf(tc.name); got != tc.prefix {
			t.Errorf("PrefixOf(%q) = %q, want %q", tc.name, got, tc.prefix)
		}
		if got := ImageOf(tc.name, "emu-goproxy"); got != tc.image {
			t.Errorf("ImageOf(%q) = %q, want %q", tc.name, got, tc.image)
		}
	}
	t.Setenv(Env, "")
	if Object("proxy") != "emu-proxy" || Image("emu") != "emu" || Labels() != nil {
		t.Errorf("default instance: %q %q %q", Object("proxy"), Image("emu"), Labels())
	}
	t.Setenv(Env, "it")
	if Object("proxy") != "emu-it-proxy" || Image("emu") != "emu-it.emu" ||
		!slices.Equal(Labels(), []string{"--label", "emu.instance.name=it"}) {
		t.Errorf("named instance: %q %q %q", Object("proxy"), Image("emu"), Labels())
	}
}

// A named instance lists only objects with its label; the default instance prints nothing for an object with any
// instance's label, which docker cannot filter out.
func TestListOf(t *testing.T) {
	if got, want := ListOf("it", "{{.Names}}"), []string{"--filter", "label=emu.instance.name=it", "--format", "{{.Names}}"}; !slices.Equal(got, want) {
		t.Errorf("named: %q, want %q", got, want)
	}
	got := ListOf("", "{{.Names}}")
	if len(got) != 2 || got[0] != "--format" || got[1] != `{{if not (.Label "emu.instance.name")}}{{.Names}}{{end}}` {
		t.Errorf("default: %q", got)
	}
}

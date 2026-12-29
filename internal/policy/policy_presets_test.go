package policy

import (
	"slices"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/proxy"
)

// allow_presets gives a repo's dev sessions the preset's hosts, and no llm session, no other repo and no session
// without the key; emu policy show names the preset with its hosts.
func TestAllowPresets(t *testing.T) {
	p, err := ParsePolicy("p.toml", "[repo.\"/a\"]\nallow_dev = [\"cdn.example\"]\nallow_presets = [\"docs\"]\n[repo.\"/b\"]\ntool = \"codex\"\n")
	if err != nil {
		t.Fatal(err)
	}
	docs := proxy.PresetDocs.Hosts()
	if len(docs) == 0 {
		t.Fatal("the docs preset is empty")
	}
	hosts := func(repo string, net proxy.NetProfile) ([]proxy.Host, []Effective) {
		o := driver.RunOptions{Net: net, Given: map[string]bool{"--net": true}}
		es := p.Apply(&o, repo, driver.Defaults{})
		return o.RepoHosts(), es
	}
	dev, es := hosts("/a", proxy.NetDev)
	for _, h := range docs {
		if !slices.Contains(dev, h) {
			t.Errorf("a dev session lacks %s: %v", h, dev)
		}
	}
	if llm, _ := hosts("/a", proxy.NetLLM); len(llm) != 0 {
		t.Errorf("an llm session got %v", llm)
	}
	if other, _ := hosts("/b", proxy.NetDev); len(other) != 0 {
		t.Errorf("a repo without the key got %v", other)
	}
	want := Effective{"allow_presets", "docs (" + strings.Join(hostNames(docs), " ") + ")", FromRepo}
	if !slices.Contains(es, want) {
		t.Errorf("policy show lacks %+v: %+v", want, es)
	}
}

func TestAllowPresetsRefused(t *testing.T) {
	for text, want := range map[string]string{
		"allow_presets = [\"docs\"]":                          "allow_presets: only allowed inside a [repo",
		"[repo.\"/a\"]\nallow_presets = [\"dox\"]":            `allow_presets: "dox" is not a preset (docs)`,
		"[repo.\"/a\"]\nallow_presets = [\"docs\", \"docs\"]": `allow_presets: "docs" is listed twice`,
	} {
		if _, err := ParsePolicy("p.toml", text); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v, want %q", text, err, want)
		}
	}
}

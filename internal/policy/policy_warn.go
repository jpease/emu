package policy

import (
	"sync"

	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/sys"
)

// warned holds the policy files whose warnings this process has printed: one command loads its file many times.
var warned sync.Map

// warnOnce prints the policy's warnings on standard error, once per file and process.
func (p *Policy) warnOnce() {
	if _, done := warned.LoadOrStore(p.file, true); done {
		return
	}
	for _, w := range p.warnings() {
		sys.Warn("%s: %s", p.file, w)
	}
}

// warnings are what the file says that is allowed but probably not meant: a registry host in a global allowlist
// (D-182).
func (p *Policy) warnings() []string {
	var out []string
	for _, l := range []struct {
		key   string
		hosts []proxy.Host
	}{{"allow_dev", p.AllowDev}, {"allow_llm", p.AllowLLM}} {
		for _, h := range l.hosts {
			if proxy.RegistryHost(h) {
				out = append(out, l.key+": "+proxy.RegistryHostWarning(h))
			}
		}
	}
	return out
}

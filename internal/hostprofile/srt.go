package hostprofile

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
)

// srtSettings is the settings file of Anthropic's sandbox-runtime (`srt --settings FILE -- COMMAND`): what the
// sandboxed process may read, write and reach. The field names are srt's.
type srtSettings struct {
	Network                      srtNetwork    `json:"network"`
	Filesystem                   srtFilesystem `json:"filesystem"`
	EnableWeakerNetworkIsolation bool          `json:"enableWeakerNetworkIsolation,omitempty"`
}

type srtNetwork struct {
	AllowedDomains    []string `json:"allowedDomains"`
	DeniedDomains     []string `json:"deniedDomains"`
	AllowUnixSockets  []string `json:"allowUnixSockets"`
	AllowLocalBinding bool     `json:"allowLocalBinding"`
}

// srtMeta are the characters srt reads as a glob pattern in a filesystem entry.
const srtMeta = "*?[]"

// srtFilesystem's lists hold paths emu found on disk and the few glob patterns the profile means. srt reads an entry
// that holds one of srtMeta as a pattern (and, when the path it spells exists, as that path too), so on disk every
// such entry that is not in Patterns takes srt's literal form, {"path": ..., "literal": true}, which srt reads as
// that one path whatever it holds.
type srtFilesystem struct {
	DenyRead   []string
	AllowRead  []string
	AllowWrite []string
	DenyWrite  []string
	// Patterns are the entries meant as glob patterns: those addPattern adds, and, in settings read back, every entry
	// that holds one of srtMeta and is not in the literal form.
	Patterns []string
}

// srtLiteral is srt's form of an entry that is a path and never a pattern.
type srtLiteral struct {
	Path    string `json:"path"`
	Literal bool   `json:"literal"`
}

type srtFilesystemJSON[T any] struct {
	DenyRead   []T `json:"denyRead"`
	AllowRead  []T `json:"allowRead"`
	AllowWrite []T `json:"allowWrite"`
	DenyWrite  []T `json:"denyWrite"`
}

// isPattern is whether srt reads entry x as a glob pattern.
func (f srtFilesystem) isPattern(x string) bool {
	return strings.ContainsAny(x, srtMeta) && slices.Contains(f.Patterns, x)
}

// entries is l as srt takes it: a path that holds one of srtMeta in the literal form, the rest as strings.
func (f srtFilesystem) entries(l []string) []any {
	if l == nil {
		return nil
	}
	out := make([]any, len(l))
	for i, x := range l {
		if strings.ContainsAny(x, srtMeta) && !f.isPattern(x) {
			out[i] = srtLiteral{x, true}
		} else {
			out[i] = x
		}
	}
	return out
}

func (f srtFilesystem) MarshalJSON() ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	err := enc.Encode(srtFilesystemJSON[any]{f.entries(f.DenyRead), f.entries(f.AllowRead), f.entries(f.AllowWrite), f.entries(f.DenyWrite)})
	return b.Bytes(), err
}

func (f *srtFilesystem) UnmarshalJSON(b []byte) error {
	var raw srtFilesystemJSON[json.RawMessage]
	if err := json.Unmarshal(b, &raw); err != nil {
		return err
	}
	*f = srtFilesystem{}
	read := func(in []json.RawMessage) ([]string, error) {
		var out []string
		for _, r := range in {
			var s string
			if json.Unmarshal(r, &s) == nil {
				if strings.ContainsAny(s, srtMeta) {
					f.Patterns = append(f.Patterns, s)
				}
				out = append(out, s)
				continue
			}
			var l srtLiteral
			dec := json.NewDecoder(bytes.NewReader(r))
			dec.DisallowUnknownFields()
			if err := dec.Decode(&l); err != nil || !l.Literal {
				return nil, fmt.Errorf(`%s is neither a path nor {"path": ..., "literal": true}`, r)
			}
			out = append(out, l.Path)
		}
		return out, nil
	}
	var err error
	for _, l := range []struct {
		dst *[]string
		src []json.RawMessage
	}{{&f.DenyRead, raw.DenyRead}, {&f.AllowRead, raw.AllowRead}, {&f.AllowWrite, raw.AllowWrite}, {&f.DenyWrite, raw.DenyWrite}} {
		if *l.dst, err = read(l.src); err != nil {
			return err
		}
	}
	return nil
}

// addPattern adds to list the glob pattern glob beneath dir, a path emu found on disk. srt reads a whole entry either
// as a pattern or as a path, so a dir that holds one of srtMeta would be read as a pattern as well and the rule would
// cover other paths than it names: such a dir is refused. A glob that holds none of them is a path like any other.
func (f *srtFilesystem) addPattern(list *[]string, dir, glob string) error {
	p := filepath.Join(dir, glob)
	if strings.ContainsAny(glob, srtMeta) {
		if strings.ContainsAny(dir, srtMeta) {
			return fmt.Errorf("%s holds *, ?, [ or ], which srt, the sandbox, would read as a pattern in the rule %s, so the rule would cover other paths than it names; use a directory without them (for the tool's run directory, set EMU_TMP to one)", dir, p)
		}
		f.Patterns = append(f.Patterns, p)
	}
	*list = append(*list, p)
	return nil
}

// srtBase is the part every tool's settings share (design section 12.1): everything under the home directory, the
// external volumes, emu's own directories, the owner's temporary directories and /Users/Shared unreadable, then the
// repo, the profile, the tool's scratch directory and the front readable again; the repo's git data (remote URLs with a
// token, ref names, reflogs) and its untracked and ignored files unreadable by name; no write under $EMU_STATE; the provider's domain and the one control socket reachable.
func srtBase(t Tool, e Env, o Options, provider string) srtSettings {
	s := srtSettings{
		Network: srtNetwork{
			AllowedDomains:   append([]string{provider}, o.Domains...),
			DeniedDomains:    []string{},
			AllowUnixSockets: []string{e.Socket},
		},
	}
	deny := []string{e.Home, "/Volumes", e.StateDir, e.TmpDir, e.OwnerTmp, "/private/tmp", "/Users/Shared"}
	deny = append(deny, e.GitDirs...)
	for _, u := range e.Untracked {
		deny = append(deny, filepath.Join(e.Repo, strings.TrimSuffix(u, "/")))
	}
	allow := []string{e.Repo, e.Dir(t), e.RunDir(t), e.Front, e.ToolBin, e.ToolReal}
	allow = append(allow, e.ToolRoots...)
	_, servers := mcpServers(e, o)
	for name, srv := range servers {
		if name != ServerName {
			allow = append(allow, absPaths(srv)...)
		}
	}
	s.Filesystem = srtFilesystem{
		DenyRead:   deny,
		AllowRead:  allow,
		AllowWrite: []string{filepath.Join(e.RunDir(t), "tmp")},
		DenyWrite:  []string{e.StateDir},
	}
	return s
}

// finish drops empty and repeated entries and puts every list in a fixed order.
func (s srtSettings) finish() srtSettings {
	for _, l := range []*[]string{&s.Network.AllowedDomains, &s.Network.AllowUnixSockets,
		&s.Filesystem.DenyRead, &s.Filesystem.AllowRead, &s.Filesystem.AllowWrite, &s.Filesystem.DenyWrite} {
		*l = uniqSorted(slices.DeleteFunc(*l, func(x string) bool { return x == "" }))
	}
	if s.Network.DeniedDomains == nil {
		s.Network.DeniedDomains = []string{}
	}
	return s
}

func (s srtSettings) text() string { return jsonText(s.finish()) }

// parseSRT reads an srt settings file.
func parseSRT(text string) (srtSettings, error) {
	var s srtSettings
	if err := json.Unmarshal([]byte(text), &s); err != nil {
		return s, fmt.Errorf("not valid srt settings: %w", err)
	}
	return s, nil
}

// diffSRT lists, per setting, what got has that want lacks and what it lacks that want has. Every line names the
// setting, so the owner sees which allowance changed.
func diffSRT(want, got srtSettings) []string {
	var out []string
	lists := []struct {
		name      string
		want, got []string
	}{
		{"network.allowedDomains", want.Network.AllowedDomains, got.Network.AllowedDomains},
		{"network.deniedDomains", want.Network.DeniedDomains, got.Network.DeniedDomains},
		{"network.allowUnixSockets", want.Network.AllowUnixSockets, got.Network.AllowUnixSockets},
		{"filesystem.denyRead", want.Filesystem.shown(want.Filesystem.DenyRead), got.Filesystem.shown(got.Filesystem.DenyRead)},
		{"filesystem.allowRead", want.Filesystem.shown(want.Filesystem.AllowRead), got.Filesystem.shown(got.Filesystem.AllowRead)},
		{"filesystem.allowWrite", want.Filesystem.shown(want.Filesystem.AllowWrite), got.Filesystem.shown(got.Filesystem.AllowWrite)},
		{"filesystem.denyWrite", want.Filesystem.shown(want.Filesystem.DenyWrite), got.Filesystem.shown(got.Filesystem.DenyWrite)},
	}
	for _, l := range lists {
		for _, x := range l.got {
			if !slices.Contains(l.want, x) {
				out = append(out, fmt.Sprintf("%s adds %s", l.name, x))
			}
		}
		for _, x := range l.want {
			if !slices.Contains(l.got, x) {
				out = append(out, fmt.Sprintf("%s lacks %s", l.name, x))
			}
		}
	}
	if want.Network.AllowLocalBinding != got.Network.AllowLocalBinding {
		out = append(out, fmt.Sprintf("network.allowLocalBinding is %t, not %t", got.Network.AllowLocalBinding, want.Network.AllowLocalBinding))
	}
	if want.EnableWeakerNetworkIsolation != got.EnableWeakerNetworkIsolation {
		out = append(out, fmt.Sprintf("enableWeakerNetworkIsolation is %t, not %t", got.EnableWeakerNetworkIsolation, want.EnableWeakerNetworkIsolation))
	}
	return out
}

// shown is l as diffSRT names its entries: a pattern says so, so a path that turned into one is a change.
func (f srtFilesystem) shown(l []string) []string {
	out := make([]string, len(l))
	for i, x := range l {
		if f.isPattern(x) {
			x += " (as a pattern)"
		}
		out[i] = x
	}
	return out
}

// srtArgv is the command that starts argv under the profile's srt settings.
func srtArgv(e Env, dir string, argv ...string) []string {
	return append([]string{e.SRT, "--settings", filepath.Join(dir, "srt.json"), "--"}, argv...)
}

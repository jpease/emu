package tool

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
)

// ClaudeSettingsFiles are the host's claude settings files whose commit-attribution keys a session of the repo at root
// carries, lowest precedence first, as Claude Code layers them: the user settings in configDir (CLAUDE_CONFIG_DIR, or
// ~/.claude), then the repo's shared .claude/settings.json and its project-local .claude/settings.local.json in the
// host working tree, which a clone lacks when they are untracked.
func ClaudeSettingsFiles(configDir, root string) []string {
	return []string{
		filepath.Join(configDir, "settings.json"),
		filepath.Join(root, ".claude", "settings.json"),
		filepath.Join(root, ".claude", "settings.local.json"),
	}
}

// claudeAttributionKeys are the attribution object's keys (Claude Code settings reference, attribution.*): two
// strings and a boolean. No other key of the object is carried.
var claudeAttributionKeys = map[string]bool{"commit": true, "pr": true, "sessionUrl": false}

// ClaudeAttribution is the --settings JSON that carries the host's commit-attribution rule into a claude session: the
// keys attribution and includeCoAuthoredBy from files (ClaudeSettingsFiles), and no other key, so a host file's hooks,
// permissions or status line never reach the session. A later file's value wins, as in Claude Code: includeCoAuthoredBy
// whole, attribution key by key when both are objects, and false or an object replaces the other whole. The session's
// claude then applies its own rule between the two keys. "" when no file sets either: the session is left alone.
//
// A missing file sets nothing. A file that is not a JSON object, or whose value for either key has the wrong type, is
// skipped and named in skipped, as claude -p skips a broken settings file. err is a file that could not be read.
func ClaudeAttribution(files []string) (settings string, skipped []string, err error) {
	var include *bool
	var attribution any // false or map[string]any; nil while unset
	for _, f := range files {
		b, rerr := os.ReadFile(f)
		if errors.Is(rerr, fs.ErrNotExist) {
			continue
		}
		if rerr != nil {
			return "", nil, rerr
		}
		inc, attr, ok := readClaudeAttribution(b)
		if !ok {
			skipped = append(skipped, f)
			continue
		}
		if inc != nil {
			include = inc
		}
		attribution = mergeAttribution(attribution, attr)
	}
	out := map[string]any{}
	if include != nil {
		out["includeCoAuthoredBy"] = *include
	}
	if attribution != nil {
		out["attribution"] = attribution
	}
	if len(out) == 0 {
		return "", skipped, nil
	}
	b, err := json.Marshal(out)
	return string(b), skipped, err
}

// readClaudeAttribution reads the two keys from one settings file: includeCoAuthoredBy, and attribution as false or
// an object of its known keys. ok is false for a file that is not a JSON object or holds either key with a wrong type.
func readClaudeAttribution(b []byte) (include *bool, attribution any, ok bool) {
	doc, ok := decode[map[string]json.RawMessage](b)
	if !ok {
		return nil, nil, false
	}
	if raw, set := doc["includeCoAuthoredBy"]; set {
		v, valid := decode[bool](raw)
		if !valid {
			return nil, nil, false
		}
		include = &v
	}
	if raw, set := doc["attribution"]; set {
		if attribution, ok = readAttribution(raw); !ok {
			return nil, nil, false
		}
	}
	return include, attribution, true
}

// readAttribution is attribution's value: false, or an object of its known keys with their types. ok is false for any
// other value; true is not one the key takes.
func readAttribution(raw json.RawMessage) (attribution any, ok bool) {
	if on, isBool := decode[bool](raw); isBool {
		return false, !on
	}
	obj, ok := decode[map[string]json.RawMessage](raw)
	if !ok {
		return nil, false
	}
	keys := map[string]any{}
	for k, isString := range claudeAttributionKeys {
		r, set := obj[k]
		if !set {
			continue
		}
		var v any
		if isString {
			v, ok = decode[string](r)
		} else {
			v, ok = decode[bool](r)
		}
		if !ok {
			return nil, false
		}
		keys[k] = v
	}
	return keys, true
}

// decode is raw as a T; false for JSON null, which json.Unmarshal accepts for any type, or a value of another type.
func decode[T any](raw json.RawMessage) (T, bool) {
	var v T
	if string(bytes.TrimSpace(raw)) == "null" || json.Unmarshal(raw, &v) != nil {
		return v, false
	}
	return v, true
}

// mergeAttribution lays next over prev: two objects merge key by key with next's values winning; otherwise next, when
// set, replaces prev.
func mergeAttribution(prev, next any) any {
	n, nObj := next.(map[string]any)
	p, pObj := prev.(map[string]any)
	switch {
	case next == nil:
		return prev
	case nObj && pObj:
		out := maps.Clone(p)
		maps.Copy(out, n)
		return out
	}
	return next
}

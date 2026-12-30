package mcpgw

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"slices"
	"unicode/utf8"

	"github.com/jpease/emu/internal/sys"
)

// Limits on what a tool definition may carry into a session (design 6.2).
const (
	maxDescription = 2 << 10
	maxTitle       = 256
	maxSchemaStr   = 512
	maxSchemaDepth = 16
	maxSchemaBytes = 16 << 10
)

// keptToolKeys are the members of a tool definition the gateway passes on; icons, _meta and anything a later
// revision adds are dropped.
var keptToolKeys = map[string]bool{
	"name": true, "title": true, "description": true, "inputSchema": true, "outputSchema": true, "annotations": true,
}

// CleanTool is t as the gateway shows it to a session: only keptToolKeys, the description and title cleaned of
// characters a terminal or a model would read as something else and cut, every string in the schemas and annotations
// cleaned and cut to 512 bytes. It refuses a tool without a name, a schema key that cleaning would change, a schema
// nested deeper than 16 levels, and a result larger than 16 KiB, all of which hide the tool.
func CleanTool(t *Object) (*Object, error) {
	if t == nil {
		return nil, errors.New("a tool is not an object")
	}
	out := &Object{}
	for i, k := range t.Keys {
		if !keptToolKeys[k] {
			continue
		}
		v := t.Vals[i]
		switch k {
		case "name":
			if s, ok := v.(string); !ok || s == "" || sys.SanitizeLine(s) != s {
				return nil, errors.New("a tool's name is missing or holds control characters")
			}
		case "description":
			v = cut(sys.Sanitize(str(v)), maxDescription)
		case "title":
			v = cut(sys.SanitizeLine(str(v)), maxTitle)
		default:
			c, err := cleanSchema(v, 0)
			if err != nil {
				return nil, err
			}
			v = c
		}
		out.Keys, out.Vals = append(out.Keys, k), append(out.Vals, v)
	}
	if _, ok := out.Get("name"); !ok {
		return nil, errors.New("a tool has no name")
	}
	if len(Encode(out)) > maxSchemaBytes {
		return nil, errors.New("a tool's definition is larger than 16 KiB")
	}
	return out, nil
}

func cleanSchema(v any, depth int) (any, error) {
	if depth > maxSchemaDepth {
		return nil, errors.New("a tool's schema nests deeper than 16 levels")
	}
	switch t := v.(type) {
	case string:
		return cut(sys.Sanitize(t), maxSchemaStr), nil
	case []any:
		out := make([]any, len(t))
		for i, x := range t {
			c, err := cleanSchema(x, depth+1)
			if err != nil {
				return nil, err
			}
			out[i] = c
		}
		return out, nil
	case *Object:
		out := &Object{}
		for i, k := range t.Keys {
			if sys.SanitizeLine(k) != k || len(k) > maxSchemaStr {
				return nil, errors.New("a tool's schema has a key with control characters or longer than 512 bytes")
			}
			c, err := cleanSchema(t.Vals[i], depth+1)
			if err != nil {
				return nil, err
			}
			out.Keys, out.Vals = append(out.Keys, k), append(out.Vals, c)
		}
		return out, nil
	}
	return v, nil
}

// cut is s cut to at most n bytes on a rune boundary.
func cut(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// DefinitionHash is the hex SHA-256 of a cleaned tool definition as Encode writes it: what the owner approves and
// the audit log records.
func DefinitionHash(clean *Object) string {
	h := sha256.Sum256(Encode(clean))
	return hex.EncodeToString(h[:])
}

// SchemaProps are the top-level property names a cleaned tool's inputSchema declares.
func SchemaProps(clean *Object) []string {
	s, _ := clean.Get("inputSchema")
	p, _ := obj(s).Get("properties")
	if o := obj(p); o != nil {
		return append([]string(nil), o.Keys...)
	}
	return nil
}

// toolVerdict is what filtering decided for one tool of a tools/list result.
type toolVerdict struct {
	Name    string `json:"name"`
	Hash    string `json:"hash,omitempty"`
	Outcome string `json:"outcome"` // kept, hidden, changed, unapproved, invalid
}

// mergeVerdicts adds add to verdicts, one per tool, the latest winning. Only tools policy names get a verdict, so
// this bounds an audit line however many lists a stream carries.
func mergeVerdicts(verdicts []toolVerdict, add ...toolVerdict) []toolVerdict {
	for _, v := range add {
		if i := slices.IndexFunc(verdicts, func(x toolVerdict) bool { return x.Name == v.Name }); i >= 0 {
			verdicts[i] = v
		} else {
			verdicts = append(verdicts, v)
		}
	}
	return verdicts
}

// filterTools keeps the tools of a result's tool list that policy lists and the owner approved with the same hash,
// cleaned, in the server's order. It records every listed tool's hash in seen and returns a verdict per tool.
func filterTools(s *Server, result *Object, seen map[string]string) []toolVerdict {
	v, _ := result.Get("tools")
	tools, _ := v.([]any)
	kept := []any{}
	var verdicts []toolVerdict
	for _, x := range tools {
		t := obj(x)
		name, _ := t.Get("name")
		n := str(name)
		if s.Class(n) == ClassHidden {
			continue
		}
		c, err := CleanTool(t)
		if err != nil {
			seen[n] = ""
			verdicts = mergeVerdicts(verdicts, toolVerdict{Name: cut(sys.SanitizeLine(n), 64), Outcome: "invalid"})
			continue
		}
		h := DefinitionHash(c)
		seen[n] = h
		a, ok := s.Approved[n]
		switch {
		case !ok:
			verdicts = mergeVerdicts(verdicts, toolVerdict{n, h, "unapproved"})
		case a.Hash != h:
			verdicts = mergeVerdicts(verdicts, toolVerdict{n, h, "changed"})
		default:
			verdicts = mergeVerdicts(verdicts, toolVerdict{n, h, "kept"})
			kept = append(kept, c)
		}
	}
	result.Set("tools", kept)
	return verdicts
}

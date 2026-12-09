package mcpgw

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// maxDepth bounds how deeply a message may nest.
const maxDepth = 64

// Object is a JSON object with its keys in received order. Values are *Object, []any, string, json.Number (the
// literal as sent), bool or nil. Decode refuses two keys that are equal or equal under case folding, so every
// decoder, first-wins, last-wins or case-insensitive, reads one value per name (design 6.1).
type Object struct {
	Keys []string
	Vals []any
}

// Get is o's value under exactly name, and whether o has it.
func (o *Object) Get(name string) (any, bool) {
	if o == nil {
		return nil, false
	}
	if i := slices.Index(o.Keys, name); i >= 0 {
		return o.Vals[i], true
	}
	return nil, false
}

// Set replaces name's value, or appends it.
func (o *Object) Set(name string, v any) {
	if i := slices.Index(o.Keys, name); i >= 0 {
		o.Vals[i] = v
		return
	}
	o.Keys, o.Vals = append(o.Keys, name), append(o.Vals, v)
}

// Delete removes name; a nil o has nothing to remove.
func (o *Object) Delete(name string) {
	if o == nil {
		return
	}
	if i := slices.Index(o.Keys, name); i >= 0 {
		o.Keys = slices.Delete(o.Keys, i, i+1)
		o.Vals = slices.Delete(o.Vals, i, i+1)
	}
}

// field is o's value under name. A key that equals name only under case folding is refused: a server that matches
// names without regard to case (Go's encoding/json does) would read it where the gateway reads nothing.
func (o *Object) field(name string) (any, bool, error) {
	if o == nil {
		return nil, false, nil
	}
	for i, k := range o.Keys {
		if k == name {
			return o.Vals[i], true, nil
		}
		if strings.EqualFold(k, name) {
			return nil, false, fmt.Errorf("the field %s is spelled %s", name, quote(k))
		}
	}
	return nil, false, nil
}

// Decode parses b, which must be one JSON value in UTF-8 with no lone surrogate escape, no object holding two keys
// equal under case folding, and no nesting beyond maxDepth. Numbers keep their literal text and strings are kept
// whole, so Encode of the result is the message the gateway checked.
func Decode(b []byte) (any, error) {
	if !utf8.Valid(b) {
		return nil, errors.New("the message is not UTF-8")
	}
	if err := checkSurrogates(b); err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	tok, err := dec.Token()
	if err != nil {
		return nil, fmt.Errorf("the message is not JSON: %w", err)
	}
	v, err := decodeValue(dec, tok, 0)
	if err != nil {
		return nil, err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("the message holds more than one JSON value")
	}
	return v, nil
}

func decodeValue(dec *json.Decoder, tok json.Token, depth int) (any, error) {
	d, ok := tok.(json.Delim)
	if !ok {
		return tok, nil
	}
	if depth >= maxDepth {
		return nil, fmt.Errorf("the message nests deeper than %d levels", maxDepth)
	}
	switch d {
	case '{':
		return decodeObject(dec, depth+1)
	case '[':
		return decodeArray(dec, depth+1)
	}
	return nil, fmt.Errorf("the message is not JSON: unexpected %v", d)
}

func decodeObject(dec *json.Decoder, depth int) (*Object, error) {
	o := &Object{}
	seen := map[string]bool{}
	for {
		tok, err := dec.Token()
		if err != nil {
			return nil, fmt.Errorf("the message is not JSON: %w", err)
		}
		if d, ok := tok.(json.Delim); ok && d == '}' {
			return o, nil
		}
		k, ok := tok.(string)
		if !ok {
			return nil, errors.New("the message is not JSON: an object key is not a string")
		}
		f := foldKey(k)
		if seen[f] {
			return nil, fmt.Errorf("the key %s appears twice in one object (names compared without case)", quote(k))
		}
		seen[f] = true
		if tok, err = dec.Token(); err != nil {
			return nil, fmt.Errorf("the message is not JSON: %w", err)
		}
		v, err := decodeValue(dec, tok, depth)
		if err != nil {
			return nil, err
		}
		o.Keys, o.Vals = append(o.Keys, k), append(o.Vals, v)
	}
}

func decodeArray(dec *json.Decoder, depth int) ([]any, error) {
	a := []any{}
	for {
		tok, err := dec.Token()
		if err != nil {
			return nil, fmt.Errorf("the message is not JSON: %w", err)
		}
		if d, ok := tok.(json.Delim); ok && d == ']' {
			return a, nil
		}
		v, err := decodeValue(dec, tok, depth)
		if err != nil {
			return nil, err
		}
		a = append(a, v)
	}
}

// foldKey maps every key that strings.EqualFold matches to one string: the simple case folding Go's encoding/json
// uses to match a field (so "ſ" and "s", "K" and the Kelvin sign, fold together).
func foldKey(k string) string {
	var b strings.Builder
	for _, r := range k {
		b.WriteRune(minFold(r))
	}
	return b.String()
}

// minFold is the smallest rune in r's case-folding orbit.
func minFold(r rune) rune {
	m := r
	for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
		m = min(m, f)
	}
	return m
}

// checkSurrogates refuses a \u escape of a UTF-16 surrogate that is not one half of a pair: encoding/json turns it
// into U+FFFD, where another decoder may keep or refuse it.
func checkSurrogates(b []byte) error {
	for i := 0; i < len(b); i++ {
		if b[i] != '\\' || i+1 >= len(b) {
			continue
		}
		if b[i+1] != 'u' {
			i++ // skip the escaped character, which may be a backslash
			continue
		}
		r, ok := hex4(b, i+2)
		if !ok {
			return nil // the decoder reports the bad escape
		}
		n, err := surrogateLen(b, i, r)
		if err != nil {
			return err
		}
		i += n - 1
	}
	return nil
}

// surrogateLen is the length of the \u escape at b[i] with value r, with its low half when r is a high surrogate.
func surrogateLen(b []byte, i int, r rune) (int, error) {
	lone := errors.New("the message holds a lone surrogate escape")
	switch {
	case r >= 0xd800 && r < 0xdc00:
		lo, ok := hex4(b, i+8)
		if i+7 >= len(b) || b[i+6] != '\\' || b[i+7] != 'u' || !ok || lo < 0xdc00 || lo >= 0xe000 {
			return 0, lone
		}
		return 12, nil
	case r >= 0xdc00 && r < 0xe000:
		return 0, lone
	}
	return 6, nil
}

func hex4(b []byte, at int) (rune, bool) {
	if at+4 > len(b) {
		return 0, false
	}
	n, err := strconv.ParseUint(string(b[at:at+4]), 16, 16)
	return rune(n), err == nil
}

// Encode writes v as JSON: keys in their order, numbers as their literal text, strings escaped by encoding/json
// without HTML escaping.
func Encode(v any) []byte {
	var b bytes.Buffer
	encode(&b, v, false)
	return b.Bytes()
}

// Canonical writes v as Encode does with every object's keys sorted: the form queue IDs hash.
func Canonical(v any) []byte {
	var b bytes.Buffer
	encode(&b, v, true)
	return b.Bytes()
}

// Raw is JSON text that Encode writes unchanged: emu mcp file sends a queued call's stored arguments byte for byte.
// Its caller has decoded it strictly first.
type Raw []byte

func encode(b *bytes.Buffer, v any, sorted bool) {
	switch t := v.(type) {
	case nil:
		b.WriteString("null")
	case Raw:
		b.Write(t)
	case bool:
		b.WriteString(strconv.FormatBool(t))
	case json.Number:
		b.WriteString(string(t))
	case string:
		encodeString(b, t)
	case []any:
		b.WriteByte('[')
		for i, x := range t {
			if i > 0 {
				b.WriteByte(',')
			}
			encode(b, x, sorted)
		}
		b.WriteByte(']')
	case *Object:
		encodeObject(b, t, sorted)
	default:
		panic(fmt.Sprintf("mcpgw: cannot encode %T", v))
	}
}

func encodeObject(b *bytes.Buffer, o *Object, sorted bool) {
	order := make([]int, len(o.Keys))
	for i := range order {
		order[i] = i
	}
	if sorted {
		slices.SortFunc(order, func(x, y int) int { return strings.Compare(o.Keys[x], o.Keys[y]) })
	}
	b.WriteByte('{')
	for n, i := range order {
		if n > 0 {
			b.WriteByte(',')
		}
		encodeString(b, o.Keys[i])
		b.WriteByte(':')
		encode(b, o.Vals[i], sorted)
	}
	b.WriteByte('}')
}

func encodeString(b *bytes.Buffer, s string) {
	enc := json.NewEncoder(b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s) // a valid UTF-8 string always encodes
	b.Truncate(b.Len() - 1)
}

// quote is s for a refusal message: quoted and cut to 64 bytes.
func quote(s string) string {
	if len(s) > 64 {
		s = s[:64] + "..."
	}
	return strconv.Quote(s)
}

// decodeObj is b decoded as one object, nil when it is not.
func decodeObj(b []byte) *Object {
	v, err := Decode(b)
	if err != nil {
		return nil
	}
	return obj(v)
}

// obj and str are v as an object or a string, nil or "" when it is something else.
func obj(v any) *Object {
	o, _ := v.(*Object)
	return o
}

func str(v any) string {
	s, _ := v.(string)
	return s
}

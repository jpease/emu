package sys

import (
	"encoding/json"
	"io"
)

// WriteJSON writes v to w as one indented JSON document and a newline. HTML characters are left as they are: the
// output is for scripts, not pages.
func WriteJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

// TakeFlag removes every occurrence of the valueless flag name from args and reports whether there was one.
func TakeFlag(args []string, name string) (rest []string, found bool) {
	rest = make([]string, 0, len(args))
	for _, a := range args {
		if a == name {
			found = true
			continue
		}
		rest = append(rest, a)
	}
	return rest, found
}

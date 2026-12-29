package keyproxy

import (
	"bytes"
	"io"
	"strings"
	"testing"
	"testing/iotest"
)

// ReplaceStream matches strings.ReplaceAll wherever the read boundaries fall, and stops at its limit.
func TestReplaceStream(t *testing.T) {
	from, to := "https://registry.npmjs.org/", "http://emu-goproxy:3150/npm/"
	long := strings.Repeat("x", 70<<10) + from + strings.Repeat(from+"y", 3) + strings.Repeat("z", 64<<10-5) + from[:10]
	for name, in := range map[string]string{
		"empty": "", "none": "no match here", "one": from, "edges": from + "a" + from, "long": long,
		"partial at the end": "abc" + from[:len(from)-1],
	} {
		for rname, wrap := range map[string]func(io.Reader) io.Reader{
			"whole": func(r io.Reader) io.Reader { return r }, "bytewise": iotest.OneByteReader, "halves": iotest.HalfReader,
		} {
			var out bytes.Buffer
			n, err := ReplaceStream(&out, wrap(strings.NewReader(in)), []byte(from), []byte(to), 1<<30)
			if want := strings.ReplaceAll(in, from, to); err != nil || out.String() != want || n != int64(len(in)) {
				t.Errorf("%s/%s: err %v, n %d, out matches %v", name, rname, err, n, out.String() == want)
			}
		}
	}
	var out bytes.Buffer
	if n, err := ReplaceStream(&out, strings.NewReader(strings.Repeat("a", 1000)), []byte(from), []byte(to), 11); err != nil || n != 11 {
		t.Errorf("limit: n %d, err %v, want 11", n, err)
	}
}

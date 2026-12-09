package sys

import (
	"bytes"
	"reflect"
	"testing"
)

func TestTakeFlag(t *testing.T) {
	rest, found := TakeFlag([]string{"5", "--json", "x"}, "--json")
	if !found || !reflect.DeepEqual(rest, []string{"5", "x"}) {
		t.Errorf("TakeFlag = %q, %v", rest, found)
	}
	if rest, found = TakeFlag(nil, "--json"); found || rest == nil || len(rest) != 0 {
		t.Errorf("TakeFlag(nil) = %#v, %v", rest, found)
	}
}

func TestWriteJSONKeepsHTMLAndEndsInNewline(t *testing.T) {
	var b bytes.Buffer
	if err := WriteJSON(&b, map[string]string{"u": "a&b<c>"}); err != nil {
		t.Fatal(err)
	}
	if want := "{\n  \"u\": \"a&b<c>\"\n}\n"; b.String() != want {
		t.Errorf("got %q, want %q", b.String(), want)
	}
}

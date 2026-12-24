package emu

import (
	"slices"
	"strings"
	"testing"
)

func TestParseRunPublish(t *testing.T) {
	t.Parallel()
	o, err := ParseRun([]string{"--publish", "3000", "shell", "--publish", "8080"})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(o.Publish, []int{3000, 8080}) || !o.Given["--publish"] {
		t.Errorf("Publish %v, given %v", o.Publish, o.Given)
	}
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"--publish", "0", "shell"}, "--publish needs a TCP port"},
		{[]string{"--publish", "70000", "shell"}, "--publish needs a TCP port"},
		{[]string{"--publish", "127.0.0.1:3000", "shell"}, "--publish needs a TCP port"},
		{[]string{"--publish", "3000", "--publish", "3000", "shell"}, "--publish 3000 is given twice"},
		{[]string{"shell", "--publish"}, "--publish needs a value"},
	} {
		if _, err := ParseRun(tc.args); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%q: err %v, want %q", tc.args, err, tc.want)
		}
	}
}

package sys

import "testing"

func TestLogDirXDG(t *testing.T) {
	for _, c := range []struct{ xdg, want string }{
		{"/x/state", "/x/state"},
		{"", "/home/u/.local/state"},
		{"relative", "/home/u/.local/state"},
	} {
		if got := logDir(c.xdg, "/home/u"); got != c.want {
			t.Errorf("logDir(%q) = %q, want %q", c.xdg, got, c.want)
		}
	}
}

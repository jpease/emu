package docker

import "testing"

func TestVerifiedRoundTrip(t *testing.T) {
	dir := t.TempDir()
	if _, ok := ReadVerified(dir); ok {
		t.Fatal("empty state dir has a record")
	}
	want := Verified{DockerVersion: "29.9.3", Assets: "abc"}
	if err := WriteVerified(dir, want); err != nil {
		t.Fatal(err)
	}
	if got, ok := ReadVerified(dir); !ok || got != want {
		t.Errorf("read %v, %v", got, ok)
	}
}

func TestVersionNote(t *testing.T) {
	rec := Verified{DockerVersion: "29.9.3"}
	for _, c := range []struct {
		rec      Verified
		recorded bool
		running  string
		want     string
	}{
		{rec, true, "29.9.3", ""},
		{rec, true, "30.0.0", "Docker 30.0.0 has not been through just integration"},
		{Verified{}, false, "29.9.3", "Docker 29.9.3 has not been through just integration"},
		{rec, true, "", ""},
	} {
		if got := versionNote(c.rec, c.recorded, c.running); got != c.want {
			t.Errorf("versionNote(%v, %v, %q) = %q, want %q", c.rec, c.recorded, c.running, got, c.want)
		}
	}
}

package sys

import (
	"bytes"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestParseSize(t *testing.T) {
	for in, want := range map[string]Size{
		"8g": 8 * GiB, "10G": 10 * GiB, "6144m": 6144 * MiB, "512M": 512 * MiB, "512": 512 * MiB, "2t": 2 * TiB, "1T": TiB,
	} {
		if got, err := ParseSize(in); err != nil || got != want {
			t.Errorf("ParseSize(%q) = %d, %v; want %d", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "g", "0", "0g", "-1g", "+1g", "1.5g", "8gb", "8k", " 8g", "99999999t"} {
		if got, err := ParseSize(bad); err == nil {
			t.Errorf("ParseSize(%q) = %d, want an error", bad, got)
		}
	}
}

func TestSizeString(t *testing.T) {
	for z, want := range map[Size]string{10 * GiB: "10g", 1536 * MiB: "1536m", 9871*MiB + 5: "9871m", 0: "0g"} {
		if got := z.String(); got != want {
			t.Errorf("Size(%d).String() = %q, want %q", z, got, want)
		}
	}
}

func TestSizeShort(t *testing.T) {
	for z, want := range map[Size]string{
		0:            "0k",
		1:            "1k",
		3368:         "4k",
		1024:         "1k",
		1025:         "2k",
		MiB - 1:      "1024k",
		MiB:          "1m",
		9871*MiB + 5: "9871m",
		10 * GiB:     "10g",
		1536 * MiB:   "1536m",
	} {
		if got := z.Short(); got != want {
			t.Errorf("Size(%d).Short() = %q, want %q", z, got, want)
		}
	}
}

func fixedFree(z Size, err error) func() (Size, error) {
	return func() (Size, error) { return z, err }
}

func TestDiskProbeCheck(t *testing.T) {
	floor := 10 * GiB
	cases := []struct {
		name string
		free func() (Size, error)
		ok   bool
	}{
		{"above", fixedFree(11*GiB, nil), true},
		{"at the floor", fixedFree(floor, nil), true},
		{"below", fixedFree(floor-1, nil), false},
		{"probe fails", fixedFree(0, errors.New("no proxy")), false},
	}
	for _, c := range cases {
		err := DiskProbe{Where: "disk", Free: c.free}.Check(floor)
		if (err == nil) != c.ok {
			t.Errorf("%s: check = %v, want ok=%v", c.name, err, c.ok)
		}
	}
}

// A start needs the floor plus SessionHeadroom for each live session and the new one; the refusal names the free space,
// the floor and the live sessions.
func TestDiskProbeCheckStart(t *testing.T) {
	for _, c := range []struct {
		name string
		free func() (Size, error)
		live int
		want []string // nil: the start is allowed
	}{
		{"none live, enough", fixedFree(14*GiB, nil), 0, nil},
		{"none live, short", fixedFree(14*GiB-1, nil), 0, []string{"disk has 14335m free", "14g", "--min-free 10g", "no live session"}},
		{"two live, enough", fixedFree(22*GiB, nil), 2, nil},
		{"two live, short", fixedFree(21*GiB, nil), 2, []string{"disk has 21g free", "22g", "--min-free 10g", "2 live sessions"}},
		{"one live, short", fixedFree(17*GiB, nil), 1, []string{"18g", "1 live session\n"}},
		{"probe fails", fixedFree(0, errors.New("no proxy")), 0, []string{"cannot measure free space on disk: no proxy"}},
	} {
		err := DiskProbe{Where: "disk", Free: c.free}.CheckStart(10*GiB, c.live)
		if (err == nil) != (c.want == nil) {
			t.Errorf("%s: %v; want allowed %v", c.name, err, c.want == nil)
			continue
		}
		for _, w := range c.want {
			if !strings.Contains(err.Error(), w) {
				t.Errorf("%s: %q does not say %q", c.name, err, w)
			}
		}
	}
}

// A reading below the floor is low; a failed reading is skipped, not low, until the bound.
func TestFloorWatchLow(t *testing.T) {
	type reading struct {
		z   Size
		err error
	}
	seq := []reading{{20 * GiB, nil}, {0, errors.New("proxy restarting")}, {11 * GiB, nil}, {9 * GiB, nil}}
	i := 0
	w := FloorWatch{Probe: DiskProbe{Where: "disk", Free: func() (Size, error) {
		r := seq[i]
		i++
		return r.z, r.err
	}}, Floor: 10 * GiB}
	var low []bool
	for range seq {
		_, l := w.Low()
		low = append(low, l)
	}
	if want := []bool{false, false, false, true}; !slices.Equal(low, want) {
		t.Errorf("Low = %v, want %v", low, want)
	}
}

// Failed readings are skipped for UnmeasuredBound, then count as a breach until a reading succeeds.
func TestFloorWatchEscalatesAfterRepeatedFailures(t *testing.T) {
	now := time.Unix(1000, 0)
	err := errors.New("proxy down")
	w := FloorWatch{Probe: DiskProbe{Where: "disk", Free: func() (Size, error) {
		if err != nil {
			return 0, err
		}
		return 20 * GiB, nil
	}}, Floor: 10 * GiB, Now: func() time.Time { return now }}
	if _, low := w.Low(); low {
		t.Fatal("first failure is a breach")
	}
	now = now.Add(UnmeasuredBound - time.Second)
	if _, low := w.Low(); low {
		t.Fatal("failure before the bound is a breach")
	}
	now = now.Add(time.Second)
	if _, low := w.Low(); !low {
		t.Fatal("failures for the bound are not a breach")
	}
	if got, want := w.Reason(0), "free space unmeasured for 30s"; got != want {
		t.Errorf("Reason = %q, want %q", got, want)
	}
	err = nil
	if _, low := w.Low(); low {
		t.Error("a good reading is still a breach")
	}
	err = errors.New("again")
	if _, low := w.Low(); low {
		t.Error("the run of failures was not reset by the good reading")
	}
}

func TestImportBudget(t *testing.T) {
	cases := []struct{ tmp, repo, want Size }{
		{50 * GiB, 50 * GiB, 20 * GiB},
		{100 * GiB, 30 * GiB, 10 * GiB}, // the fuller volume bounds it
		{10 * GiB, 100 * GiB, 0},
		{5 * GiB, 100 * GiB, -5 * GiB / 2},
	}
	for _, c := range cases {
		if got := ImportBudget(c.tmp, c.repo, 10*GiB); got != c.want {
			t.Errorf("importBudget(%s, %s) = %d, want %d", c.tmp, c.repo, got, c.want)
		}
	}
}

func TestCappedWriter(t *testing.T) {
	var b bytes.Buffer
	w := &CappedWriter{W: &b, Left: 5}
	if n, err := w.Write([]byte("abc")); n != 3 || err != nil || w.Over {
		t.Fatalf("write within the cap = %d, %v, over=%v", n, err, w.Over)
	}
	if n, err := w.Write([]byte("def")); n != 0 || err == nil || !w.Over {
		t.Errorf("write past the cap = %d, %v, over=%v; want an error", n, err, w.Over)
	}
	if b.String() != "abc" {
		t.Errorf("wrote %q past the cap", b.String())
	}
}

// A refusal for too little free space names the report that says what to free.
func TestDiskRefusalsNameEmuDisk(t *testing.T) {
	p := DiskProbe{Where: "the disk", Free: func() (Size, error) { return GiB, nil }}
	for _, err := range []error{p.Check(10 * GiB), p.CheckStart(10*GiB, 0)} {
		if err == nil || !strings.Contains(err.Error(), "\n  try: emu disk") {
			t.Errorf("refusal %v names no command", err)
		}
	}
}

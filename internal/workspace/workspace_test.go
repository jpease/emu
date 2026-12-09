package workspace

import (
	"reflect"
	"testing"
	"time"

	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
)

func TestParseRecord(t *testing.T) {
	for _, tc := range []struct {
		in string
		ok bool
	}{
		{`{"repo":"/r","lastUsed":"2026-01-02T03:04:05Z"}`, true},
		{`{"repo":"r","lastUsed":"2026-01-02T03:04:05Z"}`, false},
		{`{"repo":"/r"}`, false},
		{`not json`, false},
	} {
		if _, err := parseRecord([]byte(tc.in)); (err == nil) != tc.ok {
			t.Errorf("parseRecord(%s) err = %v, want ok=%v", tc.in, err, tc.ok)
		}
	}
}

func TestWithRecord(t *testing.T) {
	created, used := time.Unix(100, 0), time.Unix(200, 0)
	w := Info{Repo: "/label", LastUsed: created}
	if got := w.withRecord(wsRecord{}, false); got != w {
		t.Errorf("no record changed %+v to %+v", w, got)
	}
	got := w.withRecord(wsRecord{Repo: "/recorded", LastUsed: used}, true)
	if got.Repo != "/recorded" || !got.LastUsed.Equal(used) {
		t.Errorf("withRecord = %+v", got)
	}
	// A volume recreated (--fresh) after the record keeps its newer date.
	if got := (Info{LastUsed: used}).withRecord(wsRecord{Repo: "/r", LastUsed: created}, true); !got.LastUsed.Equal(used) {
		t.Errorf("older record replaced the date: %+v", got)
	}
}

func TestWithRecords(t *testing.T) {
	a, b := repo.SlugFor("/r/a"), repo.SlugFor("/r/b")
	recs := map[repo.Slug]wsRecord{a: {Repo: "/r/a", LastUsed: time.Unix(200, 0)}}
	for _, tc := range []struct {
		name string
		ws   []Info
		want []Info
	}{
		{"none", nil, []Info{}},
		{"recorded and not", []Info{{Slug: a}, {Slug: b, Repo: "/label"}},
			[]Info{{Slug: a, Repo: "/r/a", LastUsed: time.Unix(200, 0)}, {Slug: b, Repo: "/label"}}},
	} {
		if got := WithRecords(tc.ws, recs); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: withRecords = %+v, want %+v", tc.name, got, tc.want)
		}
	}
}

func TestRecordSlug(t *testing.T) {
	s := repo.SlugFor("/r/a")
	for _, tc := range []struct {
		name string
		want repo.Slug
		ok   bool
	}{
		{s.String() + ".json", s, true},
		{s.String(), repo.Slug{}, false},
		{s.String() + ".1234.tmp", repo.Slug{}, false},
		{"junk.json", repo.Slug{}, false},
	} {
		if got, ok := recordSlug(tc.name); ok != tc.ok || (ok && got != tc.want) {
			t.Errorf("recordSlug(%q) = %v, %v; want %v, %v", tc.name, got, ok, tc.want, tc.ok)
		}
	}
}

func TestReclaimed(t *testing.T) {
	if got := Reclaimed([]Info{{Size: sys.GiB, Sized: true}, {Size: sys.GiB, Sized: true}}); got != "2g" {
		t.Errorf("reclaimed = %q", got)
	}
	if got := Reclaimed([]Info{{Size: sys.GiB, Sized: true}, {}}); got != "at least 1g" {
		t.Errorf("reclaimed with an unmeasured workspace = %q", got)
	}
}

func TestSizeTextSmall(t *testing.T) {
	small := Info{Size: 3368, Sized: true}
	if got := small.SizeText(); got != "4k" {
		t.Errorf("sizeText = %q, want 4k", got)
	}
	if got := Reclaimed([]Info{small, {Size: 700 * 1024, Sized: true}}); got != "704k" {
		t.Errorf("reclaimed = %q, want 704k", got)
	}
	if got := Reclaimed([]Info{small, {}}); got != "at least 4k" {
		t.Errorf("reclaimed with an unmeasured workspace = %q", got)
	}
}

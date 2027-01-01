package policy

import (
	"strings"
	"testing"
	"time"
)

// transcript_max_age is global only, takes days, is shown by policy show, and refuses a value that is no positive age.
func TestTranscriptMaxAge(t *testing.T) {
	p, err := ParsePolicy("p.toml", `transcript_max_age = "90d"`)
	if err != nil {
		t.Fatal(err)
	}
	if time.Duration(p.TranscriptMaxAge) != 90*24*time.Hour || p.TranscriptMaxAgeSetting() != (Effective{"transcript_max_age", "90d", FromGlobal}) {
		t.Errorf("transcript_max_age = %v, %+v", time.Duration(p.TranscriptMaxAge), p.TranscriptMaxAgeSetting())
	}
	if none, err := ParsePolicy("p.toml", ""); err != nil || none.TranscriptMaxAge != 0 {
		t.Errorf("unset: %v", err)
	}
	for _, text := range []string{
		`transcript_max_age = "0d"`, `transcript_max_age = "-1d"`, `transcript_max_age = "forever"`, `transcript_max_age = 30`,
		"[repo.\"/r\"]\ntranscript_max_age = \"30d\"",
	} {
		if _, err := ParsePolicy("p.toml", text); err == nil || !strings.Contains(err.Error(), "transcript_max_age") {
			t.Errorf("%q: err %v", text, err)
		}
	}
}

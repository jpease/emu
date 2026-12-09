package schedule

import (
	"slices"
	"strings"
	"testing"
)

func TestReapJobRunsEmuReapEveryTenSecondsFromLoad(t *testing.T) {
	j := ReapJob("/h/.local/bin/emu", "/usr/bin:/bin", []string{"HOME=/h", "EMU_STATE=/s", "EMU_TRACE=1", "EMU_PPROF=/p", "DOCKER_CONTEXT=desktop"}, "/l/emu-reap.log")
	if !slices.Equal(j.Argv, []string{"/h/.local/bin/emu", "reap"}) || j.Label != "com.emu.reap" {
		t.Fatalf("job = %+v", j)
	}
	if want := []string{"DOCKER_CONTEXT=desktop", "EMU_STATE=/s"}; !slices.Equal(j.Env, want) {
		t.Errorf("env = %v, want %v", j.Env, want)
	}
	p := j.Plist()
	for _, want := range []string{"<key>StartInterval</key>\n\t<integer>10</integer>", "<key>RunAtLoad</key>\n\t<true/>", "<key>PATH</key>\n\t\t<string>/usr/bin:/bin</string>"} {
		if !strings.Contains(p, want) {
			t.Errorf("plist lacks %q:\n%s", want, p)
		}
	}
	if strings.Contains(p, "ProcessType") {
		t.Errorf("the reaper must not be a Background process:\n%s", p)
	}
}

func TestAScheduleJobStaysABackgroundProcessThatDoesNotRunAtLoad(t *testing.T) {
	p := Job{Label: Label("n"), Argv: []string{"/e"}, When: When{At: "01:00"}, Path: "/bin", Log: "/l"}.plist()
	if !strings.Contains(p, "<key>ProcessType</key>\n\t<string>Background</string>") || !strings.Contains(p, "<key>RunAtLoad</key>\n\t<false/>") {
		t.Errorf("a schedule's plist changed:\n%s", p)
	}
}

func TestJobCheckedNamesTheFirstStringAPropertyListCannotCarry(t *testing.T) {
	if s := ReapJob("/e", "/bin", nil, "/l").Checked(); s != "" {
		t.Errorf("Checked = %q for a plain job", s)
	}
	if s := ReapJob("/e", "/bin", []string{"EMU_X=a\x01"}, "/l").Checked(); s != "EMU_X=a\x01" {
		t.Errorf("Checked = %q, want the bad variable", s)
	}
}

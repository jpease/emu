package hostprofile

import (
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/jpease/emu/internal/sys"
)

// checkProcs reports each of the tool's processes in the repo: confined when srt is among its ancestors and runs
// this profile's settings, a failure otherwise.
func checkProcs(t Tool, env Env, want Profile, in Input) []Finding {
	if in.ProcsErr != nil {
		return []Finding{{Warn, fmt.Sprintf("could not list processes, so a running %s was not checked: %v", t, in.ProcsErr)}}
	}
	byPID := map[int]Proc{}
	for _, p := range in.Procs {
		byPID[p.PID] = p
	}
	isTool := func(p Proc) bool { return len(p.Args) > 0 && filepath.Base(p.Args[0]) == t.String() }
	var out []Finding
	for _, p := range in.Procs {
		if !isTool(p) || hasToolAncestor(p, byPID, isTool) {
			continue
		}
		if p.Cwd != "" && !within(env.Repo, p.Cwd) {
			continue
		}
		where := "in this repo"
		if p.Cwd == "" {
			where = "(its directory could not be read)"
		}
		srt, ok := srtAncestor(p, byPID)
		switch {
		case !ok:
			out = append(out, Finding{Fail, fmt.Sprintf("%s (pid %d) runs %s outside srt: it was not started by `emu lead %s`, so none of the profile's limits apply to it. Stop it and start it again under the profile.\n%s",
				t, p.PID, where, t, sys.TryLine(fmt.Sprintf("emu lead %s %s", t, in.Repo)))})
		case want.Dir == "":
			out = append(out, Finding{Info, fmt.Sprintf("%s (pid %d) runs under srt (settings %s), and there is no profile to compare them with", t, p.PID, orNone(settingsOf(srt.Args)))})
		case !runsSettings(srt.Args, want.SRTPath()):
			out = append(out, Finding{Fail, fmt.Sprintf("%s (pid %d) runs under srt with settings %s, not the profile's %s", t, p.PID, orNone(settingsOf(srt.Args)), want.SRTPath())})
		default:
			out = append(out, Finding{Info, fmt.Sprintf("%s (pid %d) runs %s under the profile's srt settings", t, p.PID, where)})
		}
	}
	return out
}

func orNone(s string) string {
	if s == "" {
		return "(none given)"
	}
	return s
}

func within(root, dir string) bool {
	rel, err := filepath.Rel(root, dir)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func hasToolAncestor(p Proc, byPID map[int]Proc, isTool func(Proc) bool) bool {
	for i, pid := 0, p.PPID; i < 64; i++ {
		a, ok := byPID[pid]
		if !ok {
			return false
		}
		if isTool(a) {
			return true
		}
		pid = a.PPID
	}
	return false
}

// srtAncestor is the srt process that started p, if any: srt is a Node script, so it shows as `node .../srt ...`.
func srtAncestor(p Proc, byPID map[int]Proc) (Proc, bool) {
	for i, pid := 0, p.PPID; i < 64; i++ {
		a, ok := byPID[pid]
		if !ok {
			return Proc{}, false
		}
		if isSRT(a.Args) {
			return a, true
		}
		pid = a.PPID
	}
	return Proc{}, false
}

func isSRT(args []string) bool {
	for _, a := range args[:min(len(args), 2)] {
		if filepath.Base(a) == "srt" {
			return true
		}
	}
	return false
}

// settingsOf is the settings file an srt command line names.
func settingsOf(args []string) string {
	for i, a := range args {
		switch {
		case a == "--":
			return ""
		case (a == "--settings" || a == "-s") && i+1 < len(args):
			return args[i+1]
		case strings.HasPrefix(a, "--settings="):
			return strings.TrimPrefix(a, "--settings=")
		}
	}
	return ""
}

// runsSettings reports whether an srt command line, as ParsePS splits it, names the settings file path in one of
// the forms settingsOf reads. path is split as ps's line was, so one that holds spaces compares equal. The path has
// to end where the next option, or srt's "--", begins.
func runsSettings(args []string, path string) bool {
	want := strings.Fields(path)
	if len(want) == 0 {
		return false
	}
	for i, a := range args {
		var got []string
		switch {
		case a == "--":
			return false
		case a == "--settings" || a == "-s":
			got = args[i+1:]
		case strings.HasPrefix(a, "--settings="):
			got = append([]string{strings.TrimPrefix(a, "--settings=")}, args[i+1:]...)
		default:
			continue
		}
		return len(got) >= len(want) && slices.Equal(got[:len(want)], want) &&
			(len(got) == len(want) || strings.HasPrefix(got[len(want)], "-"))
	}
	return false
}

// IsHostTool reports whether p is one of the lead tools' processes: its command is claude, codex or omp.
func IsHostTool(p Proc) bool {
	if len(p.Args) == 0 {
		return false
	}
	for _, t := range Tools() {
		if filepath.Base(p.Args[0]) == t.String() {
			return true
		}
	}
	return false
}

// ParsePS reads the output of `ps -axo pid=,ppid=,command=`. ps joins the arguments with spaces, so an argument that
// holds a space is split: the checks read only the command and srt's --settings path, and runsSettings allows for a
// path that was split.
func ParsePS(text string) []Proc {
	var procs []Proc
	for _, line := range strings.Split(text, "\n") {
		f := strings.Fields(line)
		if len(f) < 3 {
			continue
		}
		pid, err1 := strconv.Atoi(f[0])
		ppid, err2 := strconv.Atoi(f[1])
		if err1 != nil || err2 != nil {
			continue
		}
		procs = append(procs, Proc{PID: pid, PPID: ppid, Args: f[2:]})
	}
	return procs
}

// ParseLsofCwd reads the output of `lsof -a -d cwd -Fpn`: a "p<pid>" line, then an "n<path>" line for it.
func ParseLsofCwd(text string) map[int]string {
	out := map[int]string{}
	pid := 0
	for _, line := range strings.Split(text, "\n") {
		switch {
		case strings.HasPrefix(line, "p"):
			pid, _ = strconv.Atoi(line[1:])
		case strings.HasPrefix(line, "n") && pid != 0:
			out[pid] = line[1:]
		}
	}
	return out
}

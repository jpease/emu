package workspace

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/repo"
)

func mustSlug(t *testing.T, s string) repo.Slug {
	t.Helper()
	sl, err := repo.ParseSlug(s)
	if err != nil {
		t.Fatal(err)
	}
	return sl
}

// The record API for land and send (their verbs come later) and start and cancel: every action carries its fields,
// the send keeps the text's length and SHA-256 and not the text, and emu log's read of the repo returns them in order
// with the sessions of the task's workspace and none of another repo's.
func TestTaskActionsAreRecordedAndReadWithTheirSessions(t *testing.T) {
	c := &config.Config{StateDir: t.TempDir()}
	parent := mustSlug(t, "proj-1a2b3c")
	name, err := repo.ParseTaskName("fix-login")
	if err != nil {
		t.Fatal(err)
	}
	tslug, err := repo.TaskSlug(parent, name, "abcdef")
	if err != nil {
		t.Fatal(err)
	}
	a := TaskAction{Root: repo.Path{Root: "/r/proj"}, Task: Task{Name: name, Parent: parent, Slug: tslug}, Surface: SurfaceControl}
	secret := "please rewrite the login page"

	NoteTaskStart(c, a, "claude", "opus", true, []int{187, 197})
	NoteSession(c, SessionEvent{Event: EventStart, Session: "emu-s1", Repo: "/r/proj", Slug: tslug.String()})
	NoteSession(c, SessionEvent{Event: EventStart, Session: "emu-other", Repo: "/r/other", Slug: "other-ffffff"})
	NoteTaskSend(c, a, secret, "main")
	NoteSession(c, SessionEvent{Event: EventEnd, Session: "emu-s1", Repo: "/r/proj", Slug: tslug.String()})
	a.Surface = ""
	NoteTaskLand(c, a, "id-1", "feat", "0123456789abcdef", LandMerge, "local-authentication", nil)
	NoteTaskCancel(c, a)

	evs, err := ReadRepoSessions(c, parent)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range evs {
		got = append(got, e.Event+"/"+e.Action+"/"+string(e.Surface)+"/"+e.Task)
	}
	want := "task/start/control/fix-login start///fix-login task/send/control/fix-login end///fix-login task/land/terminal/fix-login task/cancel/terminal/fix-login"
	if strings.Join(got, " ") != want {
		t.Fatalf("events\n got %v\nwant %s", got, want)
	}
	send, land := evs[2], evs[4]
	if send.SendBytes == nil || *send.SendBytes != len(secret) || len(send.SendSHA256) != 64 || send.Workspace != tslug.String() || send.Base != "main" {
		t.Errorf("send: %+v", send)
	}
	if land.Commit != "0123456789abcdef" || land.Mode != LandMerge || land.Confirmed != "local-authentication" {
		t.Errorf("land: %+v", land)
	}
	if evs[0].Tool != "claude" || evs[0].Model != "opus" || !evs[0].Yolo || evs[0].Slug != parent.String() {
		t.Errorf("start: %+v", evs[0])
	}
	raw, _ := os.ReadFile(SessionsPath(c))
	if strings.Contains(string(raw), secret) {
		t.Error("the record holds the send text")
	}
	if _, err := json.Marshal(evs); err != nil {
		t.Fatal(err)
	}
}

// A repo whose slug is a prefix of another's does not read the other's task workspaces.
func TestReadRepoSessionsIgnoresLookalikeSlugs(t *testing.T) {
	c := &config.Config{StateDir: t.TempDir()}
	parent := mustSlug(t, "proj-1a2b3c")
	for _, s := range []string{"proj-1a2b3c.x-abcdef", "proj-1a2b3c.y", "proj-1a2b3c.z-abcdefg", "proj-1a2b3cd.x-abcdef", "proj-1a2b3c"} {
		NoteSession(c, SessionEvent{Event: EventStart, Slug: s})
	}
	evs, err := ReadRepoSessions(c, parent)
	if err != nil || len(evs) != 2 {
		t.Fatalf("%d events, %v; want the repo's and its one task's", len(evs), err)
	}
}

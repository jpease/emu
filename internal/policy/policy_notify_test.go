package policy

import "testing"

// task_notify is the repo's, else the global one, else off; on a host without notifications a key that is on says so.
func TestTaskNotifySetting(t *testing.T) {
	p, err := ParsePolicy("p.toml", "task_notify = true\n[repo.\"/r/off\"]\ntask_notify = false\n[repo.\"/r/on\"]\ntask_notify = true\n")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		root, goos string
		want       Effective
	}{
		{"/r/off", "darwin", Effective{"task_notify", "false", FromRepo}},
		{"/r/off", "linux", Effective{"task_notify", "false", FromRepo}},
		{"/r/on", "linux", Effective{"task_notify", "true (unsupported: notifications need macOS)", FromRepo}},
		{"/r/none", "darwin", Effective{"task_notify", "true", FromGlobal}},
	} {
		if got := p.TaskNotifySetting(tc.root, tc.goos); got != tc.want {
			t.Errorf("TaskNotifySetting(%s, %s) = %+v, want %+v", tc.root, tc.goos, got, tc.want)
		}
	}
}

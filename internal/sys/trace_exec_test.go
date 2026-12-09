package sys

import "testing"

func TestCmdName(t *testing.T) {
	cases := []struct {
		name string
		args []string
		want SpanName
	}{
		{"no args", nil, "exec other"},
		{"program outside the table", []string{"curl", "https://example.com"}, "exec other"},
		{"bare docker", []string{"docker"}, "docker"},
		{"docker subcommand", []string{"docker", "run", "--rm", "img"}, "docker run"},
		{"docker group second level", []string{"docker", "network", "ls"}, "docker network ls"},
		{"docker compose up", []string{"docker", "compose", "up", "-d", "--wait"}, "docker compose up"},
		{"docker compose second level after flags", []string{"docker", "compose", "--project-name", "p", "up"}, "docker compose up"},
		{"docker compose ps", []string{"docker", "compose", "ps"}, "docker compose ps"},
		{"docker compose unknown second level", []string{"docker", "compose", "frobnicate"}, "docker compose"},
		{"docker compose with no second level", []string{"docker", "compose"}, "docker compose"},
		{"absolute docker path", []string{"/usr/local/bin/docker", "compose", "down"}, "docker compose down"},
		{"git subcommand", []string{"git", "status", "--porcelain"}, "git status"},
		{"git with no table subcommand", []string{"git", "frobnicate"}, "git"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := cmdName(tc.args); got != tc.want {
				t.Errorf("cmdName(%q) = %q, want %q", tc.args, got, tc.want)
			}
		})
	}
}

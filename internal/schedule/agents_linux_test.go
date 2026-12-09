package schedule

import (
	"strings"
	"testing"
)

func TestStdAgentsRefusesOnLinux(t *testing.T) {
	if _, err := StdAgents(); err == nil || !strings.Contains(err.Error(), "needs macOS") || !strings.Contains(err.Error(), "linux") {
		t.Errorf("StdAgents on linux: %v", err)
	}
}

package wsscript

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The scripts run as bash -c inside an untrusted workspace's container or guest, so they get the same shellcheck
// gate at error severity as the repo's root-run scripts (justfile, lint-sh).
func TestScriptsPassShellcheck(t *testing.T) {
	sc, err := exec.LookPath("shellcheck")
	if err != nil {
		t.Skip("shellcheck is not installed")
	}
	scripts := map[string]string{
		"claudewelcome": ClaudeWelcomeScript, "clean": CleanScript, "context": ContextScript, "diff": DiffScript, "export": ExportScript, "homeseed": HomeSeedScript, "homewatch": WatchScript,
		"login": LoginLinkScript, "outbox": OutboxScript(), "handoff": HandoffScript(), "transcripts": TranscriptsScript, "seed": SeedScript, "size": SizeScript, "status": StatusScript, "sync": SyncScript,
		"lfsexport": LFSExportScript, "hooktrial": HookTrialScript,
		"commithook": strings.TrimPrefix(CommitHookScript, "#!/bin/bash\n"), // a hook file: its own shebang
		"verify":     strings.TrimPrefix(VerifySessionScript, "#!/bin/bash -p\n"),
	}
	dir := t.TempDir()
	for name, body := range scripts {
		t.Run(name, func(t *testing.T) {
			p := filepath.Join(dir, name+".sh")
			if err := os.WriteFile(p, []byte("#!/bin/bash\n"+body), 0o600); err != nil {
				t.Fatal(err)
			}
			if out, err := exec.Command(sc, "-S", "error", "-s", "bash", p).CombinedOutput(); err != nil {
				t.Errorf("shellcheck %s:\n%s", name, out)
			}
		})
	}
}

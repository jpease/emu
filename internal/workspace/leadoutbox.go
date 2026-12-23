package workspace

import (
	"archive/tar"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/ghctx"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
)

// The lead agent's outbox (#252, D-559): issue drafts the control surface's outbox_draft writes for the repo whose
// slug names it, on the host under $EMU_STATE, where no session's HOME and no lead agent's sandbox reaches. The owner
// lists, reads and files them with emu outbox --lead, as a session's drafts with emu outbox.

// MaxLeadPending is how many drafts the lead agent's outbox of one repo may hold that are not filed yet: a
// write past it is refused until the owner files or deletes some.
const MaxLeadPending = 20

// LeadOutboxDir is where the lead agent's drafts for slug's repo are: one NAME.md per draft.
func LeadOutboxDir(c *config.Config, s repo.Slug) string {
	return filepath.Join(c.StateDir, "outbox", "lead", s.String())
}

// LeadOutboxRecordPath is the host's record of the lead agent's drafts emu outbox --lead --file sent for slug's repo,
// apart from the record of the repo's own outbox, so a draft of each is filed once.
func LeadOutboxRecordPath(c *config.Config, s repo.Slug) string {
	return filepath.Join(c.StateDir, "outbox", s.String()+".lead.json")
}

// LeadDrafts is the names of the *.md files in the lead agent's outbox of slug's repo, sorted; none when it has none.
func LeadDrafts(c *config.Config, s repo.Slug) ([]string, error) {
	entries, err := os.ReadDir(LeadOutboxDir(c, s))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".md") {
			out = append(out, e.Name())
		}
	}
	slices.Sort(out)
	return out, nil
}

// PendingLeadDrafts is how many of the drafts names (LeadDrafts) in the lead agent's outbox of slug's repo the owner
// has not filed. One that cannot be read or parsed counts, so WriteLeadDraft's cap holds.
func PendingLeadDrafts(c *config.Config, s repo.Slug, names []string) (int, error) {
	filed, err := ghctx.LoadFiled(LeadOutboxRecordPath(c, s))
	if err != nil {
		return 0, err
	}
	pending := 0
	for _, n := range names {
		b, err := os.ReadFile(filepath.Join(LeadOutboxDir(c, s), n))
		if err != nil {
			pending++
			continue
		}
		if d, err := ghctx.ParseDraft(n, b); err != nil || filed[d.Sum] == "" {
			pending++
		}
	}
	return pending, nil
}

// WriteLeadDraft adds draft d, whose file text is raw (it parsed as d), to the lead agent's outbox of slug's repo. It
// never replaces a draft: a name the outbox has is refused, so what the owner read under a name stays what is filed.
// It refuses a write while MaxLeadPending drafts are not filed yet, and once the outbox holds ghctx.MaxDrafts files.
// The lock keeps two writes from passing the count together.
func WriteLeadDraft(c *config.Config, s repo.Slug, d ghctx.Draft, raw []byte) error {
	unlock, err := c.LockFile("lead-outbox-" + s.String())
	if err != nil {
		return err
	}
	defer unlock()
	dir := LeadOutboxDir(c, s)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	names, err := LeadDrafts(c, s)
	if err != nil {
		return err
	}
	if slices.Contains(names, d.File) {
		return sys.RefuseNoTry(fmt.Sprintf("the lead agent's outbox already has a draft %s; a draft is never replaced, so write it under a new name", d.File))
	}
	if len(names) >= ghctx.MaxDrafts {
		return sys.RefuseNoTry(fmt.Sprintf("the lead agent's outbox holds %d drafts, as many as emu outbox reads; the owner clears it before another is written", len(names)))
	}
	pending, err := PendingLeadDrafts(c, s, names)
	if err != nil {
		return err
	}
	if pending >= MaxLeadPending {
		return sys.RefuseNoTry(fmt.Sprintf("the lead agent's outbox holds %d drafts the owner has not filed, at most %d; ask the owner to "+
			"file them or delete their files (emu outbox --lead lists both) before you write another", pending, MaxLeadPending))
	}
	f, err := os.OpenFile(filepath.Join(dir, d.File), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(raw); err != nil {
		_ = f.Close()
		_ = os.Remove(f.Name())
		return err
	}
	return f.Close()
}

// ReadLeadOutbox is the lead agent's outbox of slug's repo as a tar of its drafts, the shape a route's ReadOutbox
// returns for ghctx.ReadDrafts, and how many *.md entries it left out (not regular files, or over
// ghctx.MaxDraftBytes). An outbox that does not exist is empty.
func ReadLeadOutbox(c *config.Config, s repo.Slug) ([]byte, int, error) {
	dir := LeadOutboxDir(c, s)
	names, err := LeadDrafts(c, s)
	if err != nil {
		return nil, 0, err
	}
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	skipped := 0
	for _, n := range names {
		fi, err := os.Lstat(filepath.Join(dir, n))
		if err != nil || !fi.Mode().IsRegular() || fi.Size() > ghctx.MaxDraftBytes {
			skipped++
			continue
		}
		f, err := os.Open(filepath.Join(dir, n))
		if err != nil {
			skipped++
			continue
		}
		b, err := io.ReadAll(io.LimitReader(f, ghctx.MaxDraftBytes+1))
		_ = f.Close()
		if err != nil || len(b) > ghctx.MaxDraftBytes {
			skipped++
			continue
		}
		if err := tw.WriteHeader(&tar.Header{Name: n, Mode: 0o600, Size: int64(len(b)), Typeflag: tar.TypeReg}); err != nil {
			return nil, 0, err
		}
		if _, err := tw.Write(b); err != nil {
			return nil, 0, err
		}
	}
	if err := tw.Close(); err != nil {
		return nil, 0, err
	}
	return buf.Bytes(), skipped, nil
}

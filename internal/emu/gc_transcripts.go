package emu

import (
	"errors"
	"fmt"
	"time"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/policy"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/transcripts"
	"github.com/jpease/emu/internal/workspace"
)

// oldArchive is one repo's archive with transcripts older than transcript_max_age, as gc found it before asking.
type oldArchive struct {
	owner       repo.Slug
	aged        transcripts.Aged
	quarantined bool
}

type oldTranscripts struct {
	maxAge     time.Duration
	maxAgeText string // as the policy writes it
	archives   []oldArchive
}

// removable is what --delete would delete over every archive that is not quarantined.
func (o oldTranscripts) removable() transcripts.Aged {
	var t transcripts.Aged
	for _, a := range o.archives {
		if !a.quarantined {
			t.Snapshots += a.aged.Snapshots
			t.Size += a.aged.Size
		}
	}
	return t
}

// agedTranscripts finds the archives with transcripts past transcript_max_age; none when the policy sets none. Its
// error holds the policy that cannot be read, or each archive that cannot be read whole.
func agedTranscripts(c *config.Config, now time.Time) (oldTranscripts, error) {
	p, err := policy.Load(c)
	if err != nil {
		return oldTranscripts{}, sys.Errorf("no transcripts pruned: %v", err)
	}
	old := oldTranscripts{maxAge: time.Duration(p.TranscriptMaxAge), maxAgeText: p.TranscriptMaxAgeText()}
	if old.maxAge == 0 {
		return old, nil
	}
	owners, err := transcripts.Owners(c)
	if err != nil {
		return old, sys.Errorf("no transcripts pruned: %v", err)
	}
	var failed error
	for _, o := range owners {
		aged, err := transcripts.AgedOf(c, o, old.maxAge, now)
		if err != nil {
			failed = errors.Join(failed, sys.Errorf("cannot read the transcripts of %s: %v", o, err))
		}
		if aged.Snapshots > 0 {
			old.archives = append(old.archives, oldArchive{owner: o, aged: aged, quarantined: transcripts.Quarantined(c, o)})
		}
	}
	return old, failed
}

// gcTranscripts reports each of old's archives and with --delete deletes the old files, on stdout or, with --json, in
// doc. anyOld says some were, or would be, deleted.
func gcTranscripts(c *config.Config, old oldTranscripts, o workspace.GCOptions, doc *workspace.GCDoc, now time.Time) (anyOld bool, failed error) {
	for _, a := range old.archives {
		row := workspace.GCTranscriptsDoc{Workspace: a.owner.String(), Repo: sys.SanitizeLine(archivedRepo(c, a.owner)),
			Action: "would_prune"}
		got, quarantined := a.aged, a.quarantined
		var err error
		if o.Delete && !quarantined {
			got, quarantined, err = transcripts.Prune(c, a.owner, old.maxAge, now)
			row.Action = "pruned"
			if quarantined {
				got = a.aged
			}
		}
		switch {
		case err != nil:
			row.Action, row.Reason = "failed", sys.SanitizeLine(err.Error())
			failed = errors.Join(failed, sys.Errorf("cannot prune the transcripts of %s: %v", a.owner, err))
		case quarantined:
			row.Action, row.Reason = "keep", "quarantined"
		}
		anyOld = anyOld || !quarantined
		row.Snapshots, row.Bytes = got.Snapshots, int64(got.Size)
		if o.JSON {
			doc.Transcripts = append(doc.Transcripts, row)
			continue
		}
		name := "transcripts of " + row.Workspace
		if row.Repo != "" {
			name += " (" + row.Repo + ")"
		}
		what := fmt.Sprintf("%s, older than %s", transcripts.Usage{Snapshots: got.Snapshots, Size: got.Size}, old.maxAgeText)
		switch row.Action {
		case "failed":
			fmt.Printf("failed        %s: %s\n", name, row.Reason)
		case "keep":
			fmt.Printf("keep          %s (%s): %s\n", name, what, row.Reason)
		case "pruned":
			fmt.Printf("pruned        %s (%s)\n", name, what)
		default:
			fmt.Printf("would prune   %s (%s)\n", name, what)
		}
	}
	return anyOld, failed
}

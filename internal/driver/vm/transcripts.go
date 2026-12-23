package vm

import (
	"os"
	"path/filepath"

	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/transcripts"
)

// archiveTranscripts takes the session's snapshot from its exported home.tar at p. The export calls it before it
// commits: a kill between the two leaves the clone unexported, and its recovery archives it. It never fails the
// export: what goes wrong is a warning.
func (s *session) archiveTranscripts(p string) error {
	snap, err := s.saveTranscripts(p)
	transcripts.Report(os.Stderr, snap, err)
	return err // for the trace
}

func (s *session) saveTranscripts(p string) (transcripts.Snapshot, error) {
	d := s.d
	free, err := d.fx.free(d.c.StateDir)
	if err != nil {
		return transcripts.Snapshot{}, err
	}
	f, err := os.Open(p)
	if err != nil {
		return transcripts.Snapshot{}, err
	}
	defer func() { _ = f.Close() }()
	src := transcripts.SourceOf(d.c, filepath.Base(s.clone), s.p.slug, d.Kind())
	if src.Repo == "" {
		src.Repo = s.p.repo
	}
	return transcripts.Save(d.c, src, transcripts.LimitsFor(free), d.fx.clk.now(), f)
}

const spanTranscripts sys.SpanName = "transcripts"

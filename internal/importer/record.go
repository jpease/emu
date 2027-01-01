package importer

// BranchRecord is one branch of an import as the session record keeps it: the agent's branch name, the commit, the
// blocking paths host policy accepted (accept_risky_paths), the blocking paths found, and the secret scan's state with
// the number of findings host policy acknowledged (acknowledged_secrets), which the state leaves out.
type BranchRecord struct {
	Branch, Commit string
	Accepted       []string
	Blocked        []string
	SecretScan     string // clean, findings, failed, skipped
	Acknowledged   int
}

// record passes an assessed import's branches to a.Record, and whether they were written.
func (a Acceptance) record(reports []branchReport, imported bool) {
	if a.Record == nil {
		return
	}
	out := make([]BranchRecord, len(reports))
	for i, r := range reports {
		out[i] = BranchRecord{Branch: r.branch, Commit: r.sha, Accepted: flagPaths(r.v.accepted), Blocked: flagPaths(r.v.block),
			SecretScan: r.secrets.stateName(), Acknowledged: len(r.secrets.acknowledged)}
	}
	a.Record(out, imported)
}

func flagPaths(fs []flag) []string {
	var out []string
	for _, f := range fs {
		out = append(out, f.path)
	}
	return out
}

// stateName is the scan's state in the session record.
func (s secretScan) stateName() string {
	switch {
	case s.state == scanSkipped:
		return "skipped"
	case s.state == scanFailed:
		return "failed"
	case len(s.findings) > 0:
		return "findings"
	case s.state == scanDone:
		return "clean"
	}
	return "not-run"
}

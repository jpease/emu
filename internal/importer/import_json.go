package importer

import "github.com/jpease/emu/internal/sys"

// ImportDoc is `emu import --json`: the branches the import assessed, as `emu review --json` prints them. Imported
// is false for an import that blocked (a branch changes hooks or agent config, or carries a secret, and --accept-risky
// was not given or not allowed): nothing was written, each branch's Blocking and Secrets say why, State is unimported
// and Verify not_run, and emu import exits 1 with the refusal on stderr. Branches are the session's: the document
// follows the rules of ReviewDoc.
type ImportDoc struct {
	Imported bool `json:"imported"`
	ReviewDoc
}

// blockedImportDoc is the document of an import that wrote nothing, from the branch reports it printed.
func blockedImportDoc(repo string, reports []branchReport) ImportDoc {
	d := ImportDoc{ReviewDoc: ReviewDoc{Repo: repo, Current: "HEAD", Branches: make([]BranchDoc, 0, len(reports)), AllowedActions: []sys.Action{}}}
	for _, r := range reports {
		d.Current = r.cur
		b := r.doc(r.sha)
		b.State, b.VerifyResult = StateUnimported, VerifyNotRun
		b.Verify.Reason = "the import was blocked; nothing was written or verified"
		b.AllowedActions = []sys.Action{}
		d.Branches = append(d.Branches, b)
	}
	return d
}

// writeBlockedDoc writes the document of a blocked import to a.Doc, if set.
func (a Acceptance) writeBlockedDoc(repo string, reports []branchReport) error {
	if a.Doc == nil {
		return nil
	}
	return sys.WriteJSON(a.Doc, blockedImportDoc(repo, reports))
}

// importedDoc is the document of an import that wrote its refs under ns: every branch there, with the verify results
// the import stored, as `emu review --json` shows them straight after.
func importedDoc(repo, ns string, a Acceptance, v Verification) (ImportDoc, error) {
	heads, err := importedHeads(repo, ns)
	if err != nil {
		return ImportDoc{}, err
	}
	heads = withVerify(heads, v)
	rec := loadReviewed(v.Reviewed)
	sc := scope{commands: true, task: v.Task}
	sc.landed = loadLanded(v.Landed)
	heads = withStatus(repo, heads, rec, sc)
	d, err := reviewDoc(repo, currentBranch(repo), heads, a, rec, sc)
	if err != nil {
		return ImportDoc{}, err
	}
	return ImportDoc{Imported: true, ReviewDoc: d}, nil
}

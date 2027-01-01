package importer

import (
	"slices"

	"github.com/jpease/emu/internal/sys"
)

// ImportDoc is `emu import --json`: the branches the import assessed, as `emu review --json` prints them. Imported
// is false for an import that blocked (a branch changes hooks or agent config, or carries a secret, and --accept-risky
// or --accept-secrets, whichever it needs, was not given or not allowed): nothing was written, each branch's Blocking and Secrets say why, State is unimported
// and Verify not_run, and emu import exits 1 with the refusal on stderr. Branches are the session's: the document
// follows the rules of ReviewDoc. An import from several routes prints one document (MergeImportDocs).
type ImportDoc struct {
	Imported bool `json:"imported"`
	ReviewDoc
}

// MergeImportDocs is the document of the imports of one repo's workspaces, at least one of them: the branches of all.
// Imported is whether each of docs was; a branch's State says which were written.
func MergeImportDocs(docs []ImportDoc) ImportDoc {
	out := docs[0]
	for _, d := range docs[1:] {
		out.Imported = out.Imported && d.Imported
		out.Branches = append(out.Branches, d.Branches...)
		if len(out.AllowedActions) == 0 {
			out.AllowedActions = d.AllowedActions
		}
	}
	return out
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

// blockedDoc gives a.Doc, if set, the document of a blocked import.
func (a Acceptance) blockedDoc(repo string, reports []branchReport) {
	if a.Doc != nil {
		a.Doc(blockedImportDoc(repo, reports))
	}
}

// importedDoc is the document of an import that wrote its refs under ns: every branch of a.Source there, with the
// verify results the import stored, as `emu review --json` shows them straight after.
func importedDoc(repo, ns string, a Acceptance, v Verification) (ImportDoc, error) {
	heads, err := importedHeads(repo, ns)
	if err != nil {
		return ImportDoc{}, err
	}
	heads = slices.DeleteFunc(heads, func(h head) bool { return !a.Source.holds(h.branch) })
	heads = withVerify(heads, v)
	rec := loadReviewed(v.Reviewed)
	sc := scope{commands: true, task: v.Task, name: v.Workspace}
	sc.records(v)
	heads = withStatus(repo, heads, rec, sc)
	d, err := reviewDoc(repo, currentBranch(repo), heads, a, rec, sc)
	if err != nil {
		return ImportDoc{}, err
	}
	return ImportDoc{Imported: true, ReviewDoc: d}, nil
}

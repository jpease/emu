package importer

import "testing"

// Past maxTrunkMerges parent diffs the remaining merges are assessed whole.
func TestReadTrunkMergesStops(t *testing.T) {
	t.Parallel()
	_, agent := agentClone(t)
	base := gitT(t, agent, "rev-parse", "HEAD")
	tree := gitT(t, agent, "rev-parse", "HEAD^{tree}")
	tip := gitT(t, agent, "commit-tree", tree, "-p", base, "-m", "work")
	for range maxTrunkMerges + 1 {
		tip = gitT(t, agent, "commit-tree", tree, "-p", tip, "-p", base, "-m", "merge")
	}
	trunk, err := readTrunkMerges(agent, base+".."+tip)
	if err != nil || len(trunk) != maxTrunkMerges {
		t.Errorf("readTrunkMerges read %d merges, %v; want %d", len(trunk), err, maxTrunkMerges)
	}
}

package issueflow

import (
	"crypto/sha256"
	"encoding/hex"

	"patrol/internal/flow"
)

// filePatches are the lane's changed files by path as a Land compares them, their added migrations' stamps left out;
// nil when diff does not split by files, so a Land covers none of them.
func filePatches(files []string, diff string, edits []localEdit) map[string]flow.FilePatch {
	patches, err := splitPatches(files, diff)
	if err != nil {
		return nil
	}

	names := stampReplacer(diff)
	out := make(map[string]flow.FilePatch, len(patches)+len(edits))

	for p, patch := range patches {
		out[p] = flow.FilePatch{Name: names.Replace(p), Sum: patchSum(names.Replace(patchID(patch)))}
	}

	for k := range edits {
		p := localPrefix + edits[k].Rel
		out[p] = flow.FilePatch{Name: p, Sum: patchSum(edits[k].Patch)}
	}

	return out
}

func patchSum(patch string) string {
	sum := sha256.Sum256([]byte(patch))

	return hex.EncodeToString(sum[:])
}

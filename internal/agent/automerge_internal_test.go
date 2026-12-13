package agent

import (
	"testing"

	"github.com/ksoichiro/milepost/internal/model"
)

func TestEvaluateAutoMergeWithoutListingOrSize(t *testing.T) {
	t.Parallel()
	if got := evaluateAutoMerge(autoMergeInput{mode: model.AutoMergeDocsTests, filesErr: errFilesUnknown}); got == nil ||
		got.Gate != GateScope || got.Reason != "Scope: Could not check: changed files unknown" {
		t.Errorf("no lister: %+v", got)
	}
	if got := evaluateAutoMerge(autoMergeInput{mode: model.AutoMergeDocsTests, files: []string{"docs/a.md"}}); got == nil ||
		got.Gate != GateSize || got.Reason != "Size: Could not check: size unknown" {
		t.Errorf("no sizer: %+v", got)
	}
	// Listing failed: the prerequisite still comes before the merge check.
	if got := evaluateAutoMerge(autoMergeInput{mode: model.AutoMergeDocsTests, filesErr: errFilesUnknown,
		prerequisite: "MOD-2", mergeReason: ReasonNoBranch}); got == nil || got.Reason != "Order: Merge MOD-2 first" {
		t.Errorf("listing failed with prerequisite: %+v", got)
	}
	if got := evaluateAutoMerge(autoMergeInput{mode: "", files: []string{"docs/a.md"}}); got != nil {
		t.Errorf("empty mode: %+v", got)
	}
}

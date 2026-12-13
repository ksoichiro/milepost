package cli

import "testing"

func TestGuardSwitchesAcceptTheirOldNames(t *testing.T) {
	if !instructionMergeAllowed("FUDA_ALLOW_INSTRUCTION_CHANGES=1 gh pr merge 1", "") {
		t.Error("inline instruction switch under its old name ignored")
	}
	if !externalPRAllowed("FUDA_ALLOW_EXTERNAL_PR=1 gh pr merge 1", "") {
		t.Error("inline external PR switch under its old name ignored")
	}
	if instructionMergeAllowed("gh pr merge 1", "") || externalPRAllowed("gh pr merge 1", "") {
		t.Error("allowed without the switch")
	}
}

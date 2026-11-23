package agent

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/ksoichiro/fuda/internal/model"
)

// Gates of the gated auto-merge, in evaluation order (design section 3 of the
// gated auto-merge). Gate 8 (stage 2) is not evaluated yet.
const (
	GateEnabled = iota + 1
	GateScope
	GateInstructionFiles
	GateOrder
	GateMergeable
	GateSize
	GateChecks
)

var gateNames = map[int]string{
	GateEnabled:          "Enabled",
	GateScope:            "Scope",
	GateInstructionFiles: "Instruction files",
	GateOrder:            "Order",
	GateMergeable:        "Mergeable",
	GateSize:             "Size",
	GateChecks:           "Checks",
}

// ReasonAutoMergeGatesPassed is shown when gates 1 to 6 hold and no check ran
// for the current tip yet: the next evaluation runs it.
const ReasonAutoMergeGatesPassed = "Gates 1-6 pass (checks not run yet)"

// ReasonAutoMergeReady is shown when gates 1 to 7 hold: the next evaluation
// merges the candidate.
const ReasonAutoMergeReady = "All gates pass"

// AutoMergeEval is how far a finish candidate gets through the auto-merge
// gates. It is informational: Mergeable and Reason of the candidate keep
// deciding what the owner can merge.
type AutoMergeEval struct {
	// Gate is the first gate the candidate does not pass, 0 when it passes
	// all evaluated gates.
	Gate   int    `json:"gate" doc:"First unmet auto-merge gate (1 to 7), 0 when gates 1 to 6 pass"`
	Reason string `json:"reason" doc:"Unmet gate and why, that gates 1 to 6 pass and the checks have not run, or that all gates pass"`
	// ready is set when gates 1 to 7 pass. The reason says so to the owner;
	// this keeps the auto-merge from reading it back.
	ready bool
}

// errFilesUnknown stands for a git or gh client that cannot list changed files.
var errFilesUnknown = errors.New("changed files unknown")

func autoMergeOn(mode string) bool { return mode != "" && mode != model.AutoMergeOff }

// autoMergeInput is what evaluating the gates needs about one candidate.
// Size is called only when gates 1 to 5 pass, so its git or gh call is
// skipped for the common case.
type autoMergeInput struct {
	mode string
	// files are the changed files; filesErr is set when listing them failed.
	files    []string
	filesErr error
	// patterns are the project's effective instruction paths.
	patterns []string
	// prerequisite is the display ID of an unmerged prerequisite, or "".
	prerequisite string
	// mergeReason is why the candidate cannot be merged now, or "".
	mergeReason string
	size        func() (model.DiffSize, error)
	// check is the auto-merge check that ran for the candidate's current tip,
	// or nil when none did.
	check *model.BranchCheck
}

// evaluateAutoMerge evaluates gates 1 to 7 in order and stops at the first
// unmet one. It returns nil when auto-merge is off for the project: a project
// that does not use it gets no extra line on every candidate.
func evaluateAutoMerge(in autoMergeInput) *AutoMergeEval {
	if !autoMergeOn(in.mode) {
		return nil
	}
	stop := func(gate int, format string, args ...any) *AutoMergeEval {
		return &AutoMergeEval{Gate: gate, Reason: gateNames[gate] + ": " + fmt.Sprintf(format, args...)}
	}
	if in.filesErr != nil {
		// A branch that is gone or a pull request gh cannot read also fails
		// the file listing. Gate 5 then says why more plainly than the git
		// or gh error does.
		if in.prerequisite != "" {
			return stop(GateOrder, "%s%s%s", ReasonPrerequisitePrefix, in.prerequisite, ReasonPrerequisiteSuffix)
		}
		if in.mergeReason != "" {
			return stop(GateMergeable, "%s", in.mergeReason)
		}
		// Not knowing what the change touches must not let it through.
		return stop(GateScope, "Could not check: %s", firstLine(in.filesErr))
	}
	// Instruction files are left to gate 3 (design section 5), so a change to
	// .claude/settings.json is reported as such and not as a code change.
	found := model.MatchInstructionPaths(in.patterns, in.files)
	rest := slices.DeleteFunc(slices.Clone(in.files), func(f string) bool {
		return len(model.MatchInstructionPaths(in.patterns, []string{f})) > 0
	})
	if len(rest) > 0 || len(found) == 0 {
		if r := scopeReason(in.mode, model.ClassifyChange(rest)); r != "" {
			return stop(GateScope, "%s", r)
		}
	}
	if len(found) > 0 {
		return stop(GateInstructionFiles, "%s", listFiles(found))
	}
	if in.prerequisite != "" {
		return stop(GateOrder, "%s%s%s", ReasonPrerequisitePrefix, in.prerequisite, ReasonPrerequisiteSuffix)
	}
	if in.mergeReason != "" {
		return stop(GateMergeable, "%s", in.mergeReason)
	}
	if in.size == nil {
		return stop(GateSize, "Could not check: size unknown")
	}
	size, err := in.size()
	if err != nil {
		return stop(GateSize, "Could not check: %s", firstLine(err))
	}
	if r := sizeReason(size, model.DiffLimitDocsTests); r != "" {
		return stop(GateSize, "%s", r)
	}
	switch c := in.check; {
	case c == nil:
		return &AutoMergeEval{Reason: ReasonAutoMergeGatesPassed}
	case c.Outcome == model.CheckPassed || c.Outcome == model.CheckSkipped:
		return &AutoMergeEval{Reason: ReasonAutoMergeReady, ready: true}
	default:
		return stop(GateChecks, "%s", checkSummary(*c))
	}
}

// checkSummary is a failed check in one line: its reason, and the command
// when it ran.
func checkSummary(c model.BranchCheck) string {
	if c.Command == "" {
		return c.Reason
	}
	return fmt.Sprintf("%s (`%s`)", c.Reason, c.Command)
}

// checkFor returns the branch's check when it ran for tip, or nil. The tip is
// passed in rather than taken from Stale: a pull request is checked on
// origin's copy, which the local branch may lag behind.
func checkFor(b model.TaskBranch, tip string) *model.BranchCheck {
	if b.Check == nil || tip == "" || b.Check.SHA != tip {
		return nil
	}
	return b.Check
}

// scopeReason is why a change of kind is outside the project's auto-merge
// mode, or "". Only docs_tests exists so far (stage 1).
func scopeReason(mode string, kind model.ChangeKind) string {
	switch kind {
	case model.ChangeDocs, model.ChangeTests, model.ChangeDocsTests:
		if mode == model.AutoMergeDocsTests {
			return ""
		}
	case model.ChangeNone:
		return "no changes"
	}
	return string(kind) + " change"
}

// sizeReason names the limits size exceeds, or "".
func sizeReason(size model.DiffSize, limit model.DiffLimit) string {
	var over []string
	if size.Files > limit.Files {
		over = append(over, fmt.Sprintf("%d files (limit %d)", size.Files, limit.Files))
	}
	if size.Lines > limit.Lines {
		over = append(over, fmt.Sprintf("%d lines (limit %d)", size.Lines, limit.Lines))
	}
	return strings.Join(over, ", ")
}

// maxListedFiles bounds the files named in a reason so it stays one line.
const maxListedFiles = 3

func listFiles(files []string) string {
	if len(files) <= maxListedFiles {
		return strings.Join(files, ", ")
	}
	return fmt.Sprintf("%s and %d more", strings.Join(files[:maxListedFiles], ", "), len(files)-maxListedFiles)
}

// BranchSize is implemented by a LocalGit that can measure a branch's change.
// One without it leaves gate 6 unchecked.
type BranchSize interface {
	DiffSize(ctx context.Context, repo, branch string) (model.DiffSize, error)
}

var _ BranchSize = GitMerger{}

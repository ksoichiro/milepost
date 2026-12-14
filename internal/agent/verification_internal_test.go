package agent

import (
	"strings"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
)

const tipSHA = "0123456789abcdef0123456789abcdef01234567"

func taskWithComments(backend string, cs ...model.Comment) *model.TaskDetail {
	d := &model.TaskDetail{}
	d.AgentSessions = []model.AgentSession{{Backend: backend, Actor: "milepost-auto-start"}}
	d.Comments = cs
	return d
}

func TestVerdictFor(t *testing.T) {
	t.Parallel()
	t0 := time.Date(2026, 11, 24, 0, 0, 0, 0, time.UTC)
	line := func(res, sha string) string { return "Verification: " + res + " " + sha }
	cases := []struct {
		name string
		d    *model.TaskDetail
		tip  string
		want string
	}{
		{"pass", taskWithComments("claude", model.Comment{Actor: "claude-code", Body: line("pass", tipSHA)}), tipSHA, "pass"},
		{"line inside a longer comment", taskWithComments("claude", model.Comment{Actor: "claude-code", Body: "Checked.\n" + line("fail", tipSHA) + "\nBye"}), tipSHA, "fail"},
		{"skip", taskWithComments("claude", model.Comment{Actor: "claude-code", Body: line("skip", tipSHA)}), tipSHA, "skip"},
		{"no line", taskWithComments("claude", model.Comment{Actor: "claude-code", Body: "looks fine"}), tipSHA, ""},
		{"sha is not the tip", taskWithComments("claude", model.Comment{Actor: "claude-code", Body: line("pass", "ffffffffffff")}), tipSHA, ""},
		{"abbreviated tip does not count", taskWithComments("claude", model.Comment{Actor: "claude-code", Body: line("pass", tipSHA[:7])}), tipSHA, ""},
		{"written by the owner", taskWithComments("claude", model.Comment{Actor: "ksoichiro", Body: line("pass", tipSHA)}), tipSHA, ""},
		{"codex comment on a claude session", taskWithComments("claude", model.Comment{Actor: "codex", Body: line("pass", tipSHA)}), tipSHA, ""},
		{"codex session", taskWithComments("codex", model.Comment{Actor: "codex", Body: line("pass", tipSHA)}), tipSHA, "pass"},
		{"not at the line start", taskWithComments("claude", model.Comment{Actor: "claude-code", Body: "> " + line("pass", tipSHA)}), tipSHA, ""},
		{"unknown tip", taskWithComments("claude", model.Comment{Actor: "claude-code", Body: line("pass", tipSHA)}), "", ""},
		{"crlf", taskWithComments("claude", model.Comment{Actor: "claude-code", Body: "ok\r\n" + line("pass", tipSHA) + "\r\n"}), tipSHA, "pass"},
		{"newest wins", taskWithComments("claude",
			model.Comment{Actor: "claude-code", Body: line("pass", tipSHA), CreatedAt: t0},
			model.Comment{Actor: "claude-code", Body: line("fail", tipSHA), CreatedAt: t0.Add(time.Minute)}), tipSHA, "fail"},
	}
	for _, c := range cases {
		if got := verdictFor(c.d, c.tip); got.result != c.want {
			t.Errorf("%s: got %+v, want %q", c.name, got, c.want)
		}
	}
}

func codeInput(v verdict, check *model.BranchCheck) autoMergeInput {
	return autoMergeInput{
		mode:  model.AutoMergeCode,
		files: []string{"internal/store/a.go"},
		size:  func() (model.DiffSize, error) { return model.DiffSize{Files: 2, Lines: 100}, nil },
		check: check, verdict: v,
	}
}

func TestEvaluateAutoMergeCode(t *testing.T) {
	t.Parallel()
	passed := &model.BranchCheck{Outcome: model.CheckPassed}
	pass := verdict{result: verifyPass, line: "Verification: pass " + tipSHA}

	if got := evaluateAutoMerge(codeInput(pass, passed)); got.Gate != 0 || !got.ready || got.verification != pass.line {
		t.Errorf("pass: %+v", got)
	}
	// A passing result lets the checks run, without them it is not ready.
	if got := evaluateAutoMerge(codeInput(pass, nil)); got.Gate != 0 || got.ready || got.Reason != ReasonAutoMergeGatesPassed {
		t.Errorf("pass, no check yet: %+v", got)
	}
	// Without a passing result the checks are not run: the gate stops first.
	for _, v := range []verdict{{}, {result: verifySkip, line: "Verification: skip x"}} {
		got := evaluateAutoMerge(codeInput(v, nil))
		if got.Gate != GateVerification || got.verifyFailed || got.ready || !strings.HasPrefix(got.Reason, "Verification: ") {
			t.Errorf("%+v: %+v", v, got)
		}
	}
	if got := evaluateAutoMerge(codeInput(verdict{result: verifyFail, line: "Verification: fail x"}, passed)); got.Gate != GateVerification || !got.verifyFailed {
		t.Errorf("fail: %+v", got)
	}
	// A passing result does not excuse a failed check.
	if got := evaluateAutoMerge(codeInput(pass, &model.BranchCheck{Outcome: model.CheckFailed, Reason: "boom"})); got.Gate != GateChecks {
		t.Errorf("failed check: %+v", got)
	}
	// The code limit is tighter than the documentation one.
	in := codeInput(pass, passed)
	in.size = func() (model.DiffSize, error) { return model.DiffSize{Files: 16, Lines: 301}, nil }
	if got := evaluateAutoMerge(in); got.Gate != GateSize || !strings.Contains(got.Reason, "16 files (limit 15)") || !strings.Contains(got.Reason, "301 lines (limit 300)") {
		t.Errorf("size: %+v", got)
	}
	// Documentation under code mode needs neither the result nor the code limit.
	docs := autoMergeInput{mode: model.AutoMergeCode, files: []string{"docs/a.md"},
		size:  func() (model.DiffSize, error) { return model.DiffSize{Files: 20, Lines: 500}, nil },
		check: passed}
	if got := evaluateAutoMerge(docs); got.Gate != 0 || !got.ready || got.verification != "" {
		t.Errorf("docs under code: %+v", got)
	}
	// docs_tests keeps leaving code to the owner.
	in = codeInput(pass, passed)
	in.mode = model.AutoMergeDocsTests
	if got := evaluateAutoMerge(in); got.Gate != GateScope || got.Reason != "Scope: code change" {
		t.Errorf("docs_tests: %+v", got)
	}
}

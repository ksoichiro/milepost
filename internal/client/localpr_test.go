package client_test

import (
	"errors"
	"testing"

	"github.com/ksoichiro/milepost/internal/client"
	"github.com/ksoichiro/milepost/internal/model"
)

func TestLocalPRFill(t *testing.T) {
	env := func(m map[string]string) func(string) string {
		return func(k string) string { return m[k] }
	}
	git := func(branch string, err error) func() (string, error) {
		return func() (string, error) { return branch, err }
	}
	const url = "https://github.com/o/r/pull/33"
	cases := []struct {
		name       string
		ctx        client.LocalPRContext
		in         model.LinkPullRequestInput
		wantBranch string
		wantAgent  string
	}{
		{"git branch and agent", client.LocalPRContext{Getenv: env(map[string]string{"MILEPOST_AGENT_ID": "a1"}), GitBranch: git("b1\n", nil)}, model.LinkPullRequestInput{URL: url}, "b1", "a1"},
		{"input branch kept", client.LocalPRContext{Getenv: env(nil), GitBranch: git("b1", nil)}, model.LinkPullRequestInput{URL: url, Branch: "x"}, "x", ""},
		{"main ignored", client.LocalPRContext{Getenv: env(nil), GitBranch: git("main", nil)}, model.LinkPullRequestInput{URL: url}, "", ""},
		{"master ignored", client.LocalPRContext{Getenv: env(nil), GitBranch: git("master", nil)}, model.LinkPullRequestInput{URL: url}, "", ""},
		{"HEAD ignored", client.LocalPRContext{Getenv: env(nil), GitBranch: git("HEAD", nil)}, model.LinkPullRequestInput{URL: url}, "", ""},
		{"git error", client.LocalPRContext{Getenv: env(nil), GitBranch: git("b1", errors.New("no git"))}, model.LinkPullRequestInput{URL: url}, "", ""},
		{"zero value", client.LocalPRContext{}, model.LinkPullRequestInput{URL: url, Branch: "x", AgentID: "y"}, "x", "y"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := tc.ctx.Fill(tc.in)
			if got.URL != url || got.Branch != tc.wantBranch || got.AgentID != tc.wantAgent {
				t.Errorf("Fill = %+v, want branch %q agent %q", got, tc.wantBranch, tc.wantAgent)
			}
		})
	}
}

func TestFillUsesMilepostAgentID(t *testing.T) {
	l := client.LocalPRContext{Getenv: func(k string) string { return map[string]string{"MILEPOST_AGENT_ID": "f1"}[k] }}
	if got := l.Fill(model.LinkPullRequestInput{URL: "u"}); got.AgentID != "f1" {
		t.Errorf("AgentID = %q", got.AgentID)
	}
}

func TestLocalFillBranch(t *testing.T) {
	str := func(s string, err error) func() (string, error) {
		return func() (string, error) { return s, err }
	}
	env := func(m map[string]string) func(string) string {
		return func(k string) string { return m[k] }
	}
	cases := []struct {
		name                string
		ctx                 client.LocalPRContext
		in                  model.RecordBranchInput
		wantBranch, wantSHA string
		wantAgent           string
	}{
		{"git branch, head and agent", client.LocalPRContext{Getenv: env(map[string]string{"MILEPOST_AGENT_ID": "a1"}), GitBranch: str("b1\n", nil), GitHead: str("abc123\n", nil)}, model.RecordBranchInput{}, "b1", "abc123", "a1"},
		{"named branch keeps its own sha", client.LocalPRContext{GitBranch: str("b1", nil), GitHead: str("abc123", nil)}, model.RecordBranchInput{Branch: "x"}, "x", "", ""},
		{"given sha kept", client.LocalPRContext{GitBranch: str("b1", nil), GitHead: str("abc123", nil)}, model.RecordBranchInput{HeadSHA: "def456"}, "b1", "def456", ""},
		{"main ignored", client.LocalPRContext{GitBranch: str("main", nil), GitHead: str("abc123", nil)}, model.RecordBranchInput{}, "", "", ""},
		{"HEAD ignored", client.LocalPRContext{GitBranch: str("HEAD", nil), GitHead: str("abc123", nil)}, model.RecordBranchInput{}, "", "", ""},
		{"head error", client.LocalPRContext{GitBranch: str("b1", nil), GitHead: str("", errors.New("x"))}, model.RecordBranchInput{}, "b1", "", ""},
		{"zero value", client.LocalPRContext{}, model.RecordBranchInput{Branch: "x", AgentID: "y"}, "x", "", "y"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := tc.ctx.FillBranch(tc.in)
			if got.Branch != tc.wantBranch || got.HeadSHA != tc.wantSHA || got.AgentID != tc.wantAgent {
				t.Errorf("FillBranch = %+v, want %q %q %q", got, tc.wantBranch, tc.wantSHA, tc.wantAgent)
			}
		})
	}
}

package client_test

import (
	"errors"
	"testing"

	"github.com/ksoichiro/fuda/internal/client"
	"github.com/ksoichiro/fuda/internal/model"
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
		{"git branch and agent", client.LocalPRContext{Getenv: env(map[string]string{"PASEO_AGENT_ID": "a1"}), GitBranch: git("b1\n", nil)}, model.LinkPullRequestInput{URL: url}, "b1", "a1"},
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

func TestFillUsesFudaAgentID(t *testing.T) {
	l := client.LocalPRContext{Getenv: func(k string) string { return map[string]string{"FUDA_AGENT_ID": "f1"}[k] }}
	if got := l.Fill(model.LinkPullRequestInput{URL: "u"}); got.AgentID != "f1" {
		t.Errorf("AgentID = %q", got.AgentID)
	}
}

func TestFillPrefersPaseo(t *testing.T) {
	l := client.LocalPRContext{Getenv: func(k string) string {
		return map[string]string{"FUDA_AGENT_ID": "f1", "PASEO_AGENT_ID": "p1"}[k]
	}}
	if got := l.Fill(model.LinkPullRequestInput{URL: "u"}); got.AgentID != "p1" {
		t.Errorf("AgentID = %q", got.AgentID)
	}
}

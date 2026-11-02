package client

import (
	"os"
	"os/exec"
	"strings"

	"github.com/ksoichiro/fuda/internal/model"
)

// LocalPRContext fills a pull request link with facts only the caller's own
// process knows: its git branch and its Paseo agent ID. The server cannot see
// either, so the stdio MCP server and the CLI fill them in before sending.
// The URL is left alone because the server normalizes and validates it.
type LocalPRContext struct {
	Getenv    func(string) string
	GitBranch func() (string, error)
}

// DefaultLocalPRContext reads the real environment and the git branch of the
// current directory.
func DefaultLocalPRContext() LocalPRContext {
	return LocalPRContext{
		Getenv: os.Getenv,
		GitBranch: func() (string, error) {
			out, err := exec.Command("git", "rev-parse", "--abbrev-ref", "HEAD").Output()
			return string(out), err
		},
	}
}

// FillTask sets the agent session of a new task from FUDA_AGENT_ID, so the
// server can relate the task to the one the session works on. Only fuda
// sessions count: the server cannot map a Paseo agent ID to a task.
func (l LocalPRContext) FillTask(in model.CreateTaskInput) model.CreateTaskInput {
	if l.Getenv != nil {
		in.AgentID = l.Getenv("FUDA_AGENT_ID")
	}
	return in
}

// Fill sets the branch from git when in has none, and the agent ID from
// PASEO_AGENT_ID, else FUDA_AGENT_ID. A zero LocalPRContext leaves in unchanged.
func (l LocalPRContext) Fill(in model.LinkPullRequestInput) model.LinkPullRequestInput {
	if in.Branch == "" && l.GitBranch != nil {
		// A detached HEAD or a default branch names no feature branch, so it
		// would only mislead the reader of the task.
		if b, err := l.GitBranch(); err == nil {
			switch b = strings.TrimSpace(b); b {
			case "HEAD", "main", "master":
			default:
				in.Branch = b
			}
		}
	}
	if l.Getenv != nil {
		// A fuda agent session sets FUDA_AGENT_ID; Paseo wins when both are set.
		for _, k := range []string{"PASEO_AGENT_ID", "FUDA_AGENT_ID"} {
			if id := l.Getenv(k); id != "" {
				in.AgentID = id
				break
			}
		}
	}
	return in
}

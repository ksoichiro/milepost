package client

import (
	"os"
	"os/exec"
	"strings"

	"github.com/ksoichiro/milepost/internal/model"
)

// LocalPRContext fills a pull request link with facts only the caller's own
// process knows: its git branch and its agent session ID. The server cannot see
// either, so the stdio MCP server and the CLI fill them in before sending.
// The URL is left alone because the server normalizes and validates it.
type LocalPRContext struct {
	Getenv    func(string) string
	GitBranch func() (string, error)
	// GitHead returns the commit at HEAD of the current directory.
	GitHead func() (string, error)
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
		GitHead: func() (string, error) {
			out, err := exec.Command("git", "rev-parse", "HEAD").Output()
			return string(out), err
		},
	}
}

// FillTask sets the agent session of a new task from MILEPOST_AGENT_ID, so the
// server can relate the task to the one the session works on. Only milepost
// sessions count.
func (l LocalPRContext) FillTask(in model.CreateTaskInput) model.CreateTaskInput {
	if l.Getenv != nil {
		in.AgentID = l.Getenv("MILEPOST_AGENT_ID")
	}
	return in
}

// Fill sets the branch from git when in has none, and the agent ID from
// MILEPOST_AGENT_ID. A zero LocalPRContext leaves in unchanged.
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
		if id := l.Getenv("MILEPOST_AGENT_ID"); id != "" {
			in.AgentID = id
		}
	}
	return in
}

// FillBranch sets the branch from git when in has none, the head SHA from HEAD
// when the branch was taken from git, and the agent ID from MILEPOST_AGENT_ID. A
// branch the caller named keeps its own head SHA (empty means unknown), since
// HEAD may belong to another branch.
func (l LocalPRContext) FillBranch(in model.RecordBranchInput) model.RecordBranchInput {
	if in.Branch == "" && l.GitBranch != nil {
		// Same reasoning as Fill: no feature branch, nothing to record.
		if b, err := l.GitBranch(); err == nil {
			switch b = strings.TrimSpace(b); b {
			case "HEAD", "main", "master":
			default:
				in.Branch = b
				if in.HeadSHA == "" && l.GitHead != nil {
					if sha, err := l.GitHead(); err == nil {
						in.HeadSHA = strings.TrimSpace(sha)
					}
				}
			}
		}
	}
	if l.Getenv != nil {
		if id := l.Getenv("MILEPOST_AGENT_ID"); id != "" {
			in.AgentID = id
		}
	}
	return in
}

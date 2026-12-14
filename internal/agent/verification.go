package agent

import (
	"regexp"
	"strings"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
)

// verificationLine is the line the verify-change skill writes in a task
// comment (design section 5 of the gated auto-merge).
var verificationLine = regexp.MustCompile(`(?m)^Verification:[ \t]+(pass|fail|skip)[ \t]+([0-9a-fA-F]{7,64})[ \t]*\r?$`)

// Verification results the skill can leave.
const (
	verifyPass = "pass"
	verifyFail = "fail"
	verifySkip = "skip"
)

// verdict is the verification result that counts for a branch tip. The zero
// value means none did.
type verdict struct {
	// result is verifyPass, verifyFail or verifySkip, "" when no line counts.
	result string
	// line is the accepted line as written, for the record comment.
	line string
}

// verdictFor returns the newest verification line for tip that an agent of the
// task wrote. A line counts only when its SHA is the tip, so a result is never
// reused after the branch moved, and only when its comment was written by the
// actor of one of the task's sessions (the owner's or milepost's own comments do
// not count). Nothing is read from the session's Actor field: that is who
// started the session, not the agent.
func verdictFor(d *model.TaskDetail, tip string) verdict {
	if tip == "" {
		return verdict{}
	}
	actors := map[string]bool{}
	for _, a := range d.AgentSessions {
		actors[model.RefineActorFor(a.Backend)] = true
	}
	var best verdict
	var at time.Time
	found := false
	for _, c := range d.Comments {
		if !actors[c.Actor] {
			continue
		}
		for _, m := range verificationLine.FindAllStringSubmatch(c.Body, -1) {
			if !strings.EqualFold(m[2], tip) {
				continue
			}
			// The last matching line of the newest comment wins.
			if !found || !c.CreatedAt.Before(at) {
				at, best, found = c.CreatedAt, verdict{result: m[1], line: strings.TrimSpace(m[0])}, true
			}
		}
	}
	return best
}

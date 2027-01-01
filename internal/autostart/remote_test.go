package autostart

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/agent"
	"github.com/ksoichiro/milepost/internal/model"
)

// remote puts the tasks with these numbers on a Remote Runner. away holds the
// tasks whose runner is offline.
func (f *fixture) remote(numbers ...int64) (away map[int64]bool) {
	on := map[int64]bool{}
	for _, n := range numbers {
		on[n] = true
	}
	for i := range f.st.candidates {
		if on[f.st.candidates[i].DisplayID.Number] {
			f.st.candidates[i].RepoPath = ""
		}
	}
	away = map[int64]bool{}
	f.s.SetRemote(func(_ context.Context, id model.DisplayID, _ string) (agent.StartPlace, error) {
		if !on[id.Number] {
			return agent.StartPlace{}, nil
		}
		p := agent.StartPlace{Remote: true, RunnerID: "studio"}
		if away[id.Number] {
			p.Away = "Runner studio is offline"
		}
		return p, nil
	}, func(_ context.Context, c model.AgentResumeCandidate) bool { return away[c.Task.Number] })
	return away
}

func TestTickSkipsATaskWithoutARunner(t *testing.T) {
	f := newFixture(t)
	f.add(1, 2)
	away := f.remote(1)
	away[1] = true
	f.tick(1)
	f.wantStarts("FUDA-2")
	// It is not marked tried.
	f.st.working, away[1] = 0, false
	f.tick(1)
	f.wantStarts("FUDA-2", "FUDA-1")
}

func TestLimitsBelongToTheMachine(t *testing.T) {
	limited := func(f *fixture, runner string) {
		f.s.period = f.now.Add(-time.Hour)
		f.s.limited = map[string]time.Time{limitKey(runner, "claude"): {}}
		f.s.tried, f.s.missing = map[model.DisplayID]bool{}, map[model.DisplayID]bool{}
		f.s.abandoned, f.s.signedOut = map[model.DisplayID]int{}, map[string]bool{}
	}
	for runner, want := range map[string]string{model.LocalRunnerID: "FUDA-2", "studio": "FUDA-1"} {
		t.Run(fmt.Sprint("limit on ", runner), func(t *testing.T) {
			f := newFixture(t)
			f.add(1, 2)
			f.remote(2)
			limited(f, runner)
			f.tick(1)
			f.wantStarts(want)
		})
	}
}

func TestResumeOfARunnerThatIsAwayTakesNoSlot(t *testing.T) {
	f := newFixture(t)
	f.add(1)
	f.st.resumes = []model.AgentResumeCandidate{{SessionID: "s", Task: model.DisplayID{Prefix: "FUDA", Number: 9}, ResumeAt: f.now}}
	away := f.remote()
	f.tick(1)
	f.wantStarts()
	away[9] = true
	f.tick(1)
	f.wantStarts("FUDA-1")
}

func TestTickSkipsTheProjectsOfAServerWithoutTools(t *testing.T) {
	f := newFixture(t)
	f.add(1, 2)
	f.s.SetRemote(func(_ context.Context, id model.DisplayID, _ string) (agent.StartPlace, error) {
		if id.Number == 1 {
			return agent.StartPlace{Away: "claude not found"}, nil
		}
		return agent.StartPlace{Remote: true, RunnerID: "studio"}, nil
	}, func(context.Context, model.AgentResumeCandidate) bool { return false })
	f.tick(1)
	f.wantStarts("FUDA-2")
}

// The status names the backend of the machine whose usage the screens show.
func TestStatusLooksAtTheMachineOfTheDefaultList(t *testing.T) {
	for runner, want := range map[string]string{model.LocalRunnerID: "codex", "studio": "claude"} {
		t.Run(runner, func(t *testing.T) {
			f := newFixture(t)
			f.withFallback()
			f.st.usageRunner = runner
			f.s.limited = map[string]time.Time{limitKey(model.LocalRunnerID, "claude"): f.now.Add(time.Hour)}
			if got := f.status(); got.Backend != want {
				t.Errorf("backend = %q, want %q (%+v)", got.Backend, want, got)
			}
		})
	}
}

package autostart

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/agent"
	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/store"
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
	}, func(_ context.Context, c model.AgentResumeCandidate) agent.StartPlace {
		p := agent.StartPlace{RunnerID: model.LocalRunnerID}
		if on[c.Task.Number] {
			p = agent.StartPlace{Remote: true, RunnerID: "studio"}
		}
		if away[c.Task.Number] {
			p.Away = "offline"
		}
		return p
	})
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
	}, func(context.Context, model.AgentResumeCandidate) agent.StartPlace { return agent.StartPlace{} })
	f.tick(1)
	f.wantStarts("FUDA-2")
}

func (f *fixture) slots(runner string, working, max int) {
	f.st.mu.Lock()
	defer f.st.mu.Unlock()
	if f.st.slots == nil {
		f.st.slots = map[string]model.RunnerSlots{}
	}
	f.st.slots[runner] = model.RunnerSlots{Name: runner, Working: working, Max: max}
}

func TestTickWaitsForASlotOnTheRunner(t *testing.T) {
	for runner, remote := range map[string]int64{"studio": 1, model.LocalRunnerID: 2} {
		t.Run(runner, func(t *testing.T) {
			f := newFixture(t)
			f.st.settings.MaxWorking = 5
			f.add(1, 2)
			f.remote(remote)
			f.slots("studio", 0, 0)
			f.slots(model.LocalRunnerID, 0, 0)
			f.slots(runner, 2, 2)
			f.tick(2)
			// The task of the other runner is not held up.
			f.wantStarts("FUDA-2")
			f.slots(runner, 1, 2)
			f.tick(1)
			f.wantStarts("FUDA-2", "FUDA-1")
			if len(f.st.comments) != 0 {
				t.Fatalf("comments = %v", f.st.comments)
			}
		})
	}
}

func TestReleasedTaskWaitsForASlotOutsideTheWindows(t *testing.T) {
	f := newFixture(t)
	f.add(1)
	f.st.released, f.st.candidates = f.st.candidates, nil
	f.now = f.now.Add(12 * time.Hour)
	f.slots(model.LocalRunnerID, 1, 1)
	f.tick(2)
	f.wantStarts()
	if len(f.st.released) != 1 {
		t.Fatal("the release was given up")
	}
	f.slots(model.LocalRunnerID, 0, 1)
	f.tick(1)
	f.wantStarts("FUDA-1")
}

// The owner started a session between the look at the slots and the start.
func TestStartRefusedByAFullRunnerIsTriedAgain(t *testing.T) {
	f := newFixture(t)
	f.add(1)
	f.starter.fail = map[string]error{"FUDA-1": fmt.Errorf("%w: 1 of 1", store.ErrRunnerFull)}
	f.tick(1)
	f.wantStarts("FUDA-1")
	if len(f.st.comments) != 0 || len(f.st.dropped) != 0 {
		t.Fatalf("comments = %v, dropped = %v", f.st.comments, f.st.dropped)
	}
	f.starter.fail = nil
	f.tick(1)
	f.wantStarts("FUDA-1", "FUDA-1")
}

func TestDueResumesKeepASlotOnTheirRunner(t *testing.T) {
	due := func(f *fixture) {
		f.st.resumes = []model.AgentResumeCandidate{{SessionID: "s", Task: model.DisplayID{Prefix: "FUDA", Number: 9}, ResumeAt: f.now}}
	}
	t.Run("free", func(t *testing.T) {
		f := newFixture(t)
		f.st.settings.MaxWorking = 5
		f.add(1, 2)
		f.remote(1, 9)
		due(f)
		f.slots("studio", 1, 2)
		f.tick(1)
		f.wantStarts("FUDA-2")
	})
	// It cannot go on, so it must not keep the last slot of max_working.
	t.Run("full", func(t *testing.T) {
		f := newFixture(t)
		f.st.settings.MaxWorking, f.st.working = 2, 1
		f.add(1, 2)
		f.remote(1, 9)
		due(f)
		f.slots("studio", 1, 1)
		f.tick(1)
		f.wantStarts("FUDA-2")
	})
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

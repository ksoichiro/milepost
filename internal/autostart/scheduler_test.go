package autostart

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/agent"
	"github.com/ksoichiro/milepost/internal/autoresume"
	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/runner"
	"github.com/ksoichiro/milepost/internal/store"
)

// fakeStore keeps the candidates in memory. A successful start removes the
// candidate and counts it as working, as a real session row would.
// firstTask is the display ID of the first candidate fixture.
var firstTask = model.DisplayID{Prefix: "FUDA", Number: 1}.String()

type fakeStore struct {
	mu         sync.Mutex
	settings   model.AutoStartSettings
	working    int
	slots      map[string]model.RunnerSlots
	resumes    []model.AgentResumeCandidate
	candidates []model.AutoStartCandidate
	// released are the candidates outside the windows, dropped the display IDs
	// whose release was given up.
	released []model.AutoStartCandidate
	dropped  []string
	rejected bool
	// rejectedUntil makes a backend rejected until that time; rejected does it
	// for every backend, with no reset time.
	rejectedUntil map[string]time.Time
	usage         map[string]model.AgentRateLimit
	since         []time.Time
	comments      []string
	results       map[string]firstResult
	states        map[string]model.AgentState
	override      *model.AutoStartOverride
	// launchTemplate is the server-wide Launch template.
	launchTemplate string
	// usageRunner is the runner whose usage the screens show; empty is local.
	usageRunner string
}

func (f *fakeStore) UsageRunner(context.Context) (string, error) {
	return cmp.Or(f.usageRunner, model.LocalRunnerID), nil
}

func (f *fakeStore) LaunchTemplate(context.Context) (string, error) { return f.launchTemplate, nil }

type firstResult struct {
	isError bool
	detail  string
}

func (f *fakeStore) setResult(sessionID string, isError bool, detail string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.results == nil {
		f.results = map[string]firstResult{}
	}
	f.results[sessionID] = firstResult{isError, detail}
}

// setState sets the state GetAgentSession reports; a session without one is
// still starting.
func (f *fakeStore) setState(sessionID string, state model.AgentState) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.states == nil {
		f.states = map[string]model.AgentState{}
	}
	f.states[sessionID] = state
}

func (f *fakeStore) GetAgentSession(_ context.Context, sessionID string) (*model.AgentSession, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	state, ok := f.states[sessionID]
	if !ok {
		state = model.AgentStarting
	}
	return &model.AgentSession{ID: sessionID, State: state}, nil
}

func (f *fakeStore) AutoStartOverride(context.Context) (*model.AutoStartOverride, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.override, nil
}

func (f *fakeStore) ExpireAutoStartOverride(_ context.Context, until time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.override != nil && f.override.Until.Equal(until) {
		f.override = nil
	}
	return nil
}

func (f *fakeStore) AgentFirstResult(_ context.Context, sessionID string) (bool, bool, string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	r, ok := f.results[sessionID]
	return ok, r.isError, r.detail, nil
}

func (f *fakeStore) AutoStartSettings(context.Context) (model.AutoStartSettings, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.settings, nil
}

func (f *fakeStore) WorkingAgentSessions(context.Context) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.working, nil
}

func (f *fakeStore) RunnerSlots(context.Context) (map[string]model.RunnerSlots, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := map[string]model.RunnerSlots{}
	maps.Copy(out, f.slots)
	return out, nil
}

func (f *fakeStore) DueAgentResumes(_ context.Context, now time.Time) ([]model.AgentResumeCandidate, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var due []model.AgentResumeCandidate
	for _, c := range f.resumes {
		if !c.ResumeAt.After(now) {
			due = append(due, c)
		}
	}
	return due, nil
}

func (f *fakeStore) AutoStartCandidates(_ context.Context, triedSince time.Time) ([]model.AutoStartCandidate, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.since = append(f.since, triedSince)
	return append([]model.AutoStartCandidate(nil), f.candidates...), nil
}

func (f *fakeStore) ReleasedAutoStartCandidates(context.Context) ([]model.AutoStartCandidate, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]model.AutoStartCandidate(nil), f.released...), nil
}

func (f *fakeStore) DropAutoStartRelease(_ context.Context, id model.DisplayID) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.dropped = append(f.dropped, id.String())
	f.removeReleased(id)
	return nil
}

// removeReleased needs the lock.
func (f *fakeStore) removeReleased(id model.DisplayID) {
	f.released = slices.DeleteFunc(f.released, func(c model.AutoStartCandidate) bool { return c.DisplayID == id })
}

func (f *fakeStore) AgentRateLimitRejectedUntil(_ context.Context, since time.Time, _, backend string) (bool, time.Time, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.since = append(f.since, since)
	if until, ok := f.rejectedUntil[backend]; ok {
		return true, until, nil
	}
	return f.rejected, time.Time{}, nil
}

func (f *fakeStore) LatestAgentRateLimit(_ context.Context, _, backend string) (model.AgentRateLimit, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.usage[backend], nil
}

func (f *fakeStore) AddComment(_ context.Context, actor string, id model.DisplayID, in model.CreateCommentInput) (*model.Comment, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.comments = append(f.comments, fmt.Sprintf("%s %s: %s", actor, id, in.Body))
	return &model.Comment{}, nil
}

type startCall struct {
	actor string
	id    string
	in    agent.StartInput
}

// fakeStarter returns the error in fail for those display IDs and starts the
// others. onStart runs inside Start, before it returns.
type fakeStarter struct {
	mu      sync.Mutex
	st      *fakeStore
	fail    map[string]error
	calls   []startCall
	onStart func(id string)
	// abandoned lists the sessions AbandonStart was called for.
	abandoned  []string
	abandonErr error
	repo       string
}

func (f *fakeStarter) Start(_ context.Context, actor string, id model.DisplayID, in agent.StartInput) (*model.AgentSession, error) {
	f.mu.Lock()
	f.calls = append(f.calls, startCall{actor, id.String(), in})
	failing := f.fail[id.String()]
	onStart := f.onStart
	f.mu.Unlock()
	if onStart != nil {
		onStart(id.String())
	}
	if failing != nil {
		return nil, failing
	}
	f.st.mu.Lock()
	defer f.st.mu.Unlock()
	f.st.working++
	f.st.removeReleased(id)
	for i, c := range f.st.candidates {
		if c.DisplayID == id {
			f.st.candidates = append(f.st.candidates[:i], f.st.candidates[i+1:]...)
			break
		}
	}
	return &model.AgentSession{ID: "s-" + id.String(), State: model.AgentStarting}, nil
}

// AbandonStart gives the task back, as the manager does: the candidate is
// there again and its slot is free.
func (f *fakeStarter) AbandonStart(_ context.Context, actor, sessionID string) error {
	f.mu.Lock()
	f.abandoned = append(f.abandoned, sessionID)
	err := f.abandonErr
	f.mu.Unlock()
	if err != nil {
		return err
	}
	id, _ := model.ParseDisplayID(strings.TrimPrefix(sessionID, "s-"))
	f.st.mu.Lock()
	defer f.st.mu.Unlock()
	f.st.working--
	f.st.candidates = append(f.st.candidates, model.AutoStartCandidate{DisplayID: id, Title: "T", Prefix: "FUDA", RepoPath: f.repo})
	return nil
}

func (f *fakeStarter) ids() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := []string{}
	for _, c := range f.calls {
		out = append(out, c.id)
	}
	return out
}

type fixture struct {
	t       *testing.T
	st      *fakeStore
	starter *fakeStarter
	now     time.Time
	reason  string
	s       *Scheduler
	repo    string
}

// newFixture is Monday 2026-11-02 02:00 in Tokyo, inside a Mon 01:00-06:00
// window, with auto start on and room for one session.
func newFixture(t *testing.T) *fixture {
	t.Helper()
	loc := tokyo(t)
	st := &fakeStore{settings: model.AutoStartSettings{
		Enabled:        true,
		Windows:        []model.AutoStartWindow{{Days: []string{"mon"}, Start: "01:00", End: "06:00"}},
		MaxWorking:     1,
		Model:          "sonnet",
		Effort:         "high",
		PermissionMode: "acceptEdits",
		AppURL:         "https://h/fuda/",
	}}
	f := &fixture{t: t, st: st, starter: &fakeStarter{st: st, fail: map[string]error{}},
		now: time.Date(2026, 11, 2, 2, 0, 0, 0, loc), repo: t.TempDir()}
	f.starter.repo = f.repo
	f.s = New(st, f.starter, func() string { return f.reason }, func() time.Time { return f.now })
	f.s.SetDefaultLanguage("Japanese")
	return f
}

func (f *fixture) add(numbers ...int64) {
	for _, n := range numbers {
		f.st.candidates = append(f.st.candidates, model.AutoStartCandidate{
			DisplayID: model.DisplayID{Prefix: "FUDA", Number: n}, Title: "T", Prefix: "FUDA", RepoPath: f.repo})
	}
}

// failing makes the starts of these display IDs fail with "boom".
func (f *fixture) failing(ids ...string) {
	for _, id := range ids {
		f.starter.fail[id] = errors.New("boom")
	}
}

func (f *fixture) tick(n int) {
	for range n {
		f.s.Tick(f.t.Context())
	}
}

func (f *fixture) status() model.AutoStartStatus {
	f.t.Helper()
	got, err := f.s.Status(f.t.Context())
	if err != nil {
		f.t.Fatal(err)
	}
	return got
}

func (f *fixture) wantStarts(want ...string) {
	f.t.Helper()
	if want == nil {
		want = []string{}
	}
	if got := f.starter.ids(); fmt.Sprint(got) != fmt.Sprint(want) {
		f.t.Errorf("started %v, want %v", got, want)
	}
}

func TestTickStartsUpToMax(t *testing.T) {
	f := newFixture(t)
	f.st.settings.MaxWorking = 2
	f.st.working = 1
	f.add(1, 2, 3)
	f.s.Tick(t.Context())
	f.wantStarts("FUDA-1")
	c := f.starter.calls[0]
	want := agent.StartInput{Prompt: "Work on " + firstTask + ". Reply in Japanese.", Backend: "claude", Model: "sonnet", Effort: "high",
		PermissionMode: "acceptEdits", Trigger: model.AgentTriggerSchedule, WithinRunnerLimit: true}
	if c.actor != "milepost-auto-start" || !reflect.DeepEqual(c.in, want) {
		t.Errorf("call = %+v, want actor milepost-auto-start and %+v", c, want)
	}
	start := time.Date(2026, 11, 2, 1, 0, 0, 0, f.now.Location())
	for _, s := range f.st.since {
		if !s.Equal(start) {
			t.Errorf("queried since %v, want the period start %v", s, start)
		}
	}
}

func TestTickRendersURL(t *testing.T) {
	f := newFixture(t)
	f.st.launchTemplate = "{title} {url}"
	f.add(1)
	f.s.Tick(t.Context())
	f.wantStarts("FUDA-1")
	if got := f.starter.calls[0].in.Prompt; got != "T https://h/fuda/p/FUDA/tasks/FUDA-1" {
		t.Errorf("prompt = %q", got)
	}
}

func TestRenderPromptIsOnePass(t *testing.T) {
	c := model.AutoStartCandidate{DisplayID: model.DisplayID{Prefix: "FUDA", Number: 1}, Title: "{id}", Prefix: "FUDA"}
	if got := renderPrompt("{id} {title} {other}", c, "https://h", "English"); got != firstTask+" {id} {other}" {
		t.Errorf("prompt = %q", got)
	}
}

func TestTickOutsideWindow(t *testing.T) {
	f := newFixture(t)
	f.now = f.now.Add(4 * time.Hour) // 06:00, the exclusive end
	f.add(1)
	f.s.Tick(t.Context())
	f.wantStarts()
}

func TestTickDisabled(t *testing.T) {
	f := newFixture(t)
	f.st.settings.Enabled = false
	f.add(1)
	f.s.Tick(t.Context())
	f.wantStarts()
}

func TestTickUnavailable(t *testing.T) {
	f := newFixture(t)
	f.reason = "claude not found"
	f.add(1)
	f.s.Tick(t.Context())
	f.wantStarts()
}

func TestTickTriedOnce(t *testing.T) {
	f := newFixture(t)
	f.failing("FUDA-1")
	f.add(1)
	f.s.Tick(t.Context())
	f.s.Tick(t.Context())
	f.wantStarts("FUDA-1")
	want := "[milepost-auto-start FUDA-1: Auto start failed: boom]"
	if got := fmt.Sprint(f.st.comments); got != want {
		t.Errorf("comments = %s, want %s", got, want)
	}
	// The next occurrence tries it again.
	f.now = f.now.AddDate(0, 0, 7)
	f.s.Tick(t.Context())
	f.wantStarts("FUDA-1", "FUDA-1")
}

func TestTickBackstop(t *testing.T) {
	f := newFixture(t)
	f.st.settings.MaxWorking = 10
	f.add(1, 2, 3, 4, 5, 6, 7)
	f.failing("FUDA-1", "FUDA-2", "FUDA-4", "FUDA-5", "FUDA-6", "FUDA-7")
	f.s.Tick(t.Context())
	// A successful start ends the tick.
	f.wantStarts("FUDA-1", "FUDA-2", "FUDA-3")
	// FUDA-3 is still working on the next tick, which resets the count, so
	// the stop comes after FUDA-6.
	f.s.Tick(t.Context())
	f.wantStarts("FUDA-1", "FUDA-2", "FUDA-3", "FUDA-4", "FUDA-5", "FUDA-6")
	got := f.status()
	if got.State != model.AutoStartStopped || got.Reason != "3 auto starts failed in a row" {
		t.Errorf("status = %+v", got)
	}
	f.s.Tick(t.Context())
	f.wantStarts("FUDA-1", "FUDA-2", "FUDA-3", "FUDA-4", "FUDA-5", "FUDA-6")
}

func TestTickStartsOnePerTick(t *testing.T) {
	f := newFixture(t)
	f.st.settings.MaxWorking = 3
	f.add(1, 2, 3)
	f.s.Tick(t.Context())
	f.wantStarts("FUDA-1")
	f.tick(2)
	f.wantStarts("FUDA-1", "FUDA-2", "FUDA-3")
}

func TestTickBackstopCountsErrorFirstResult(t *testing.T) {
	f := newFixture(t)
	f.st.settings.MaxWorking = 10
	f.add(1, 2, 3, 4)
	for _, id := range []string{"FUDA-1", "FUDA-2", "FUDA-3"} {
		f.s.Tick(t.Context())
		// The first turn ends at once in an error, as a usage limit may.
		f.st.setResult("s-"+id, true, "usage limit "+id)
	}
	f.wantStarts("FUDA-1", "FUDA-2", "FUDA-3")
	f.s.Tick(t.Context())
	f.wantStarts("FUDA-1", "FUDA-2", "FUDA-3")
	got := f.status()
	if got.State != model.AutoStartStopped || got.Reason != "3 auto starts failed in a row" {
		t.Errorf("status = %+v", got)
	}
	want := "[milepost-auto-start FUDA-1: Auto start failed: usage limit FUDA-1 " +
		"milepost-auto-start FUDA-2: Auto start failed: usage limit FUDA-2 " +
		"milepost-auto-start FUDA-3: Auto start failed: usage limit FUDA-3]"
	if got := fmt.Sprint(f.st.comments); got != want {
		t.Errorf("comments = %s, want %s", got, want)
	}
}

// A session that dies after system/init without a result event has no first
// result to read, so its failed state is what counts.
func TestTickBackstopCountsFailedSessionWithoutResult(t *testing.T) {
	f := newFixture(t)
	f.st.settings.MaxWorking = 10
	f.add(1, 2, 3, 4)
	for _, id := range []string{"FUDA-1", "FUDA-2", "FUDA-3"} {
		f.s.Tick(t.Context())
		f.st.setState("s-"+id, model.AgentFailed)
	}
	f.wantStarts("FUDA-1", "FUDA-2", "FUDA-3")
	f.s.Tick(t.Context())
	f.wantStarts("FUDA-1", "FUDA-2", "FUDA-3")
	got := f.status()
	if got.State != model.AutoStartStopped || got.Reason != "3 auto starts failed in a row" {
		t.Errorf("status = %+v", got)
	}
	if len(f.st.comments) != 3 {
		t.Errorf("comments = %v, want 3 failure comments", f.st.comments)
	}
}

// Only failed counts: a session without a result that is still going or
// stopped does not add to the failures.
func TestTickNoResultNotFailedResets(t *testing.T) {
	for _, state := range []model.AgentState{model.AgentStarting, model.AgentRunning, model.AgentStopped} {
		t.Run(string(state), func(t *testing.T) {
			f := newFixture(t)
			f.st.settings.MaxWorking = 10
			f.add(1, 2, 3, 4, 5)
			f.failing("FUDA-1", "FUDA-3", "FUDA-4")
			f.s.Tick(t.Context())
			f.wantStarts("FUDA-1", "FUDA-2")
			f.st.setState("s-FUDA-2", state)
			// Without the reset FUDA-4 would be the third failure in a row.
			f.s.Tick(t.Context())
			f.wantStarts("FUDA-1", "FUDA-2", "FUDA-3", "FUDA-4", "FUDA-5")
		})
	}
}

func TestTickSuccessFirstResultResets(t *testing.T) {
	f := newFixture(t)
	f.st.settings.MaxWorking = 10
	f.add(1, 2, 3, 4, 5)
	f.failing("FUDA-1", "FUDA-3", "FUDA-4")
	f.s.Tick(t.Context())
	f.wantStarts("FUDA-1", "FUDA-2")
	f.st.setResult("s-FUDA-2", false, "done")
	// Without the reset FUDA-4 would be the third failure in a row.
	f.s.Tick(t.Context())
	f.wantStarts("FUDA-1", "FUDA-2", "FUDA-3", "FUDA-4", "FUDA-5")
	if got := f.status(); got.State != model.AutoStartActive {
		t.Errorf("status = %+v, want active", got)
	}
}

func TestTickRereadsSettingsBeforeEachStart(t *testing.T) {
	for _, tt := range []struct {
		name   string
		change func(f *fixture)
	}{
		{"disabled", func(f *fixture) {
			f.st.mu.Lock()
			f.st.settings.Enabled = false
			f.st.mu.Unlock()
		}},
		{"unavailable", func(f *fixture) { f.reason = "claude not found" }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			f.add(1, 2)
			f.failing("FUDA-1")
			f.starter.onStart = func(string) { tt.change(f) }
			f.s.Tick(t.Context())
			f.wantStarts("FUDA-1")
		})
	}
}

func TestTickConflictSkipped(t *testing.T) {
	f := newFixture(t)
	f.st.settings.MaxWorking = 10
	f.add(1, 2, 3, 4)
	f.starter.fail["FUDA-1"] = fmt.Errorf("%w: task FUDA-1 already has a live agent session", store.ErrConflict)
	f.failing("FUDA-2", "FUDA-3")
	f.s.Tick(t.Context())
	// The conflict does not count: two failures, then FUDA-4 starts.
	f.wantStarts("FUDA-1", "FUDA-2", "FUDA-3", "FUDA-4")
	if len(f.st.comments) != 2 {
		t.Errorf("comments = %v, want only the two failures", f.st.comments)
	}
	f.s.Tick(t.Context())
	f.wantStarts("FUDA-1", "FUDA-2", "FUDA-3", "FUDA-4")
}

func TestTickCanceledStartNotCounted(t *testing.T) {
	f := newFixture(t)
	f.add(1, 2)
	f.failing("FUDA-1")
	ctx, cancel := context.WithCancel(t.Context())
	f.starter.onStart = func(string) { cancel() }
	f.s.Tick(ctx)
	f.wantStarts("FUDA-1")
	if len(f.st.comments) != 0 {
		t.Errorf("comments = %v, want none for a start cut short by shutdown", f.st.comments)
	}
}

func TestTickRateLimit(t *testing.T) {
	f := newFixture(t)
	f.st.rejected = true
	f.add(1)
	f.s.Tick(t.Context())
	f.wantStarts()
	got := f.status()
	if got.State != model.AutoStartStopped || got.Reason != "usage limit reached" {
		t.Errorf("status = %+v", got)
	}
}

func TestTickSkipsMissingRepo(t *testing.T) {
	f := newFixture(t)
	f.st.settings.MaxWorking = 10
	f.st.candidates = append(f.st.candidates, model.AutoStartCandidate{
		DisplayID: model.DisplayID{Prefix: "GONE", Number: 1}, Title: "T", Prefix: "GONE",
		RepoPath: filepath.Join(f.repo, "missing")})
	f.add(2, 3, 4)
	f.failing("FUDA-2", "FUDA-3")
	f.s.Tick(t.Context())
	f.wantStarts("FUDA-2", "FUDA-3", "FUDA-4")
	if len(f.st.comments) != 2 {
		t.Errorf("comments = %v, want only the two failures", f.st.comments)
	}
	if got := f.status(); got.State != model.AutoStartActive {
		t.Errorf("status = %+v, want active", got)
	}
}

// noRepos is a runner none of whose repositories are there.
type noRepos struct{ runner.Local }

func (noRepos) CheckDir(context.Context, string) error { return errors.New("not here") }

func TestTickAsksTheRepoReader(t *testing.T) {
	f := newFixture(t)
	f.add(1)
	f.s.SetRepoReader(noRepos{})
	f.s.Tick(t.Context())
	f.wantStarts()
	f.s.SetRepoReader(runner.Local{})
	f.s.Tick(t.Context())
	f.wantStarts("FUDA-1")
}

func TestStatus(t *testing.T) {
	f := newFixture(t)
	loc := f.now.Location()
	f.st.settings.MaxWorking = 2
	f.st.working = 1

	got := f.status()
	until := time.Date(2026, 11, 2, 6, 0, 0, 0, loc)
	if got.State != model.AutoStartActive || got.Until == nil || !got.Until.Equal(until) || got.Next != nil ||
		got.Working != 1 || got.MaxWorking != 2 {
		t.Errorf("active status = %+v", got)
	}

	f.now = time.Date(2026, 11, 2, 7, 0, 0, 0, loc)
	got = f.status()
	next := time.Date(2026, 11, 9, 1, 0, 0, 0, loc)
	if got.State != model.AutoStartWaiting || got.Next == nil || !got.Next.Equal(next) || got.Until != nil {
		t.Errorf("waiting status = %+v", got)
	}

	f.reason = "claude not found"
	got = f.status()
	if got.State != model.AutoStartUnavailable || got.Reason != "claude not found" {
		t.Errorf("unavailable status = %+v", got)
	}

	f.st.settings.Enabled = false
	if got = f.status(); got.State != model.AutoStartOff {
		t.Errorf("disabled status = %+v", got)
	}
}

func TestStatusReportsTheServerTimeZone(t *testing.T) {
	f := newFixture(t)
	tokyo, err := time.LoadLocation("Asia/Tokyo")
	if err != nil {
		t.Skip("no tzdata:", err)
	}
	f.now = time.Date(2026, 11, 2, 2, 0, 0, 0, tokyo)
	for _, enabled := range []bool{true, false} {
		f.st.settings.Enabled = enabled
		got := f.status()
		if got.TimeZone != "JST" || got.UTCOffsetMinutes != 540 {
			t.Errorf("enabled=%v zone = %q, %d; want JST, 540", enabled, got.TimeZone, got.UTCOffsetMinutes)
		}
	}
}

func waitStarts(f *fixture, n int) {
	deadline := time.Now().Add(5 * time.Second)
	for len(f.starter.ids()) < n && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
}

func TestRunTicksAtStartOnWakeAndStops(t *testing.T) {
	f := newFixture(t)
	f.st.settings.MaxWorking = 2
	f.add(1, 2)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		f.s.Run(ctx, time.Hour)
		close(done)
	}()
	// The first tick runs at once, not after the first interval.
	waitStarts(f, 1)
	f.wantStarts("FUDA-1")
	// Wake never blocks, even when called again before the loop reads it.
	f.s.Wake()
	f.s.Wake()
	waitStarts(f, 2)
	f.wantStarts("FUDA-1", "FUDA-2")
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return after ctx ended")
	}
}

// setOverride puts an override of the given mode around the fixture's now:
// from `since` ago until `left` from now.
func (f *fixture) setOverride(mode string, since, left time.Duration) {
	f.st.override = &model.AutoStartOverride{Mode: mode, Since: f.now.Add(-since), Until: f.now.Add(left)}
}

func TestTickManualOnOutsideWindowAndDisabled(t *testing.T) {
	f := newFixture(t)
	f.now = f.now.Add(5 * time.Hour) // 07:00, outside the window
	f.st.settings.Enabled = false
	f.setOverride(model.AutoStartOverrideOn, time.Hour, 2*time.Hour)
	f.add(1)
	f.s.Tick(t.Context())
	f.wantStarts("FUDA-1")
	if c := f.starter.calls[0]; c.actor != "milepost-auto-start" || c.in.Trigger != model.AgentTriggerSchedule {
		t.Errorf("call = %+v, want the scheduler's actor and trigger", c)
	}
	// The override span is the period: candidates and the usage limit are
	// looked at since it began.
	for _, since := range f.st.since {
		if !since.Equal(f.st.override.Since) {
			t.Errorf("queried since %v, want the override start %v", since, f.st.override.Since)
		}
	}
}

func TestTickManualOnStillNeedsAvailableAgents(t *testing.T) {
	f := newFixture(t)
	f.reason = "claude not found"
	f.setOverride(model.AutoStartOverrideOn, time.Hour, time.Hour)
	f.add(1)
	f.s.Tick(t.Context())
	f.wantStarts()
}

func TestTickManualOffInsideWindow(t *testing.T) {
	f := newFixture(t)
	f.setOverride(model.AutoStartOverrideOff, time.Hour, time.Hour)
	f.add(1)
	f.s.Tick(t.Context())
	f.wantStarts()
}

func TestTickExpiredOverrideIsClearedAndWindowsApply(t *testing.T) {
	for _, mode := range []string{model.AutoStartOverrideOn, model.AutoStartOverrideOff} {
		t.Run(mode, func(t *testing.T) {
			f := newFixture(t)
			f.setOverride(mode, 3*time.Hour, 0) // ends exactly now
			f.add(1)
			f.s.Tick(t.Context())
			if f.st.override != nil {
				t.Errorf("override = %+v, want it deleted", f.st.override)
			}
			// Inside the window with auto start enabled, as without an override.
			f.wantStarts("FUDA-1")
		})
	}
}

func TestTickExpiredManualOnOutsideWindowStartsNothing(t *testing.T) {
	f := newFixture(t)
	f.now = f.now.Add(5 * time.Hour)
	f.setOverride(model.AutoStartOverrideOn, 3*time.Hour, 0)
	f.add(1)
	f.s.Tick(t.Context())
	f.wantStarts()
}

func TestTickManualOnTriedOnce(t *testing.T) {
	f := newFixture(t)
	f.now = f.now.Add(5 * time.Hour)
	f.setOverride(model.AutoStartOverrideOn, time.Hour, 2*time.Hour)
	f.failing("FUDA-1")
	f.add(1)
	f.tick(2)
	f.wantStarts("FUDA-1")
}

func TestTickManualOnUsageLimitStops(t *testing.T) {
	f := newFixture(t)
	f.now = f.now.Add(5 * time.Hour)
	f.setOverride(model.AutoStartOverrideOn, time.Hour, 2*time.Hour)
	f.st.rejected = true
	f.add(1)
	f.s.Tick(t.Context())
	f.wantStarts()
	got := f.status()
	if got.State != model.AutoStartStopped || got.Reason != "usage limit reached" || got.Override == nil {
		t.Errorf("status = %+v", got)
	}
}

func TestTickClearedOverrideEndsManualOn(t *testing.T) {
	f := newFixture(t)
	f.now = f.now.Add(5 * time.Hour)
	f.setOverride(model.AutoStartOverrideOn, time.Hour, 2*time.Hour)
	f.add(1, 2)
	f.s.Tick(t.Context())
	f.st.override = nil // the owner cleared it
	f.s.Tick(t.Context())
	f.wantStarts("FUDA-1")
}

func TestStatusWithOverride(t *testing.T) {
	f := newFixture(t)
	f.now = f.now.Add(5 * time.Hour) // 07:00, outside the window
	f.st.settings.Enabled = false
	f.setOverride(model.AutoStartOverrideOn, time.Hour, 2*time.Hour)
	got := f.status()
	if got.State != model.AutoStartActive || got.Override == nil || got.Override.Mode != "on" ||
		got.Until == nil || !got.Until.Equal(f.st.override.Until) {
		t.Errorf("manual on status = %+v", got)
	}

	f.setOverride(model.AutoStartOverrideOff, time.Hour, 2*time.Hour)
	got = f.status()
	if got.State != model.AutoStartOff || got.Override == nil || got.Override.Mode != "off" ||
		got.Until == nil || !got.Until.Equal(f.st.override.Until) {
		t.Errorf("manual off status = %+v", got)
	}

	// An override that has ended is not reported, even before a tick deletes it.
	f.setOverride(model.AutoStartOverrideOn, 3*time.Hour, 0)
	if got = f.status(); got.Override != nil || got.State != model.AutoStartOff {
		t.Errorf("expired status = %+v", got)
	}
}

// withFallback puts Codex after Claude Code with its own choices.
func (f *fixture) withFallback() {
	f.st.settings.Fallbacks = []model.AutoStartBackend{{Backend: "codex", Model: "gpt-x", Effort: "low", PermissionMode: "workspace-write"}}
}

func (f *fixture) backendsStarted() []string {
	f.starter.mu.Lock()
	defer f.starter.mu.Unlock()
	out := []string{}
	for _, c := range f.starter.calls {
		out = append(out, c.in.Backend+"/"+c.in.Model+"/"+c.in.PermissionMode)
	}
	return out
}

func TestFallbackUsedWhileFirstBackendIsRejected(t *testing.T) {
	f := newFixture(t)
	f.withFallback()
	f.st.rejectedUntil = map[string]time.Time{"claude": f.now.Add(time.Hour)}
	var switched []model.AutoStartSwitch
	f.s.SetSwitchNotifier(func(w model.AutoStartSwitch) { switched = append(switched, w) })
	f.add(1)
	f.s.Tick(t.Context())
	if got := fmt.Sprint(f.backendsStarted()); got != "[codex/gpt-x/workspace-write]" {
		t.Errorf("started on %s", got)
	}
	if len(switched) != 1 || switched[0].From != "claude" || switched[0].To != "codex" || switched[0].DisplayID != "FUDA-1" {
		t.Errorf("switched = %+v", switched)
	}
	if got := fmt.Sprint(f.st.comments); !strings.Contains(got, "used Codex because Claude Code is at its usage limit") {
		t.Errorf("comments = %s", got)
	}
	got := f.status()
	if got.State != model.AutoStartActive || got.Backend != "codex" || got.Reason != "Claude Code usage limit reached, using Codex" {
		t.Errorf("status = %+v", got)
	}
}

func TestFallbackGoesBackWhenTheFirstBackendResets(t *testing.T) {
	f := newFixture(t)
	f.withFallback()
	f.st.settings.MaxWorking = 10
	f.st.rejectedUntil = map[string]time.Time{"claude": f.now.Add(30 * time.Minute)}
	f.add(1, 2)
	f.s.Tick(t.Context())
	f.now = f.now.Add(time.Hour)
	f.s.Tick(t.Context())
	want := "[codex/gpt-x/workspace-write claude/sonnet/acceptEdits]"
	if got := fmt.Sprint(f.backendsStarted()); got != want {
		t.Errorf("started on %s, want %s", got, want)
	}
}

func TestFallbackSkipsBackendWhosePlanUsageIsFull(t *testing.T) {
	f := newFixture(t)
	f.withFallback()
	f.st.usage = map[string]model.AgentRateLimit{"claude": {
		FiveHour: &model.RateLimitWindow{Utilization: 1, ResetsAt: f.now.Add(time.Hour)}}}
	f.add(1)
	f.s.Tick(t.Context())
	if got := fmt.Sprint(f.backendsStarted()); got != "[codex/gpt-x/workspace-write]" {
		t.Errorf("started on %s", got)
	}
	// A full window that has reset is no limit.
	f.st.usage["claude"] = model.AgentRateLimit{FiveHour: &model.RateLimitWindow{Utilization: 1, ResetsAt: f.now.Add(-time.Minute)}}
	if got := f.status(); got.Backend != "claude" {
		t.Errorf("status = %+v", got)
	}
}

func TestEveryBackendLimitedStopsUntilTheEarliestReset(t *testing.T) {
	f := newFixture(t)
	f.withFallback()
	f.st.rejectedUntil = map[string]time.Time{"claude": f.now.Add(2 * time.Hour), "codex": f.now.Add(time.Hour)}
	f.add(1)
	f.s.Tick(t.Context())
	f.wantStarts()
	got := f.status()
	if got.State != model.AutoStartStopped || got.Reason != "usage limit reached" || got.Until == nil || !got.Until.Equal(f.now.Add(time.Hour)) {
		t.Errorf("status = %+v", got)
	}
	// Codex is back an hour later, inside the same period.
	f.now = f.now.Add(time.Hour + time.Minute)
	f.s.Tick(t.Context())
	f.wantStarts("FUDA-1")
}

func TestFirstTurnUsageLimitIsAbandonedAndRetriedOnTheNextBackend(t *testing.T) {
	f := newFixture(t)
	f.st.settings.MaxWorking = 10
	f.withFallback()
	f.add(1)
	f.s.Tick(t.Context())
	f.st.setResult("s-FUDA-1", true, "Claude usage limit reached|resets at 3pm (Asia/Tokyo)")
	f.s.Tick(t.Context())
	// The retry is a new session, whose first turn has not ended.
	delete(f.st.results, "s-FUDA-1")
	f.s.Tick(t.Context())
	if got := fmt.Sprint(f.starter.abandoned); got != "[s-FUDA-1]" {
		t.Errorf("abandoned %s", got)
	}
	want := "[claude/sonnet/acceptEdits codex/gpt-x/workspace-write]"
	if got := fmt.Sprint(f.backendsStarted()); got != want {
		t.Errorf("started on %s, want %s", got, want)
	}
	// Not a failed start: no Auto start failed comment, no count towards the backstop.
	for _, c := range f.st.comments {
		if strings.Contains(c, "Auto start failed") {
			t.Errorf("comment %q", c)
		}
	}
	if f.s.failures != 0 {
		t.Errorf("failures = %d", f.s.failures)
	}
}

func TestFirstTurnUsageLimitWithOneBackendKeepsTheOldBehavior(t *testing.T) {
	f := newFixture(t)
	f.st.settings.MaxWorking = 10
	f.add(1)
	f.s.Tick(t.Context())
	f.st.setResult("s-FUDA-1", true, "Claude usage limit reached")
	f.s.Tick(t.Context())
	if len(f.starter.abandoned) != 0 {
		t.Errorf("abandoned %v", f.starter.abandoned)
	}
	if got := fmt.Sprint(f.st.comments); !strings.Contains(got, "Auto start failed: Claude usage limit reached") {
		t.Errorf("comments = %s", got)
	}
}

func TestOtherFirstTurnErrorsAreNotAbandoned(t *testing.T) {
	f := newFixture(t)
	f.st.settings.MaxWorking = 10
	f.withFallback()
	f.add(1)
	f.s.Tick(t.Context())
	f.st.setResult("s-FUDA-1", true, "something else broke")
	f.s.Tick(t.Context())
	if len(f.starter.abandoned) != 0 {
		t.Errorf("abandoned %v", f.starter.abandoned)
	}
}

func TestAbandonIsBoundedByTheNumberOfBackends(t *testing.T) {
	f := newFixture(t)
	f.st.settings.MaxWorking = 10
	f.withFallback()
	f.add(1)
	for range 6 {
		f.s.Tick(t.Context())
		f.st.setResult("s-FUDA-1", true, "usage limit reached")
	}
	if len(f.starter.abandoned) > 1 {
		t.Errorf("abandoned %v", f.starter.abandoned)
	}
	if got := len(f.starter.calls); got > 2 {
		t.Errorf("%d starts", got)
	}
}

func TestAbandonFailureCountsAsAFailedStart(t *testing.T) {
	f := newFixture(t)
	f.st.settings.MaxWorking = 10
	f.withFallback()
	f.starter.abandonErr = errors.New("worktree busy")
	f.add(1)
	f.s.Tick(t.Context())
	f.st.setResult("s-FUDA-1", true, "usage limit reached")
	f.s.Tick(t.Context())
	if got := fmt.Sprint(f.st.comments); !strings.Contains(got, "Auto start failed") {
		t.Errorf("comments = %s", got)
	}
}

// taskOne is the display ID of the first fixture task.
var taskOne = model.DisplayID{Prefix: "FUDA", Number: 1}.String()

func TestTickManualOnFallsBackWhileFirstBackendIsRejected(t *testing.T) {
	f := newFixture(t)
	f.now = f.now.Add(5 * time.Hour)
	f.setOverride(model.AutoStartOverrideOn, time.Hour, 2*time.Hour)
	f.withFallback()
	f.st.rejectedUntil = map[string]time.Time{"claude": f.now.Add(time.Hour)}
	f.add(1)
	f.s.Tick(t.Context())
	if got := fmt.Sprint(f.backendsStarted()); got != "[codex/gpt-x/workspace-write]" {
		t.Errorf("started on %s", got)
	}
	got := f.status()
	if got.State != model.AutoStartActive || got.Backend != "codex" || got.Reason != "Claude Code usage limit reached, using Codex" {
		t.Errorf("status = %+v", got)
	}
}

func TestStartFailedAtTheUsageLimitIsRetriedOnTheNextBackend(t *testing.T) {
	f := newFixture(t)
	f.now = f.now.Add(5 * time.Hour)
	f.setOverride(model.AutoStartOverrideOn, time.Hour, 2*time.Hour)
	f.withFallback()
	f.starter.fail[taskOne] = errors.New("claude exited before init: Claude AI usage limit reached")
	// The next backend starts it.
	f.starter.onStart = func(string) {
		// Runs after Start read the error for this call, so the first call
		// fails and the retry succeeds.
		f.starter.mu.Lock()
		delete(f.starter.fail, taskOne)
		f.starter.mu.Unlock()
	}
	f.add(1)
	f.s.Tick(t.Context())
	if got := fmt.Sprint(f.backendsStarted()); got != "[claude/sonnet/acceptEdits codex/gpt-x/workspace-write]" {
		t.Errorf("started on %s", got)
	}
	for _, c := range f.st.comments {
		if strings.Contains(c, "Auto start failed") {
			t.Errorf("comment %q", c)
		}
	}
	if f.s.failures != 0 {
		t.Errorf("failures = %d", f.s.failures)
	}
}

func TestStartFailedWithRejectionOnRecordIsRetriedOnTheNextBackend(t *testing.T) {
	f := newFixture(t)
	f.withFallback()
	f.starter.fail[taskOne] = errors.New("boom")
	f.starter.onStart = func(string) {
		f.st.mu.Lock()
		defer f.st.mu.Unlock()
		if f.st.rejectedUntil == nil {
			f.st.rejectedUntil = map[string]time.Time{"claude": f.now.Add(time.Hour)}
			f.starter.mu.Lock()
			delete(f.starter.fail, taskOne)
			f.starter.mu.Unlock()
		}
	}
	f.add(1)
	f.s.Tick(t.Context())
	if got := fmt.Sprint(f.backendsStarted()); got != "[claude/sonnet/acceptEdits codex/gpt-x/workspace-write]" {
		t.Errorf("started on %s", got)
	}
	if f.s.failures != 0 {
		t.Errorf("failures = %d", f.s.failures)
	}
	for _, c := range f.st.comments {
		if strings.Contains(c, "Auto start failed") {
			t.Errorf("comment %q", c)
		}
	}
}

func TestStartFailureWithOneBackendStillCounts(t *testing.T) {
	f := newFixture(t)
	f.starter.fail[taskOne] = errors.New("Claude AI usage limit reached")
	f.add(1)
	f.s.Tick(t.Context())
	if f.s.failures != 1 {
		t.Errorf("failures = %d", f.s.failures)
	}
}

func TestFailedSessionWithoutResultIsAbandonedWhenPlanUsageIsFull(t *testing.T) {
	f := newFixture(t)
	f.st.settings.MaxWorking = 10
	f.withFallback()
	f.add(1)
	f.s.Tick(t.Context())
	// The session died after init with no result, and the plan usage shows why.
	f.st.setState("s-"+taskOne, model.AgentFailed)
	f.st.usage = map[string]model.AgentRateLimit{"claude": {
		FiveHour: &model.RateLimitWindow{Utilization: 1, ResetsAt: f.now.Add(time.Hour)}}}
	f.s.Tick(t.Context())
	if got := fmt.Sprint(f.starter.abandoned); got != "[s-"+taskOne+"]" {
		t.Errorf("abandoned %s", got)
	}
	want := "[claude/sonnet/acceptEdits codex/gpt-x/workspace-write]"
	if got := fmt.Sprint(f.backendsStarted()); got != want {
		t.Errorf("started on %s, want %s", got, want)
	}
}

func TestTickReservesSlotsForUpcomingResumes(t *testing.T) {
	f := newFixture(t)
	f.st.settings.MaxWorking = 2
	f.st.working = 1
	f.st.resumes = []model.AgentResumeCandidate{{ResumeAt: f.now.Add(store.AgentResumeMargin)}}
	f.add(1)
	f.tick(1)
	f.wantStarts()
	if got := f.status(); got.Working != 1 || got.Reserved != 1 {
		t.Fatalf("status working=%d reserved=%d, want 1 and 1", got.Working, got.Reserved)
	}
	f.st.resumes = append(f.st.resumes, model.AgentResumeCandidate{ResumeAt: f.now})
	if got := f.status(); got.Reserved != 1 {
		t.Fatalf("reserved=%d, want 1 available slot", got.Reserved)
	}
}

func TestTickDoesNotReserveDistantResume(t *testing.T) {
	f := newFixture(t)
	f.st.resumes = []model.AgentResumeCandidate{{ResumeAt: f.now.Add(24 * time.Hour)}}
	f.add(1)
	f.tick(1)
	f.wantStarts("FUDA-1")
}

type resumeStore struct{ *fakeStore }

func (s resumeStore) TakeAgentResume(_ context.Context, _ string, _ time.Time, _ int) (store.ResumeOutcome, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.resumes = nil
	return store.ResumeSend, nil
}
func (s resumeStore) RestoreAgentResume(context.Context, string, time.Time, string) error { return nil }
func (s resumeStore) AnnounceAgentResumed(context.Context, string) error                  { return nil }
func (s resumeStore) AgentRestartInput(context.Context, string) (model.AgentRestartInput, error) {
	return model.AgentRestartInput{}, nil
}

type blockingSender struct {
	st               *fakeStore
	entered, release chan struct{}
}

func (s blockingSender) SendAutoResume(_ context.Context, _, _ string, _ []string) error {
	close(s.entered)
	<-s.release
	s.st.mu.Lock()
	s.st.working++
	s.st.mu.Unlock()
	return nil
}
func TestResumeAndStartShareSlotDuringSend(t *testing.T) {
	f := newFixture(t)
	f.add(1)
	f.st.resumes = []model.AgentResumeCandidate{{SessionID: "resume", ResumeAt: f.now}}
	var slots sync.Mutex
	f.s.SetSlotMutex(&slots)
	sender := blockingSender{st: f.st, entered: make(chan struct{}), release: make(chan struct{})}
	r := autoresume.New(resumeStore{f.st}, sender, func() string { return "" }, func() time.Time { return f.now })
	r.SetSlotMutex(&slots)
	resumed := make(chan struct{})
	go func() { r.Tick(t.Context()); close(resumed) }()
	<-sender.entered
	started := make(chan struct{})
	go func() { f.s.Tick(t.Context()); close(started) }()
	close(sender.release)
	<-resumed
	<-started
	f.wantStarts()
}

func TestTickLaunchTemplateOrder(t *testing.T) {
	tests := []struct {
		name, project, server, language, kinds, want string
	}{
		{"built-in", "", "", "", "", "Work on " + firstTask + ". Reply in Japanese."},
		{"server", "", "Do {id} in {language}", "", "", "Do " + firstTask + " in Japanese"},
		{"project wins", "P {id}", "Do {id}", "", "", "P " + firstTask},
		{"project language", "", "{language}", "French", "", "French"},
		{"work kinds follow", "P {id}\n", "", "", "Answer the {id} review.", "P " + firstTask + "\n\nAnswer the {id} review."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			f.st.launchTemplate = tt.server
			f.add(1)
			f.st.candidates[0].LaunchTemplate = tt.project
			f.st.candidates[0].Language = tt.language
			f.st.candidates[0].WorkKindInstructions = tt.kinds
			f.s.Tick(t.Context())
			f.wantStarts(firstTask)
			if got := f.starter.calls[0].in.Prompt; got != tt.want {
				t.Errorf("prompt = %q, want %q", got, tt.want)
			}
		})
	}
}

const signedOutDetail = "Failed to authenticate. API Error: 401 Please run /login"

func (f *fixture) noCommentContains(s string) {
	f.t.Helper()
	for _, c := range f.st.comments {
		if strings.Contains(c, s) {
			f.t.Errorf("comment %q contains %q", c, s)
		}
	}
}

func TestFirstTurnSignInFailureSwitchesToTheFallback(t *testing.T) {
	f := newFixture(t)
	f.st.settings.MaxWorking = 10
	f.withFallback()
	var switched []model.AutoStartSwitch
	f.s.SetSwitchNotifier(func(w model.AutoStartSwitch) { switched = append(switched, w) })
	f.add(1)
	f.s.Tick(t.Context())
	f.st.setResult("s-"+taskOne, true, signedOutDetail)
	f.s.Tick(t.Context())
	delete(f.st.results, "s-"+taskOne)
	f.s.Tick(t.Context())
	if got := fmt.Sprint(f.starter.abandoned); got != "[s-"+taskOne+"]" {
		t.Errorf("abandoned %s", got)
	}
	want := "[claude/sonnet/acceptEdits codex/gpt-x/workspace-write]"
	if got := fmt.Sprint(f.backendsStarted()); got != want {
		t.Errorf("started on %s, want %s", got, want)
	}
	if f.s.failures != 0 {
		t.Errorf("failures = %d", f.s.failures)
	}
	f.noCommentContains("Auto start failed")
	if got := fmt.Sprint(f.st.comments); !strings.Contains(got, "used Codex because Claude Code is not signed in") {
		t.Errorf("comments = %s", got)
	}
	if len(switched) != 1 || !switched[0].SignedOut {
		t.Errorf("switched = %+v", switched)
	}
	got := f.status()
	if got.Backend != "codex" || got.Reason != "Claude Code is not signed in, using Codex" {
		t.Errorf("status = %+v", got)
	}
}

func TestStartSignInErrorSwitchesToTheFallback(t *testing.T) {
	f := newFixture(t)
	f.withFallback()
	f.starter.fail[taskOne] = errors.New("claude exited before init: Not logged in · Please run /login")
	f.starter.onStart = func(string) {
		f.starter.mu.Lock()
		delete(f.starter.fail, taskOne)
		f.starter.mu.Unlock()
	}
	f.add(1)
	f.s.Tick(t.Context())
	want := "[claude/sonnet/acceptEdits codex/gpt-x/workspace-write]"
	if got := fmt.Sprint(f.backendsStarted()); got != want {
		t.Errorf("started on %s, want %s", got, want)
	}
	if f.s.failures != 0 {
		t.Errorf("failures = %d", f.s.failures)
	}
	f.noCommentContains("Auto start failed")
}

func TestStartSignInErrorWithoutFallbackStopsNewStartsWithoutCounting(t *testing.T) {
	f := newFixture(t)
	f.st.settings.MaxWorking = 10
	f.starter.fail[taskOne] = errors.New("Not logged in")
	f.add(1, 2, 3, 4)
	f.tick(5)
	f.wantStarts(taskOne)
	if f.s.failures != 0 || f.s.stopped != "" {
		t.Errorf("failures = %d, stopped = %q", f.s.failures, f.s.stopped)
	}
	f.noCommentContains("Auto start failed")
	got := f.status()
	if got.State != model.AutoStartStopped || got.Reason != "not signed in" {
		t.Errorf("status = %+v", got)
	}
	// The backend stays out until the period ends.
	f.now = f.now.Add(time.Hour)
	f.tick(1)
	f.wantStarts(taskOne)
}

func TestFirstTurnSignInFailureWithoutFallbackKeepsTheSession(t *testing.T) {
	f := newFixture(t)
	f.st.settings.MaxWorking = 10
	f.add(1, 2, 3, 4)
	f.tick(1)
	f.st.setResult("s-"+taskOne, true, signedOutDetail)
	f.tick(5)
	f.wantStarts(taskOne)
	if len(f.starter.abandoned) != 0 {
		t.Errorf("abandoned %v", f.starter.abandoned)
	}
	if f.s.failures != 0 || f.s.stopped != "" {
		t.Errorf("failures = %d, stopped = %q", f.s.failures, f.s.stopped)
	}
	f.noCommentContains("Auto start failed")
	if got := f.status(); got.State != model.AutoStartStopped || got.Reason != "not signed in" {
		t.Errorf("status = %+v", got)
	}
}

func TestCodexUnauthorizedIsASignInFailure(t *testing.T) {
	f := newFixture(t)
	f.st.settings.MaxWorking = 10
	f.add(1, 2)
	f.tick(1)
	f.st.setResult("s-"+taskOne, true, "unexpected status 401 Unauthorized: Missing bearer")
	f.tick(3)
	f.wantStarts(taskOne)
	if f.s.failures != 0 {
		t.Errorf("failures = %d", f.s.failures)
	}
}

func TestExpiredLoginIsNotAUsageLimit(t *testing.T) {
	f := newFixture(t)
	f.st.settings.MaxWorking = 10
	f.withFallback()
	f.add(1)
	f.tick(1)
	f.st.setResult("s-"+taskOne, true, "Your login has reached its time limit. Run claude auth login")
	f.tick(1)
	f.noCommentContains("usage limit")
	if got := fmt.Sprint(f.st.comments); !strings.Contains(got, "not signed in") {
		t.Errorf("comments = %s", got)
	}
}

func TestSignInFailureIsBoundedByTheNumberOfBackends(t *testing.T) {
	f := newFixture(t)
	f.st.settings.MaxWorking = 10
	f.withFallback()
	f.add(1)
	for range 6 {
		f.s.Tick(t.Context())
		f.st.setResult("s-"+taskOne, true, signedOutDetail)
	}
	if len(f.starter.abandoned) > 1 {
		t.Errorf("abandoned %v", f.starter.abandoned)
	}
	if got := len(f.starter.calls); got > 2 {
		t.Errorf("%d starts", got)
	}
	if f.s.failures != 0 {
		t.Errorf("failures = %d", f.s.failures)
	}
}

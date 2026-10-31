package autostart

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/ksoichiro/fuda/internal/agent"
	"github.com/ksoichiro/fuda/internal/model"
)

// fakeStore keeps the candidates in memory. A successful start removes the
// candidate and counts it as working, as a real session row would.
type fakeStore struct {
	mu         sync.Mutex
	settings   model.AutoStartSettings
	working    int
	candidates []model.AutoStartCandidate
	rejected   bool
	since      []time.Time
	comments   []string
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

func (f *fakeStore) AutoStartCandidates(_ context.Context, _ []string, triedSince time.Time) ([]model.AutoStartCandidate, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.since = append(f.since, triedSince)
	return append([]model.AutoStartCandidate(nil), f.candidates...), nil
}

func (f *fakeStore) AgentRateLimitRejectedSince(_ context.Context, since time.Time) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.since = append(f.since, since)
	return f.rejected, nil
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

// fakeStarter fails the display IDs in fail and starts the others.
type fakeStarter struct {
	mu    sync.Mutex
	st    *fakeStore
	fail  map[string]bool
	calls []startCall
}

func (f *fakeStarter) Start(_ context.Context, actor string, id model.DisplayID, in agent.StartInput) (*model.AgentSession, error) {
	f.mu.Lock()
	f.calls = append(f.calls, startCall{actor, id.String(), in})
	failing := f.fail[id.String()]
	f.mu.Unlock()
	if failing {
		return nil, errors.New("boom")
	}
	f.st.mu.Lock()
	defer f.st.mu.Unlock()
	f.st.working++
	for i, c := range f.st.candidates {
		if c.DisplayID == id {
			f.st.candidates = append(f.st.candidates[:i], f.st.candidates[i+1:]...)
			break
		}
	}
	return &model.AgentSession{ID: "s-" + id.String(), State: model.AgentStarting}, nil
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
		ProjectIDs:     []string{"p1"},
		Prompt:         "{id} をやって",
		Model:          "sonnet",
		Effort:         "high",
		PermissionMode: "acceptEdits",
		AppURL:         "https://h/fuda/",
	}}
	f := &fixture{t: t, st: st, starter: &fakeStarter{st: st, fail: map[string]bool{}},
		now: time.Date(2026, 11, 2, 2, 0, 0, 0, loc), repo: t.TempDir()}
	f.s = New(st, f.starter, func() string { return f.reason }, func() time.Time { return f.now })
	return f
}

func (f *fixture) add(numbers ...int64) {
	for _, n := range numbers {
		f.st.candidates = append(f.st.candidates, model.AutoStartCandidate{
			DisplayID: model.DisplayID{Prefix: "FUDA", Number: n}, Title: "T", Prefix: "FUDA", RepoPath: f.repo})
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
	want := agent.StartInput{Prompt: "FUDA-1 をやって", Model: "sonnet", Effort: "high",
		PermissionMode: "acceptEdits", Trigger: model.AgentTriggerSchedule}
	if c.actor != "fuda-auto-start" || c.in != want {
		t.Errorf("call = %+v, want actor fuda-auto-start and %+v", c, want)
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
	f.st.settings.Prompt = "{title} {url}"
	f.add(1)
	f.s.Tick(t.Context())
	f.wantStarts("FUDA-1")
	if got := f.starter.calls[0].in.Prompt; got != "T https://h/fuda/p/FUDA/tasks/FUDA-1" {
		t.Errorf("prompt = %q", got)
	}
}

func TestRenderPromptIsOnePass(t *testing.T) {
	c := model.AutoStartCandidate{DisplayID: model.DisplayID{Prefix: "FUDA", Number: 1}, Title: "{id}", Prefix: "FUDA"}
	if got := renderPrompt("{id} {title} {other}", c, "https://h"); got != "FUDA-1 {id} {other}" {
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
	f.starter.fail["FUDA-1"] = true
	f.add(1)
	f.s.Tick(t.Context())
	f.s.Tick(t.Context())
	f.wantStarts("FUDA-1")
	want := "[fuda-auto-start FUDA-1: Auto start failed: boom]"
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
	for _, id := range []string{"FUDA-1", "FUDA-2", "FUDA-4", "FUDA-5", "FUDA-6", "FUDA-7"} {
		f.starter.fail[id] = true
	}
	f.s.Tick(t.Context())
	// FUDA-3 resets the count, so the stop comes after FUDA-6.
	f.wantStarts("FUDA-1", "FUDA-2", "FUDA-3", "FUDA-4", "FUDA-5", "FUDA-6")
	got := f.status()
	if got.State != model.AutoStartStopped || got.Reason != "3 auto starts failed in a row" {
		t.Errorf("status = %+v", got)
	}
	f.s.Tick(t.Context())
	f.wantStarts("FUDA-1", "FUDA-2", "FUDA-3", "FUDA-4", "FUDA-5", "FUDA-6")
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
	f.starter.fail["FUDA-2"] = true
	f.starter.fail["FUDA-3"] = true
	f.s.Tick(t.Context())
	f.wantStarts("FUDA-2", "FUDA-3", "FUDA-4")
	if len(f.st.comments) != 2 {
		t.Errorf("comments = %v, want only the two failures", f.st.comments)
	}
	if got := f.status(); got.State != model.AutoStartActive {
		t.Errorf("status = %+v, want active", got)
	}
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

func TestRunTicksOnWakeAndStops(t *testing.T) {
	f := newFixture(t)
	f.add(1)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		f.s.Run(ctx, time.Hour)
		close(done)
	}()
	// Wake never blocks, even when called again before the loop reads it.
	f.s.Wake()
	f.s.Wake()
	deadline := time.Now().Add(5 * time.Second)
	for len(f.starter.ids()) == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	f.wantStarts("FUDA-1")
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return after ctx ended")
	}
}

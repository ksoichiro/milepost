package refine

import (
	"errors"
	"strings"
	"testing"

	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/store"
)

// newBothManager returns a manager with claude as the default backend and a
// second runner for codex.
func newBothManager(t *testing.T, s *store.Store, cfg Config) (m *Manager, claude, codex *fakeRunner) {
	t.Helper()
	claude, codex = newFakeRunner(), newFakeRunner()
	cfg.MaxConcurrent = 2
	m = newTestManager(t, s, claude, cfg)
	m.AddBackend(model.RefineBackendCodex, codex, "/usr/bin/codex", "")
	return m, claude, codex
}

func TestStartOnPicksTheRunner(t *testing.T) {
	s := newStore(t)
	newProject(t, s, "MGR", model.CreateProjectInput{})
	id := newTask(t, s, "MGR")
	m, _, codex := newBothManager(t, s, Config{})

	r, err := m.StartOn(t.Context(), "owner", id, model.RefineBackendCodex)
	if err != nil {
		t.Fatal(err)
	}
	if r.Backend != model.RefineBackendCodex {
		t.Errorf("backend = %q, want codex", r.Backend)
	}
	codex.next(t).reply <- result{out: Output{Title: "T", Body: "B"}}
	waitState(t, s, id, model.RefinementSucceeded)
	// The comment's author names the CLI that wrote the proposal.
	if cm := lastComment(t, s, id); cm == nil || cm.Actor != model.RefineCodexActor {
		t.Errorf("comment = %+v, want actor %s", cm, model.RefineCodexActor)
	}
	d, err := s.GetTask(t.Context(), id)
	if err != nil || d.Refinements[0].Backend != model.RefineBackendCodex {
		t.Errorf("refinements = %+v, %v; want backend codex kept", d.Refinements, err)
	}
}

func TestStartWithoutChoiceUsesDefaultBackend(t *testing.T) {
	s := newStore(t)
	newProject(t, s, "MGR", model.CreateProjectInput{})
	id := newTask(t, s, "MGR")
	claude, codex := newFakeRunner(), newFakeRunner()
	m := newTestManager(t, s, codex, Config{Backend: model.RefineBackendCodex, MaxConcurrent: 2})
	m.AddBackend(model.RefineBackendClaude, claude, "/usr/bin/claude", "")

	r, err := m.Start(t.Context(), "owner", id)
	if err != nil {
		t.Fatal(err)
	}
	if r.Backend != model.RefineBackendCodex {
		t.Errorf("backend = %q, want the server default codex", r.Backend)
	}
	codex.next(t).reply <- result{out: Output{Title: "T", Body: "B"}}
	waitState(t, s, id, model.RefinementSucceeded)
}

func TestStartOnRejectsUnknownAndUnavailableBackends(t *testing.T) {
	s := newStore(t)
	newProject(t, s, "MGR", model.CreateProjectInput{})
	id := newTask(t, s, "MGR")
	claude := newFakeRunner()
	m := newTestManager(t, s, claude, Config{MaxConcurrent: 1})
	m.AddBackend(model.RefineBackendCodex, newFakeRunner(), "", "codex not found")

	if _, err := m.StartOn(t.Context(), "owner", id, "gemini"); !errors.Is(err, store.ErrInvalid) {
		t.Errorf("unknown backend err = %v, want ErrInvalid", err)
	}
	_, err := m.StartOn(t.Context(), "owner", id, model.RefineBackendCodex)
	if !errors.Is(err, ErrUnavailable) || !strings.Contains(err.Error(), "codex not found") {
		t.Errorf("err = %v, want ErrUnavailable with the codex reason", err)
	}
	d, err := s.GetTask(t.Context(), id)
	if err != nil || len(d.Refinements) != 0 {
		t.Errorf("refinements = %d, %v; want none left behind", len(d.Refinements), err)
	}
	st, err := m.Status(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if !st.Available || st.DefaultBackend != model.RefineBackendClaude || len(st.Backends) != 2 ||
		!st.Backends[0].Available || st.Backends[1].Available || st.Backends[1].Reason != "codex not found" {
		t.Errorf("status = %+v, want claude available and codex not", st)
	}
}

func TestStartAutoUsesTheProjectBackend(t *testing.T) {
	s := newStore(t)
	newProject(t, s, "MGR", model.CreateProjectInput{RefineAutoBackend: ptr(model.RefineBackendCodex)})
	newProject(t, s, "DEF", model.CreateProjectInput{})
	codexID, defID := newTask(t, s, "MGR"), newTask(t, s, "DEF")
	m, claude, codex := newBothManager(t, s, Config{})

	r, err := m.StartAuto(t.Context(), codexID)
	if err != nil || r.Backend != model.RefineBackendCodex || r.Actor != AutoActor {
		t.Fatalf("StartAuto = %+v, %v; want a codex run by %s", r, err, AutoActor)
	}
	codex.next(t).reply <- result{out: Output{Title: "T", Body: "B"}}
	waitState(t, s, codexID, model.RefinementSucceeded)

	// A project with no choice follows the server default.
	r, err = m.StartAuto(t.Context(), defID)
	if err != nil || r.Backend != model.RefineBackendClaude {
		t.Fatalf("StartAuto = %+v, %v; want a claude run", r, err)
	}
	claude.next(t).reply <- result{out: Output{Title: "T", Body: "B"}}
	waitState(t, s, defID, model.RefinementSucceeded)
}

func TestModelsAreKeptPerBackend(t *testing.T) {
	s := newStore(t)
	newProject(t, s, "MGR", model.CreateProjectInput{})
	id := newTask(t, s, "MGR")
	m, claude, codex := newBothManager(t, s, Config{Model: "sonnet", CodexModel: "gpt-5.5"})

	if _, err := m.StartOn(t.Context(), "owner", id, model.RefineBackendCodex); err != nil {
		t.Fatal(err)
	}
	c := codex.next(t)
	if c.in.Model != "gpt-5.5" {
		t.Errorf("codex model = %q, want gpt-5.5 and never a Claude alias", c.in.Model)
	}
	c.reply <- result{out: Output{Title: "T", Body: "B"}}
	waitState(t, s, id, model.RefinementSucceeded)

	// The model stored for one backend does not leak into the other.
	if err := s.SetRefineModel(t.Context(), "owner", "opus"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetRefineCodexModel(t.Context(), "owner", "gpt-5.4"); err != nil {
		t.Fatal(err)
	}
	other := newTask(t, s, "MGR")
	if _, err := m.StartOn(t.Context(), "owner", other, model.RefineBackendClaude); err != nil {
		t.Fatal(err)
	}
	c = claude.next(t)
	if c.in.Model != "opus" {
		t.Errorf("claude model = %q, want the stored opus", c.in.Model)
	}
	c.reply <- result{out: Output{Title: "T", Body: "B"}}
	waitState(t, s, other, model.RefinementSucceeded)
}

func TestUpdateSettingsProbesCodexModelsWithCodex(t *testing.T) {
	s := newStore(t)
	m, claude, codex := newBothManager(t, s, Config{})

	got, err := m.UpdateSettings(t.Context(), "owner", model.UpdateSettingsInput{
		RefineCodexModel: ptr("gpt-5.5"), RefineCodexCheckModel: ptr("gpt-5.4-mini"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if c := codex.checkedModels(); len(c) != 2 {
		t.Errorf("codex probed = %q, want both models", c)
	}
	if c := claude.checkedModels(); len(c) != 0 {
		t.Errorf("claude probed = %q, want none", c)
	}
	if got.RefineCodexModel == nil || *got.RefineCodexModel != "gpt-5.5" ||
		got.RefineCodexCheckModel == nil || *got.RefineCodexCheckModel != "gpt-5.4-mini" || got.RefineModel != nil {
		t.Errorf("settings = %+v", got)
	}
}

func TestSetBackendSwitchesRunnerAndStatus(t *testing.T) {
	s := newStore(t)
	newProject(t, s, "MGR", model.CreateProjectInput{})
	id := newTask(t, s, "MGR")
	claude := newFakeRunner()
	m := newTestManager(t, s, claude, Config{MaxConcurrent: 1})
	m.AddBackend(model.RefineBackendCodex, newFakeRunner(), "", "codex not found")
	if _, err := m.StartOn(t.Context(), "owner", id, model.RefineBackendCodex); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("err = %v, want ErrUnavailable before the switch", err)
	}

	codex := newFakeRunner()
	m.SetBackend(model.RefineBackendCodex, codex, "/new/codex", "")
	st, err := m.Status(t.Context())
	if err != nil || !st.Backends[1].Available {
		t.Fatalf("status = %+v, %v; want codex available", st, err)
	}
	if _, err := m.StartOn(t.Context(), "owner", id, model.RefineBackendCodex); err != nil {
		t.Fatal(err)
	}
	codex.next(t).reply <- result{out: Output{Title: "T", Body: "B"}}
	waitState(t, s, id, model.RefinementSucceeded)

	m.SetBackend(model.RefineBackendCodex, codex, "", "codex gone")
	st, _ = m.Status(t.Context())
	if st.Backends[1].Available || st.Backends[1].Reason != "codex gone" {
		t.Errorf("codex status = %+v, want unavailable with the reason", st.Backends[1])
	}
}

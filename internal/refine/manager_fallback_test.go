package refine

import (
	"strings"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
)

func usageLimit(backend string) result {
	return result{err: &Error{Kind: model.RefineErrorUsageLimit, Reason: backend + " usage limit reached."}}
}

func commentBodies(t *testing.T, m *Manager, id model.DisplayID) []string {
	t.Helper()
	d, err := m.st.GetTask(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, c := range d.Comments {
		out = append(out, c.Body)
	}
	return out
}

func TestAutoRefineRerunsOnTheFallbackAfterUsageLimit(t *testing.T) {
	s := newStore(t)
	newProject(t, s, "MGR", model.CreateProjectInput{})
	id := newTask(t, s, "MGR")
	m, claude, codex := newBothManager(t, s, Config{})
	if err := s.SetRefineAutoFallbacks(t.Context(), "owner", []string{model.RefineBackendCodex}); err != nil {
		t.Fatal(err)
	}

	if _, err := m.StartAuto(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	claude.next(t).reply <- usageLimit("Claude")
	codex.next(t).reply <- result{out: Output{Title: "T", Body: "B"}}
	waitState(t, s, id, model.RefinementSucceeded)

	d, err := s.GetTask(t.Context(), id)
	if err != nil || len(d.Refinements) != 1 || d.Refinements[0].Backend != model.RefineBackendCodex {
		t.Fatalf("refinements = %+v, %v; want one run moved to codex", d.Refinements, err)
	}
	found := false
	for _, b := range commentBodies(t, m, id) {
		found = found || strings.Contains(b, "Codex because Claude Code hit its usage limit")
		if strings.Contains(b, "usage limit reached.") {
			t.Errorf("comment %q: a switched run must not leave a failure comment", b)
		}
	}
	if !found {
		t.Errorf("comments = %q, want the switch noted", commentBodies(t, m, id))
	}
}

func TestAutoRefineAvoidsABackendThatHitTheLimitBefore(t *testing.T) {
	s := newStore(t)
	newProject(t, s, "MGR", model.CreateProjectInput{})
	first, second := newTask(t, s, "MGR"), newTask(t, s, "MGR")
	m, claude, codex := newBothManager(t, s, Config{})
	if err := s.SetRefineAutoFallbacks(t.Context(), "owner", []string{model.RefineBackendCodex}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.StartAuto(t.Context(), first); err != nil {
		t.Fatal(err)
	}
	claude.next(t).reply <- usageLimit("Claude")
	codex.next(t).reply <- result{out: Output{Title: "T", Body: "B"}}
	waitState(t, s, first, model.RefinementSucceeded)

	// The next run does not spend a call on claude, which is known to be limited.
	r, err := m.StartAuto(t.Context(), second)
	if err != nil || r.Backend != model.RefineBackendCodex {
		t.Fatalf("StartAuto = %+v, %v; want codex", r, err)
	}
	codex.next(t).reply <- result{out: Output{Title: "T", Body: "B"}}
	waitState(t, s, second, model.RefinementSucceeded)
	if len(claude.calls) != 0 {
		t.Error("claude was called although it was at its limit")
	}

	// After the cooldown claude is tried again.
	m.now = func() time.Time { return time.Now().Add(usageLimitCooldown + time.Minute) }
	third := newTask(t, s, "MGR")
	r, err = m.StartAuto(t.Context(), third)
	if err != nil || r.Backend != model.RefineBackendClaude {
		t.Fatalf("StartAuto = %+v, %v; want claude again", r, err)
	}
	claude.next(t).reply <- result{out: Output{Title: "T", Body: "B"}}
	waitState(t, s, third, model.RefinementSucceeded)
}

func TestAutoRefineFailsAsUsualWhenEveryBackendIsLimited(t *testing.T) {
	s := newStore(t)
	newProject(t, s, "MGR", model.CreateProjectInput{})
	id := newTask(t, s, "MGR")
	m, claude, codex := newBothManager(t, s, Config{})
	if err := s.SetRefineAutoFallbacks(t.Context(), "owner", []string{model.RefineBackendCodex}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.StartAuto(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	claude.next(t).reply <- usageLimit("Claude")
	codex.next(t).reply <- usageLimit("Codex")
	waitState(t, s, id, model.RefinementFailed)

	d, err := s.GetTask(t.Context(), id)
	if err != nil || d.Refinements[0].ErrorKind == nil || *d.Refinements[0].ErrorKind != model.RefineErrorUsageLimit {
		t.Fatalf("refinements = %+v, %v; want a usage_limit failure", d.Refinements, err)
	}
	if cm := lastComment(t, s, id); cm == nil || !strings.Contains(cm.Body, "Codex usage limit reached") {
		t.Errorf("last comment = %+v, want the usage limit failure", cm)
	}
}

func TestManualRefineNeverSwitchesBackend(t *testing.T) {
	s := newStore(t)
	newProject(t, s, "MGR", model.CreateProjectInput{})
	id := newTask(t, s, "MGR")
	m, claude, codex := newBothManager(t, s, Config{})
	if err := s.SetRefineAutoFallbacks(t.Context(), "owner", []string{model.RefineBackendCodex}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Start(t.Context(), "owner", id); err != nil {
		t.Fatal(err)
	}
	claude.next(t).reply <- usageLimit("Claude")
	waitState(t, s, id, model.RefinementFailed)
	if len(codex.calls) != 0 {
		t.Error("a manual run moved to codex")
	}
}

func TestAutoRefineWithoutFallbacksKeepsTheOldBehavior(t *testing.T) {
	s := newStore(t)
	newProject(t, s, "MGR", model.CreateProjectInput{})
	id := newTask(t, s, "MGR")
	m, claude, codex := newBothManager(t, s, Config{})
	if _, err := m.StartAuto(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	claude.next(t).reply <- usageLimit("Claude")
	waitState(t, s, id, model.RefinementFailed)
	if len(codex.calls) != 0 {
		t.Error("codex was used without a fallback")
	}
}

func TestUpdateSettingsStoresAutoFallbacks(t *testing.T) {
	s := newStore(t)
	m, _, _ := newBothManager(t, s, Config{})
	got, err := m.UpdateSettings(t.Context(), "owner", model.UpdateSettingsInput{RefineAutoFallbacks: ptr([]string{"codex"})})
	if err != nil || len(got.RefineAutoFallbacks) != 1 || got.RefineAutoFallbacks[0] != "codex" {
		t.Fatalf("settings = %+v, %v", got, err)
	}
	if _, err := m.UpdateSettings(t.Context(), "owner", model.UpdateSettingsInput{RefineAutoFallbacks: ptr([]string{"codex", "codex"})}); err == nil {
		t.Error("duplicate fallback accepted")
	}
	got, err = m.UpdateSettings(t.Context(), "owner", model.UpdateSettingsInput{RefineAutoFallbacks: ptr([]string{})})
	if err != nil || got.RefineAutoFallbacks == nil || len(got.RefineAutoFallbacks) != 0 {
		t.Fatalf("cleared = %+v, %v; want an empty list", got, err)
	}
}

func TestSwitchNoteIsNotPartOfLaterPrompts(t *testing.T) {
	s := newStore(t)
	newProject(t, s, "MGR", model.CreateProjectInput{})
	id := newTask(t, s, "MGR")
	m, claude, codex := newBothManager(t, s, Config{})
	if err := s.SetRefineAutoFallbacks(t.Context(), "owner", []string{model.RefineBackendCodex}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.StartAuto(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	claude.next(t).reply <- usageLimit("Claude")
	codex.next(t).reply <- result{out: Output{Title: "T", Body: "B"}}
	waitState(t, s, id, model.RefinementSucceeded)

	if _, err := m.StartOn(t.Context(), "owner", id, model.RefineBackendCodex); err != nil {
		t.Fatal(err)
	}
	c := codex.next(t)
	for _, cm := range c.in.Comments {
		if strings.HasPrefix(cm.Body, model.RefineSwitchCommentPrefix) {
			t.Errorf("prompt carries the switch note %q", cm.Body)
		}
	}
	c.reply <- result{out: Output{Title: "T", Body: "B"}}
}

func TestManualUsageLimitDoesNotLimitAutoRefine(t *testing.T) {
	s := newStore(t)
	newProject(t, s, "MGR", model.CreateProjectInput{})
	manual := newTask(t, s, "MGR")
	m, claude, _ := newBothManager(t, s, Config{})
	if _, err := m.Start(t.Context(), "owner", manual); err != nil {
		t.Fatal(err)
	}
	claude.next(t).reply <- usageLimit("Claude")
	waitState(t, s, manual, model.RefinementFailed)
	if limited, err := m.atLimit(t.Context(), "", model.RefineBackendClaude); err != nil || limited {
		t.Errorf("atLimit = %v, %v; want a manual failure to leave claude free", limited, err)
	}
}

func TestAutoRefineSelectsModelAgainAfterBackendSwitch(t *testing.T) {
	s := newStore(t)
	newProject(t, s, "MGR", model.CreateProjectInput{})
	id := newTask(t, s, "MGR")
	claude := &difficultyRunner{fakeRunner: newFakeRunner(), difficulty: "simple"}
	codex := &difficultyRunner{fakeRunner: newFakeRunner(), difficulty: "simple"}
	m := newTestManager(t, s, claude, Config{MaxConcurrent: 1, Model: "opus", CodexModel: "large"})
	m.AddBackend(model.RefineBackendCodex, codex, "/usr/bin/codex", "")
	if err := s.SetRefineLightModel(t.Context(), "owner", "codex", "mini"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetRefineAutoFallbacks(t.Context(), "owner", []string{model.RefineBackendCodex}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.StartAuto(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	first := claude.next(t)
	if first.in.Model != "haiku" {
		t.Fatalf("claude model = %q", first.in.Model)
	}
	first.reply <- usageLimit("Claude")
	second := codex.next(t)
	if second.in.Model != "mini" {
		t.Fatalf("codex model = %q", second.in.Model)
	}
	second.reply <- result{out: Output{Title: "T", Body: "B"}}
	waitState(t, s, id, model.RefinementSucceeded)
	if cm := lastComment(t, s, id); cm == nil || !strings.Contains(cm.Body, "mini (codex)") {
		t.Fatalf("comment = %+v", cm)
	}
}

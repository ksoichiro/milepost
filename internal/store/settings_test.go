package store

import (
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
)

func TestRefineModelUnsetIsEmpty(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	got, err := s.RefineModel(t.Context())
	if err != nil {
		t.Fatalf("RefineModel: %v", err)
	}
	if got != "" {
		t.Fatalf("RefineModel = %q, want empty", got)
	}
}

func TestSetRefineModelRoundTrip(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := t.Context()
	if err := s.SetRefineModel(ctx, "alice", " opus "); err != nil {
		t.Fatalf("SetRefineModel: %v", err)
	}
	got, err := s.RefineModel(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got != "opus" {
		t.Fatalf("RefineModel = %q, want opus", got)
	}
	if err := s.SetRefineModel(ctx, "bob", "sonnet"); err != nil {
		t.Fatalf("SetRefineModel: %v", err)
	}
	got, err = s.RefineModel(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got != "sonnet" {
		t.Fatalf("RefineModel = %q, want sonnet", got)
	}
	var by string
	if err := s.DB().QueryRow(`SELECT updated_by FROM settings WHERE key = 'refine_model'`).Scan(&by); err != nil {
		t.Fatalf("query: %v", err)
	}
	if by != "bob" {
		t.Fatalf("updated_by = %q, want bob", by)
	}
}

func TestSetRefineModelEmptyDeletes(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := t.Context()
	if err := s.SetRefineModel(ctx, "alice", "opus"); err != nil {
		t.Fatalf("SetRefineModel: %v", err)
	}
	if err := s.SetRefineModel(ctx, "alice", "  "); err != nil {
		t.Fatalf("SetRefineModel empty: %v", err)
	}
	var n int
	if err := s.DB().QueryRow(`SELECT COUNT(*) FROM settings`).Scan(&n); err != nil {
		t.Fatalf("count: %v", err)
	}
	if n != 0 {
		t.Fatalf("settings rows = %d, want 0", n)
	}
	got, err := s.RefineModel(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got != "" {
		t.Fatalf("RefineModel = %q, want empty", got)
	}
}

func TestSetRefineModelInvalid(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := t.Context()
	if err := s.SetRefineModel(ctx, "alice", "opus"); err != nil {
		t.Fatalf("SetRefineModel: %v", err)
	}
	err := s.SetRefineModel(ctx, "alice", "-x")
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("err = %v, want ErrInvalid", err)
	}
	got, err := s.RefineModel(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got != "opus" {
		t.Fatalf("RefineModel = %q, want opus kept", got)
	}
}

func TestExportOmitsSettings(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := t.Context()
	if err := s.SetRefineModel(ctx, "alice", "opus"); err != nil {
		t.Fatalf("SetRefineModel: %v", err)
	}
	snap, err := s.Export(ctx)
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	b, err := json.Marshal(snap)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	if strings.Contains(string(b), "refine_model") {
		t.Fatalf("export contains refine_model: %s", b)
	}
}

func TestPRWatchMinutes(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := t.Context()
	if got, err := s.PRWatchMinutes(ctx); err != nil || got != 30 {
		t.Fatalf("unset = %d, %v; want 30", got, err)
	}
	for _, n := range []int{0, 240} {
		if err := s.SetPRWatchMinutes(ctx, "me", n); err != nil {
			t.Fatalf("set %d: %v", n, err)
		}
		if got, err := s.PRWatchMinutes(ctx); err != nil || got != n {
			t.Errorf("got %d, %v; want %d", got, err, n)
		}
	}
	for _, n := range []int{-1, 241} {
		if err := s.SetPRWatchMinutes(ctx, "me", n); !errors.Is(err, ErrInvalid) {
			t.Errorf("set %d: err = %v, want ErrInvalid", n, err)
		}
	}
}

func TestAgentDefaultsRoundTrip(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := t.Context()
	got, err := s.AgentDefaults(ctx)
	if err != nil || got != (model.AgentDefaults{}) {
		t.Fatalf("unset = %+v, %v", got, err)
	}
	opus, high, plan := " opus ", "high", "plan"
	if err := s.SetAgentDefaults(ctx, "alice", model.AgentDefaultsPatch{Model: &opus, Effort: &high, Mode: &plan}); err != nil {
		t.Fatalf("SetAgentDefaults: %v", err)
	}
	if got, _ = s.AgentDefaults(ctx); got != (model.AgentDefaults{Model: "opus", Effort: "high", Mode: "plan"}) {
		t.Fatalf("stored = %+v", got)
	}
	// Absent fields stay, "" clears.
	empty := ""
	if err := s.SetAgentDefaults(ctx, "bob", model.AgentDefaultsPatch{Effort: &empty}); err != nil {
		t.Fatalf("SetAgentDefaults clear: %v", err)
	}
	if got, _ = s.AgentDefaults(ctx); got != (model.AgentDefaults{Model: "opus", Mode: "plan"}) {
		t.Fatalf("after clear = %+v", got)
	}
	var n int
	if err := s.DB().QueryRow(`SELECT COUNT(*) FROM settings WHERE key = 'agent_effort'`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("agent_effort rows = %d, %v", n, err)
	}
}

func TestAgentDefaultsCodexRoundTrip(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := t.Context()
	opus, codexModel, backend, mode := "opus", "gpt-5.5", "codex", "read-only"
	if err := s.SetAgentDefaults(ctx, "alice", model.AgentDefaultsPatch{Model: &opus, Backend: &backend, CodexModel: &codexModel, CodexMode: &mode}); err != nil {
		t.Fatalf("SetAgentDefaults: %v", err)
	}
	want := model.AgentDefaults{Backend: "codex", Model: "opus", CodexModel: "gpt-5.5", CodexMode: "read-only"}
	if got, _ := s.AgentDefaults(ctx); got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	empty := ""
	if err := s.SetAgentDefaults(ctx, "alice", model.AgentDefaultsPatch{Backend: &empty}); err != nil {
		t.Fatal(err)
	}
	want.Backend = ""
	if got, _ := s.AgentDefaults(ctx); got != want {
		t.Fatalf("after clear got %+v, want %+v", got, want)
	}
}

func TestSetAgentDefaultsInvalidWritesNothing(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := t.Context()
	sonnet, bad := "sonnet", "huge"
	err := s.SetAgentDefaults(ctx, "alice", model.AgentDefaultsPatch{Model: &sonnet, Effort: &bad})
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("err = %v, want ErrInvalid", err)
	}
	if got, _ := s.AgentDefaults(ctx); got != (model.AgentDefaults{}) {
		t.Fatalf("stored = %+v, want nothing", got)
	}
}

func TestRefineCheckModel(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := t.Context()
	if got, err := s.RefineCheckModel(ctx); err != nil || got != "" {
		t.Fatalf("unset = %q, %v", got, err)
	}
	if err := s.SetRefineCheckModel(ctx, "alice", " haiku "); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.RefineCheckModel(ctx); got != "haiku" {
		t.Fatalf("got %q, want haiku", got)
	}
	// The refine model is a separate key.
	got, err := s.RefineModel(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got != "" {
		t.Fatalf("RefineModel = %q, want empty", got)
	}
	if err := s.SetRefineCheckModel(ctx, "alice", "  "); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := s.DB().QueryRow(`SELECT COUNT(*) FROM settings`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("settings rows = %d, %v", n, err)
	}
	if err := s.SetRefineCheckModel(ctx, "alice", "-x"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("err = %v, want ErrInvalid", err)
	}
}

func TestAutoStartSettingsRoundTrip(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := t.Context()

	got, err := s.AutoStartSettings(ctx)
	if err != nil {
		t.Fatalf("AutoStartSettings: %v", err)
	}
	if !reflect.DeepEqual(got, model.DefaultAutoStartSettings()) {
		t.Fatalf("no row: got %+v, want defaults", got)
	}

	in := model.DefaultAutoStartSettings()
	in.Enabled = true
	in.Windows = []model.AutoStartWindow{{Days: []string{"mon", "tue"}, Start: "01:00", End: "06:00"}}
	in.MaxWorking = 3
	in.Model = "opus"
	in.Fallbacks = []model.AutoStartBackend{{Backend: "codex", Model: "gpt-5.5", Effort: "high", PermissionMode: "workspace-write"}}
	in.AppURL = "https://fuda.example.ts.net/"
	if err := s.SetAutoStartSettings(ctx, "alice", in); err != nil {
		t.Fatalf("SetAutoStartSettings: %v", err)
	}
	got, err = s.AutoStartSettings(ctx)
	if err != nil {
		t.Fatalf("AutoStartSettings: %v", err)
	}
	if !reflect.DeepEqual(got, in) {
		t.Fatalf("read back %+v, want %+v", got, in)
	}

	// Invalid input is rejected and the stored value stays.
	bad := in
	bad.MaxWorking = 0
	if err := s.SetAutoStartSettings(ctx, "alice", bad); !errors.Is(err, ErrInvalid) {
		t.Fatalf("invalid set err = %v, want ErrInvalid", err)
	}
	got, _ = s.AutoStartSettings(ctx)
	if !reflect.DeepEqual(got, in) {
		t.Fatalf("after invalid set: %+v, want %+v", got, in)
	}

	// A project_ids key stored by an older version is ignored.
	if _, err := s.DB().Exec(`UPDATE settings SET value = json_set(value, '$.project_ids', json('["gone"]')) WHERE key = 'agent_auto_start'`); err != nil {
		t.Fatal(err)
	}
	got, err = s.AutoStartSettings(ctx)
	if err != nil {
		t.Fatalf("AutoStartSettings with project_ids: %v", err)
	}
	if !reflect.DeepEqual(got, in) {
		t.Fatalf("with legacy project_ids: %+v, want %+v", got, in)
	}
}

func TestRefineAutoStartDelayRoundTrip(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	if got, err := s.RefineAutoStartDelay(t.Context()); err != nil || got != 0 {
		t.Fatalf("unset = %v, %v; want 0", got, err)
	}
	if err := s.SetRefineAutoStartDelay(t.Context(), "owner", 15*time.Minute); err != nil {
		t.Fatal(err)
	}
	if got, err := s.RefineAutoStartDelay(t.Context()); err != nil || got != 15*time.Minute {
		t.Fatalf("stored = %v, %v; want 15m", got, err)
	}
	if err := s.SetRefineAutoStartDelay(t.Context(), "owner", 0); err != nil {
		t.Fatal(err)
	}
	if got, err := s.RefineAutoStartDelay(t.Context()); err != nil || got != 0 {
		t.Fatalf("cleared = %v, %v; want 0", got, err)
	}
	if err := s.SetRefineAutoStartDelay(t.Context(), "owner", 30*time.Second); !errors.Is(err, ErrInvalid) {
		t.Fatalf("30s: err = %v, want ErrInvalid", err)
	}
}

func TestRefineAutoStartLimitRoundTrip(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	if got, err := s.RefineAutoStartLimit(t.Context()); err != nil || got != 0 {
		t.Fatalf("unset = %v, %v; want 0", got, err)
	}
	if err := s.SetRefineAutoStartLimit(t.Context(), "owner", 5); err != nil {
		t.Fatal(err)
	}
	if got, err := s.RefineAutoStartLimit(t.Context()); err != nil || got != 5 {
		t.Fatalf("stored = %v, %v; want 5", got, err)
	}
	if err := s.SetRefineAutoStartLimit(t.Context(), "owner", 0); err != nil {
		t.Fatal(err)
	}
	if got, err := s.RefineAutoStartLimit(t.Context()); err != nil || got != 0 {
		t.Fatalf("cleared = %v, %v; want 0", got, err)
	}
	for _, bad := range []int{-1, 21} {
		if err := s.SetRefineAutoStartLimit(t.Context(), "owner", bad); !errors.Is(err, ErrInvalid) {
			t.Fatalf("%d: err = %v, want ErrInvalid", bad, err)
		}
	}
}

func TestAutoStartOverrideRoundTrip(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := t.Context()

	got, err := s.AutoStartOverride(ctx)
	if err != nil || got != nil {
		t.Fatalf("no row: got %+v, %v, want nil", got, err)
	}

	now := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	on, _ := model.NewAutoStartOverride("on", 3, now)
	if err := s.SetAutoStartOverride(ctx, "owner", on); err != nil {
		t.Fatalf("SetAutoStartOverride: %v", err)
	}
	got, err = s.AutoStartOverride(ctx)
	if err != nil || got == nil || got.Mode != "on" || !got.Since.Equal(on.Since) || !got.Until.Equal(on.Until) {
		t.Fatalf("read back %+v, %v, want %+v", got, err, on)
	}

	// A new override replaces the old one.
	off, _ := model.NewAutoStartOverride("off", 1, now)
	if err := s.SetAutoStartOverride(ctx, "owner", off); err != nil {
		t.Fatalf("SetAutoStartOverride: %v", err)
	}
	if got, _ = s.AutoStartOverride(ctx); got == nil || got.Mode != "off" {
		t.Fatalf("after replace: %+v", got)
	}

	// The auto start form's setting is a different row and leaves it alone.
	if err := s.SetAutoStartSettings(ctx, "owner", model.DefaultAutoStartSettings()); err != nil {
		t.Fatal(err)
	}
	if got, _ = s.AutoStartOverride(ctx); got == nil {
		t.Fatal("saving the auto start setting cleared the override")
	}

	// An invalid override is refused and the stored one stays.
	if err := s.SetAutoStartOverride(ctx, "owner", model.AutoStartOverride{Mode: "maybe"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("invalid set err = %v, want ErrInvalid", err)
	}
	if got, _ = s.AutoStartOverride(ctx); got == nil || got.Mode != "off" {
		t.Fatalf("after invalid set: %+v", got)
	}

	if err := s.ClearAutoStartOverride(ctx); err != nil {
		t.Fatalf("ClearAutoStartOverride: %v", err)
	}
	if got, _ = s.AutoStartOverride(ctx); got != nil {
		t.Fatalf("after clear: %+v", got)
	}
	// Clearing when there is none is fine.
	if err := s.ClearAutoStartOverride(ctx); err != nil {
		t.Fatalf("second clear: %v", err)
	}
}

func TestExpireAutoStartOverrideKeepsAReplacement(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := t.Context()
	now := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	old, _ := model.NewAutoStartOverride("on", 1, now)
	if err := s.SetAutoStartOverride(ctx, "owner", old); err != nil {
		t.Fatal(err)
	}
	// The owner sets a new one after the scheduler read the old one.
	fresh, _ := model.NewAutoStartOverride("off", 2, now.Add(time.Hour))
	if err := s.SetAutoStartOverride(ctx, "owner", fresh); err != nil {
		t.Fatal(err)
	}
	if err := s.ExpireAutoStartOverride(ctx, old.Until); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.AutoStartOverride(ctx); got == nil || got.Mode != "off" {
		t.Fatalf("the replacement was deleted: %+v", got)
	}
	// The same call for the stored value deletes it.
	if err := s.ExpireAutoStartOverride(ctx, fresh.Until); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.AutoStartOverride(ctx); got != nil {
		t.Fatalf("after expire: %+v", got)
	}
}

func TestRefineAutoFallbacksRoundTrip(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	if got, err := s.RefineAutoFallbacks(t.Context()); err != nil || got == nil || len(got) != 0 {
		t.Fatalf("unset = %#v, %v; want an empty non-nil list", got, err)
	}
	if err := s.SetRefineAutoFallbacks(t.Context(), "owner", []string{"codex", "claude"}); err != nil {
		t.Fatal(err)
	}
	if got, err := s.RefineAutoFallbacks(t.Context()); err != nil || !slices.Equal(got, []string{"codex", "claude"}) {
		t.Fatalf("stored = %v, %v; want codex then claude", got, err)
	}
	if err := s.SetRefineAutoFallbacks(t.Context(), "owner", nil); err != nil {
		t.Fatal(err)
	}
	if got, err := s.RefineAutoFallbacks(t.Context()); err != nil || len(got) != 0 {
		t.Fatalf("cleared = %v, %v; want empty", got, err)
	}
	for _, bad := range [][]string{{"gemini"}, {"codex", "codex"}} {
		if err := s.SetRefineAutoFallbacks(t.Context(), "owner", bad); !errors.Is(err, ErrInvalid) {
			t.Fatalf("%v: err = %v, want ErrInvalid", bad, err)
		}
	}
}

func TestMergeMethodSettingAndProject(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := t.Context()
	p := mustProject(t, s, "MOD")
	if p.MergeMethod != "" {
		t.Fatalf("default project merge method = %q, want empty", p.MergeMethod)
	}
	eff := func() string {
		t.Helper()
		m, err := s.EffectiveMergeMethod(ctx, p.ID)
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	if got := eff(); got != model.MergeMethodMerge {
		t.Errorf("nothing set: %q, want merge", got)
	}
	if err := s.SetMergeMethod(ctx, "me", "squash"); err != nil {
		t.Fatal(err)
	}
	if got := eff(); got != "squash" {
		t.Errorf("server-wide: %q", got)
	}
	rebase := "rebase"
	up, err := s.UpdateProject(ctx, "me", "MOD", model.UpdateProjectInput{MergeMethod: &rebase})
	if err != nil || up.MergeMethod != "rebase" {
		t.Fatalf("UpdateProject = %+v, %v", up, err)
	}
	if got := eff(); got != "rebase" {
		t.Errorf("project: %q", got)
	}
	// Other updates keep it, and an empty value clears it.
	name := "Renamed"
	if up, err = s.UpdateProject(ctx, "me", "MOD", model.UpdateProjectInput{Name: &name}); err != nil || up.MergeMethod != "rebase" {
		t.Errorf("rename lost the merge method: %+v, %v", up, err)
	}
	empty := ""
	if _, err = s.UpdateProject(ctx, "me", "MOD", model.UpdateProjectInput{MergeMethod: &empty}); err != nil {
		t.Fatal(err)
	}
	if got := eff(); got != "squash" {
		t.Errorf("cleared project: %q, want the server-wide squash", got)
	}
	if err := s.SetMergeMethod(ctx, "me", ""); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.MergeMethod(ctx); got != "" {
		t.Errorf("cleared server-wide = %q", got)
	}

	bad := "ff-only"
	if err := s.SetMergeMethod(ctx, "me", bad); !errors.Is(err, ErrInvalid) {
		t.Errorf("SetMergeMethod(bad) = %v", err)
	}
	if _, err := s.UpdateProject(ctx, "me", "MOD", model.UpdateProjectInput{MergeMethod: &bad}); !errors.Is(err, ErrInvalid) {
		t.Errorf("UpdateProject(bad) = %v", err)
	}
	if _, err := s.CreateProject(ctx, "me", model.CreateProjectInput{Prefix: "BAD", Name: "b", MergeMethod: &bad}); !errors.Is(err, ErrInvalid) {
		t.Errorf("CreateProject(bad) = %v", err)
	}
	c, err := s.CreateProject(ctx, "me", model.CreateProjectInput{Prefix: "SQ", Name: "s", MergeMethod: &rebase})
	if err != nil || c.MergeMethod != "rebase" {
		t.Errorf("CreateProject = %+v, %v", c, err)
	}
}

func TestLaunchTemplateSetting(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	if got, err := s.LaunchTemplate(ctx); err != nil || got != "" {
		t.Fatalf("default = %q, %v, want empty", got, err)
	}
	if err := s.SetLaunchTemplate(ctx, "me", "  Do {id}  "); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.LaunchTemplate(ctx); got != "Do {id}" {
		t.Fatalf("stored = %q, want the trimmed text", got)
	}
	if err := s.SetLaunchTemplate(ctx, "me", ""); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.LaunchTemplate(ctx); got != "" {
		t.Fatalf("after reset = %q, want empty", got)
	}
	err := s.SetLaunchTemplate(ctx, "me", strings.Repeat("a", model.MaxLaunchTemplate+1))
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("too long: err = %v, want ErrInvalid", err)
	}
}

func TestRefineLightModelDistinguishesUnsetAndDisabled(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	for _, backend := range []string{"claude", "codex"} {
		got, err := s.RefineLightModel(ctx, backend)
		if err != nil || got != nil {
			t.Fatalf("%s unset = %v, %v", backend, got, err)
		}
		if err := s.SetRefineLightModel(ctx, "owner", backend, ""); err != nil {
			t.Fatal(err)
		}
		got, err = s.RefineLightModel(ctx, backend)
		if err != nil || got == nil || *got != "" {
			t.Fatalf("%s disabled = %v, %v", backend, got, err)
		}
		if err := s.SetRefineLightModel(ctx, "owner", backend, " haiku "); err != nil {
			t.Fatal(err)
		}
		got, err = s.RefineLightModel(ctx, backend)
		if err != nil || got == nil || *got != "haiku" {
			t.Fatalf("%s model = %v, %v", backend, got, err)
		}
		if err := s.SetRefineLightModel(ctx, "owner", backend, "-invalid"); !errors.Is(err, ErrInvalid) {
			t.Fatalf("invalid: %v", err)
		}
	}
}

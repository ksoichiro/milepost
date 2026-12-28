package server_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/client"
	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/refine"
	"github.com/ksoichiro/milepost/internal/server"
	"github.com/ksoichiro/milepost/internal/store"
	"github.com/ksoichiro/milepost/internal/store/storetest"
)

func TestSettingsRoundTrip(t *testing.T) {
	t.Parallel()
	c := newRefineServer(t, newGateRunner(), "/usr/bin/claude", "")
	ctx := context.Background()
	got, err := c.UpdateSettings(ctx, model.UpdateSettingsInput{RefineModel: new("opus")})
	if err != nil {
		t.Fatal(err)
	}
	if got.RefineModel == nil || *got.RefineModel != "opus" {
		t.Fatalf("patch refine_model = %v, want opus", got.RefineModel)
	}
	got, err = c.Settings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got.RefineModel == nil || *got.RefineModel != "opus" {
		t.Errorf("get refine_model = %v, want opus", got.RefineModel)
	}
	st, err := c.RefineStatus(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if st.Model == nil || *st.Model != "opus" {
		t.Errorf("status model = %v, want opus", st.Model)
	}
}

func TestUpdateSettingsProbeFailureIs422(t *testing.T) {
	t.Parallel()
	g := newGateRunner()
	g.checkErr = &refine.Error{Kind: model.RefineErrorOther, Reason: "model nope is not available"}
	c := newRefineServer(t, g, "/usr/bin/claude", "")
	_, err := c.UpdateSettings(context.Background(), model.UpdateSettingsInput{RefineModel: new("nope")})
	if got := apiStatus(t, err); got != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d (%v), want 422", got, err)
	}
	if !strings.Contains(err.Error(), "model nope is not available") {
		t.Errorf("err = %v, want the runner reason", err)
	}
	after, err := c.Settings(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if after.RefineModel != nil && *after.RefineModel == "nope" {
		t.Errorf("refine model saved as nope despite the 422")
	}
}

func TestUpdateSettingsLeadingDashIs422(t *testing.T) {
	t.Parallel()
	c := newRefineServer(t, newGateRunner(), "/usr/bin/claude", "")
	_, err := c.UpdateSettings(context.Background(), model.UpdateSettingsInput{RefineModel: new("--help")})
	if got := apiStatus(t, err); got != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d (%v), want 422", got, err)
	}
}

func TestUpdateSettingsUnavailableIs503(t *testing.T) {
	t.Parallel()
	c := newRefineServer(t, newGateRunner(), "", "claude is not installed")
	ctx := context.Background()
	_, err := c.UpdateSettings(ctx, model.UpdateSettingsInput{RefineModel: new("opus")})
	if got := apiStatus(t, err); got != http.StatusServiceUnavailable {
		t.Fatalf("status = %d (%v), want 503", got, err)
	}
	// Clearing needs no probe, so it works even when claude is unavailable.
	got, err := c.UpdateSettings(ctx, model.UpdateSettingsInput{RefineModel: new("")})
	if err != nil {
		t.Fatalf("clear: %v", err)
	}
	if got.RefineModel != nil {
		t.Errorf("refine_model = %v, want nil", *got.RefineModel)
	}
}

func TestUpdateSettingsWatchOutOfRangeIs422(t *testing.T) {
	t.Parallel()
	c := newRefineServer(t, newGateRunner(), "/usr/bin/claude", "")
	_, err := c.UpdateSettings(context.Background(), model.UpdateSettingsInput{PRWatchMinutes: new(241)})
	if got := apiStatus(t, err); got != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d (%v), want 422", got, err)
	}
}

func TestUpdateSettingsWatchOnlyKeepsModel(t *testing.T) {
	t.Parallel()
	c := newRefineServer(t, newGateRunner(), "/usr/bin/claude", "")
	ctx := context.Background()
	if _, err := c.UpdateSettings(ctx, model.UpdateSettingsInput{RefineModel: new("opus")}); err != nil {
		t.Fatal(err)
	}
	got, err := c.UpdateSettings(ctx, model.UpdateSettingsInput{PRWatchMinutes: new(0)})
	if err != nil {
		t.Fatal(err)
	}
	if got.RefineModel == nil || *got.RefineModel != "opus" || got.PRWatchMinutes != 0 {
		t.Errorf("settings = %+v", got)
	}
}

func TestSettingsAgentDefaultsRoundTrip(t *testing.T) {
	t.Parallel()
	c := newRefineServer(t, newGateRunner(), "/usr/bin/claude", "")
	ctx := context.Background()
	got, err := c.UpdateSettings(ctx, model.UpdateSettingsInput{AgentModel: new("sonnet"), AgentEffort: new("high"), AgentMode: new("plan")})
	if err != nil {
		t.Fatal(err)
	}
	if got.AgentModel == nil || *got.AgentModel != "sonnet" || got.AgentEffort == nil || *got.AgentEffort != "high" ||
		got.AgentMode == nil || *got.AgentMode != "plan" {
		t.Fatalf("patch = %+v", got)
	}
	got, err = c.Settings(ctx)
	if err != nil || got.AgentModel == nil || *got.AgentModel != "sonnet" || got.RefineModel != nil {
		t.Errorf("get = %+v, %v", got, err)
	}
}

func TestSettingsAgentBackendRoundTrip(t *testing.T) {
	t.Parallel()
	c := newRefineServer(t, newGateRunner(), "/usr/bin/claude", "")
	ctx := context.Background()
	got, err := c.UpdateSettings(ctx, model.UpdateSettingsInput{
		AgentBackend: new("codex"), AgentCodexModel: new("gpt-5.5"), AgentCodexEffort: new("ultra"), AgentCodexMode: new("auto-review")})
	if err != nil {
		t.Fatal(err)
	}
	if got.AgentBackend == nil || *got.AgentBackend != "codex" || *got.AgentCodexModel != "gpt-5.5" ||
		*got.AgentCodexEffort != "ultra" || *got.AgentCodexMode != "auto-review" || got.AgentModel != nil {
		t.Fatalf("patch = %+v", got)
	}
	// A Claude value is not a Codex value, and nothing is written on refusal.
	_, err = c.UpdateSettings(ctx, model.UpdateSettingsInput{AgentBackend: new("claude"), AgentCodexMode: new("plan")})
	if st := apiStatus(t, err); st != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d (%v), want 422", st, err)
	}
	got, _ = c.Settings(ctx)
	if *got.AgentBackend != "codex" {
		t.Errorf("backend changed by a refused request: %v", *got.AgentBackend)
	}
}

func TestUpdateSettingsAgentEffortInvalidIs422(t *testing.T) {
	t.Parallel()
	c := newRefineServer(t, newGateRunner(), "/usr/bin/claude", "")
	_, err := c.UpdateSettings(context.Background(), model.UpdateSettingsInput{AgentEffort: new("huge")})
	if got := apiStatus(t, err); got != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d (%v), want 422", got, err)
	}
}

func TestSettingsCheckModelRoundTrip(t *testing.T) {
	t.Parallel()
	c := newRefineServer(t, newGateRunner(), "/usr/bin/claude", "")
	ctx := context.Background()
	got, err := c.UpdateSettings(ctx, model.UpdateSettingsInput{RefineCheckModel: new("haiku")})
	if err != nil {
		t.Fatal(err)
	}
	if got.RefineCheckModel == nil || *got.RefineCheckModel != "haiku" {
		t.Fatalf("patch refine_check_model = %v, want haiku", got.RefineCheckModel)
	}
	got, err = c.Settings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got.RefineCheckModel == nil || *got.RefineCheckModel != "haiku" || got.RefineCheckModelDefault != "haiku" {
		t.Errorf("get = %v / %q, want haiku / haiku", got.RefineCheckModel, got.RefineCheckModelDefault)
	}
}

type fakeAutoStart struct {
	wakes atomic.Int32
}

func (f *fakeAutoStart) Status(context.Context) (model.AutoStartStatus, error) {
	return model.AutoStartStatus{State: model.AutoStartWaiting, MaxWorking: 1}, nil
}

func (f *fakeAutoStart) Wake() { f.wakes.Add(1) }

func newAutoStartServer(t *testing.T, g *gateRunner, as server.AutoStartScheduler) *client.Client {
	t.Helper()
	captureLogs(t)
	st, err := storetest.Open(context.Background(), filepath.Join(t.TempDir(), "fuda.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	m := refine.NewManager(st, g, refine.Config{ClaudePath: "/usr/bin/claude", MaxConcurrent: 2}, "")
	opts := server.Options{Version: "test", Refine: m}
	if as != nil {
		opts.AutoStart = as
	}
	ts := httptest.NewServer(server.New(st, opts))
	t.Cleanup(ts.Close)
	t.Cleanup(m.Close)
	return client.New(ts.URL, "tester", "").WithHTTPClient(testHTTPClient(t))
}

func TestSettingsAutoStartDefaultAndStatus(t *testing.T) {
	t.Parallel()
	c := newAutoStartServer(t, newGateRunner(), &fakeAutoStart{})
	got, err := c.Settings(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got.AgentAutoStart.MaxWorking != model.MinAutoStartMaxWorking || len(got.AgentAutoStart.Windows) != 0 {
		t.Errorf("agent_auto_start = %+v, want defaults", got.AgentAutoStart)
	}
	if got.AgentAutoStartStatus.State != model.AutoStartWaiting {
		t.Errorf("status = %+v, want waiting", got.AgentAutoStartStatus)
	}
}

func TestSettingsAutoStartWithoutSchedulerIsOff(t *testing.T) {
	t.Parallel()
	c := newAutoStartServer(t, newGateRunner(), nil)
	got, err := c.Settings(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got.AgentAutoStartStatus.State != model.AutoStartOff {
		t.Errorf("state = %q, want off", got.AgentAutoStartStatus.State)
	}
	if _, offset := time.Now().Zone(); got.AgentAutoStartStatus.UTCOffsetMinutes != offset/60 {
		t.Errorf("offset = %d, want %d", got.AgentAutoStartStatus.UTCOffsetMinutes, offset/60)
	}
}

func TestUpdateSettingsAutoStartOnlySavesWakesAndSkipsProbe(t *testing.T) {
	t.Parallel()
	g := newGateRunner()
	fake := &fakeAutoStart{}
	c := newAutoStartServer(t, g, fake)
	ctx := context.Background()
	want := model.DefaultAutoStartSettings()
	want.Enabled = true
	want.MaxWorking = 3
	got, err := c.UpdateSettings(ctx, model.UpdateSettingsInput{AgentAutoStart: &want})
	if err != nil {
		t.Fatal(err)
	}
	if !got.AgentAutoStart.Enabled || got.AgentAutoStart.MaxWorking != 3 {
		t.Errorf("patch agent_auto_start = %+v", got.AgentAutoStart)
	}
	again, err := c.Settings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !again.AgentAutoStart.Enabled || again.AgentAutoStart.MaxWorking != 3 {
		t.Errorf("get agent_auto_start = %+v", again.AgentAutoStart)
	}
	if fake.wakes.Load() != 1 {
		t.Errorf("wakes = %d, want 1", fake.wakes.Load())
	}
	if n := g.checkCalls.Load(); n != 0 {
		t.Errorf("CheckModel called %d times, want 0", n)
	}
}

func TestUpdateSettingsAutoStartInvalidChangesNothing(t *testing.T) {
	t.Parallel()
	fake := &fakeAutoStart{}
	c := newAutoStartServer(t, newGateRunner(), fake)
	ctx := context.Background()
	bad := model.DefaultAutoStartSettings()
	bad.MaxWorking = 99
	_, err := c.UpdateSettings(ctx, model.UpdateSettingsInput{AgentAutoStart: &bad, PRWatchMinutes: new(5)})
	if got := apiStatus(t, err); got != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d (%v), want 422", got, err)
	}
	after, err := c.Settings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if after.PRWatchMinutes == 5 {
		t.Errorf("pr_watch_minutes changed to 5 despite the 422")
	}
	if fake.wakes.Load() != 0 {
		t.Errorf("wakes = %d, want 0", fake.wakes.Load())
	}
}

// newAutoResumeServer is a server whose manager and store share the config
// default, as the real server wires them.
func newAutoResumeServer(t *testing.T, def bool) (*client.Client, *store.Store) {
	t.Helper()
	captureLogs(t)
	st, err := storetest.Open(context.Background(), filepath.Join(t.TempDir(), "fuda.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.SetAgentAutoResumeDefault(def); err != nil {
		t.Fatal(err)
	}
	m := refine.NewManager(st, newGateRunner(), refine.Config{ClaudePath: "/usr/bin/claude", MaxConcurrent: 2, Language: "Japanese", AgentAutoResume: def}, "")
	ts := httptest.NewServer(server.New(st, server.Options{Version: "test", Refine: m}))
	t.Cleanup(ts.Close)
	t.Cleanup(m.Close)
	return client.New(ts.URL, "tester", "").WithHTTPClient(testHTTPClient(t)), st
}

func TestSettingsAgentAutoResumeRoundTrip(t *testing.T) {
	t.Parallel()
	c, st := newAutoResumeServer(t, true)
	ctx := context.Background()
	got, err := c.Settings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got.AgentAutoResume != nil || !got.AgentAutoResumeDefault {
		t.Fatalf("get = %v, default %v, want null and true", got.AgentAutoResume, got.AgentAutoResumeDefault)
	}

	// No probe runs: the claude path here would fail one, and the model is untouched.
	got, err = c.UpdateSettings(ctx, model.UpdateSettingsInput{AgentAutoResume: new(false)})
	if err != nil {
		t.Fatal(err)
	}
	if got.AgentAutoResume == nil || *got.AgentAutoResume || !got.AgentAutoResumeDefault {
		t.Fatalf("patch = %v, default %v", got.AgentAutoResume, got.AgentAutoResumeDefault)
	}
	if _, eff, err := st.AgentAutoResume(ctx); err != nil || eff {
		t.Fatalf("effective = %v, %v, want off", eff, err)
	}

	// A patch without the field keeps it.
	got, err = c.UpdateSettings(ctx, model.UpdateSettingsInput{PRWatchMinutes: new(5)})
	if err != nil || got.AgentAutoResume == nil || *got.AgentAutoResume {
		t.Fatalf("unrelated patch = %v, %v", got.AgentAutoResume, err)
	}
}

func TestAutoStartOverrideSetAndClearWakeTheScheduler(t *testing.T) {
	t.Parallel()
	fake := &fakeAutoStart{}
	c := newAutoStartServer(t, newGateRunner(), fake)
	ctx := context.Background()

	got, err := c.SetAutoStartOverride(ctx, model.SetAutoStartOverrideInput{Mode: "on", Hours: 3})
	if err != nil {
		t.Fatal(err)
	}
	if got.Mode != "on" || got.Until.Sub(got.Since) != 3*time.Hour || time.Since(got.Since) > time.Minute {
		t.Errorf("override = %+v, want on for 3 hours from now", got)
	}
	if fake.wakes.Load() != 1 {
		t.Errorf("wakes after set = %d, want 1", fake.wakes.Load())
	}
	if err := c.ClearAutoStartOverride(ctx); err != nil {
		t.Fatal(err)
	}
	if fake.wakes.Load() != 2 {
		t.Errorf("wakes after clear = %d, want 2", fake.wakes.Load())
	}
	// Clearing when there is none is fine.
	if err := c.ClearAutoStartOverride(ctx); err != nil {
		t.Fatalf("second clear: %v", err)
	}
}

func TestAutoStartOverrideRefusesBadInput(t *testing.T) {
	t.Parallel()
	fake := &fakeAutoStart{}
	c := newAutoStartServer(t, newGateRunner(), fake)
	for _, in := range []model.SetAutoStartOverrideInput{
		{Mode: "maybe", Hours: 1},
		{Mode: "on", Hours: 0},
		{Mode: "off", Hours: 25},
	} {
		_, err := c.SetAutoStartOverride(context.Background(), in)
		if got := apiStatus(t, err); got != http.StatusUnprocessableEntity {
			t.Errorf("%+v: status = %d (%v), want 422", in, got, err)
		}
	}
	if fake.wakes.Load() != 0 {
		t.Errorf("wakes = %d, want 0", fake.wakes.Load())
	}
}

func TestLaunchTemplateSettingRoundTrip(t *testing.T) {
	t.Parallel()
	c := newRefineServer(t, newGateRunner(), "/usr/bin/claude", "")
	ctx := context.Background()
	got, err := c.Settings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got.LaunchTemplate != nil || got.LaunchTemplateDefault != model.DefaultLaunchTemplate {
		t.Fatalf("initial = %v / %q, want null and the built-in text", got.LaunchTemplate, got.LaunchTemplateDefault)
	}
	if got, err = c.UpdateSettings(ctx, model.UpdateSettingsInput{LaunchTemplate: new("Do {id}")}); err != nil {
		t.Fatal(err)
	}
	if got.LaunchTemplate == nil || *got.LaunchTemplate != "Do {id}" {
		t.Fatalf("after patch = %v, want Do {id}", got.LaunchTemplate)
	}
	if got, err = c.UpdateSettings(ctx, model.UpdateSettingsInput{LaunchTemplate: new("")}); err != nil {
		t.Fatal(err)
	}
	if got.LaunchTemplate != nil {
		t.Errorf("after reset = %q, want null", *got.LaunchTemplate)
	}
}

func TestLightModelSettingsRoundTrip(t *testing.T) {
	t.Parallel()
	c := newRefineServer(t, newGateRunner(), "/usr/bin/claude", "")
	ctx := context.Background()
	got, err := c.Settings(ctx)
	if err != nil || got.RefineLightModel != nil || got.RefineLightModelDefault != "haiku" {
		t.Fatalf("default = %+v, %v", got, err)
	}
	got, err = c.UpdateSettings(ctx, model.UpdateSettingsInput{RefineLightModel: new("")})
	if err != nil || got.RefineLightModel == nil || *got.RefineLightModel != "" {
		t.Fatalf("disabled = %+v, %v", got, err)
	}
	got, err = c.Settings(ctx)
	if err != nil || got.RefineLightModel == nil || *got.RefineLightModel != "" {
		t.Fatalf("get disabled = %+v, %v", got, err)
	}
	_, err = c.UpdateSettings(ctx, model.UpdateSettingsInput{RefineLightModel: new("-invalid")})
	if got := apiStatus(t, err); got != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d (%v)", got, err)
	}
}

func TestSettingsAgentEventsRetention(t *testing.T) {
	t.Parallel()
	c, st := newAutoResumeServer(t, true)
	ctx := t.Context()
	got, err := c.Settings(ctx)
	if err != nil || got.AgentEventsRetentionDays != model.DefaultAgentEventsRetentionDays {
		t.Fatalf("default = %+v, %v", got, err)
	}
	days := 30
	if _, err := c.UpdateSettings(ctx, model.UpdateSettingsInput{AgentEventsRetentionDays: &days}); err != nil {
		t.Fatal(err)
	}
	if n, _ := st.AgentEventsRetentionDays(ctx); n != 30 {
		t.Errorf("stored = %d", n)
	}
	bad := model.MaxAgentEventsRetentionDays + 1
	if _, err := c.UpdateSettings(ctx, model.UpdateSettingsInput{AgentEventsRetentionDays: &bad}); err == nil {
		t.Error("an out of range value was accepted")
	}
}

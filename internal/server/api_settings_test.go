package server_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/ksoichiro/fuda/internal/model"
	"github.com/ksoichiro/fuda/internal/refine"
)

func TestSettingsRoundTrip(t *testing.T) {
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
}

func TestUpdateSettingsLeadingDashIs422(t *testing.T) {
	c := newRefineServer(t, newGateRunner(), "/usr/bin/claude", "")
	_, err := c.UpdateSettings(context.Background(), model.UpdateSettingsInput{RefineModel: new("--help")})
	if got := apiStatus(t, err); got != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d (%v), want 422", got, err)
	}
}

func TestUpdateSettingsUnavailableIs503(t *testing.T) {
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
	c := newRefineServer(t, newGateRunner(), "/usr/bin/claude", "")
	_, err := c.UpdateSettings(context.Background(), model.UpdateSettingsInput{PRWatchMinutes: new(241)})
	if got := apiStatus(t, err); got != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d (%v), want 422", got, err)
	}
}

func TestUpdateSettingsWatchOnlyKeepsModel(t *testing.T) {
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

func TestUpdateSettingsAgentEffortInvalidIs422(t *testing.T) {
	c := newRefineServer(t, newGateRunner(), "/usr/bin/claude", "")
	_, err := c.UpdateSettings(context.Background(), model.UpdateSettingsInput{AgentEffort: new("huge")})
	if got := apiStatus(t, err); got != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d (%v), want 422", got, err)
	}
}

func TestSettingsCheckModelRoundTrip(t *testing.T) {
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

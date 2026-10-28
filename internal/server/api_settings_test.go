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
	got, err := c.UpdateSettings(ctx, model.UpdateSettingsInput{RefineModel: "opus"})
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
	_, err := c.UpdateSettings(context.Background(), model.UpdateSettingsInput{RefineModel: "nope"})
	if got := apiStatus(t, err); got != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d (%v), want 422", got, err)
	}
	if !strings.Contains(err.Error(), "model nope is not available") {
		t.Errorf("err = %v, want the runner reason", err)
	}
}

func TestUpdateSettingsLeadingDashIs422(t *testing.T) {
	c := newRefineServer(t, newGateRunner(), "/usr/bin/claude", "")
	_, err := c.UpdateSettings(context.Background(), model.UpdateSettingsInput{RefineModel: "--help"})
	if got := apiStatus(t, err); got != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d (%v), want 422", got, err)
	}
}

func TestUpdateSettingsUnavailableIs503(t *testing.T) {
	c := newRefineServer(t, newGateRunner(), "", "claude is not installed")
	ctx := context.Background()
	_, err := c.UpdateSettings(ctx, model.UpdateSettingsInput{RefineModel: "opus"})
	if got := apiStatus(t, err); got != http.StatusServiceUnavailable {
		t.Fatalf("status = %d (%v), want 503", got, err)
	}
	// Clearing needs no probe, so it works even when claude is unavailable.
	got, err := c.UpdateSettings(ctx, model.UpdateSettingsInput{RefineModel: ""})
	if err != nil {
		t.Fatalf("clear: %v", err)
	}
	if got.RefineModel != nil {
		t.Errorf("refine_model = %v, want nil", *got.RefineModel)
	}
}

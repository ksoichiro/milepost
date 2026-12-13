package server

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/store"
)

type settingsOutput struct{ Body *model.Settings }

type updateSettingsInput struct {
	Actor string `header:"X-Milepost-Actor" doc:"Who is making the change; defaults to unknown"`
	Body  model.UpdateSettingsInput
}

func (s *server) registerSettings(api huma.API) {
	tags := []string{"settings"}
	huma.Register(api, huma.Operation{OperationID: "get-settings", Method: http.MethodGet,
		Path: "/api/v1/settings", Summary: "Read the server settings", Tags: tags},
		func(ctx context.Context, _ *struct{}) (*settingsOutput, error) {
			if s.refine == nil {
				return nil, errRefineNotConfigured()
			}
			out, err := s.refine.Settings(ctx)
			if err != nil {
				return nil, mapRefineErr(err)
			}
			if err := s.fillAutoStart(ctx, out); err != nil {
				return nil, mapErr(err)
			}
			return &settingsOutput{Body: out}, nil
		})
	huma.Register(api, huma.Operation{OperationID: "update-settings", Method: http.MethodPatch,
		Path: "/api/v1/settings", Summary: "Change the server settings", Tags: tags},
		func(ctx context.Context, in *updateSettingsInput) (*settingsOutput, error) {
			if s.refine == nil {
				return nil, errRefineNotConfigured()
			}
			actor := actorFrom(in.Actor)
			// Validate before the refine manager writes anything, so a refused
			// auto start setting changes none of the fields.
			if a := in.Body.AgentAutoStart; a != nil {
				if err := a.Validate(); err != nil {
					return nil, mapErr(fmt.Errorf("%w: %s", store.ErrInvalid, err.Error()))
				}
			}
			out, err := s.refine.UpdateSettings(ctx, actor, in.Body)
			if err != nil {
				return nil, mapRefineErr(err)
			}
			if a := in.Body.AgentAutoStart; a != nil {
				if err := s.st.SetAutoStartSettings(ctx, actor, *a); err != nil {
					return nil, mapErr(err)
				}
				if s.autoStart != nil {
					s.autoStart.Wake()
				}
			}
			if err := s.fillAutoStart(ctx, out); err != nil {
				return nil, mapErr(err)
			}
			return &settingsOutput{Body: out}, nil
		})
}

type autoStartOverrideInput struct {
	Actor string `header:"X-Milepost-Actor" doc:"Who is making the change; defaults to unknown"`
	Body  model.SetAutoStartOverrideInput
}

type autoStartOverrideOutput struct{ Body *model.AutoStartOverride }

type autoStartOverrideClearInput struct {
	Actor string `header:"X-Milepost-Actor" doc:"Who is making the change; defaults to unknown"`
}

// registerAutoStartOverride serves the manual on/off of agent auto start. It
// is not part of PATCH /settings so that saving the auto start form never
// touches it. Nothing is written to a task: the server log is the record.
func (s *server) registerAutoStartOverride(api huma.API) {
	tags := []string{"settings"}
	huma.Register(api, huma.Operation{OperationID: "set-agent-auto-start-override", Method: http.MethodPut,
		Path: "/api/v1/agent-auto-start/override", Summary: "Force agent auto start on or off for some hours", Tags: tags},
		func(ctx context.Context, in *autoStartOverrideInput) (*autoStartOverrideOutput, error) {
			actor := actorFrom(in.Actor)
			o, err := model.NewAutoStartOverride(in.Body.Mode, in.Body.Hours, time.Now())
			if err != nil {
				return nil, mapErr(fmt.Errorf("%w: %s", store.ErrInvalid, err.Error()))
			}
			if err := s.st.SetAutoStartOverride(ctx, actor, o); err != nil {
				return nil, mapErr(err)
			}
			slog.Info("auto start: manual override set", "actor", actor, "mode", o.Mode, "until", o.Until)
			if s.autoStart != nil {
				s.autoStart.Wake()
			}
			return &autoStartOverrideOutput{Body: &o}, nil
		})
	huma.Register(api, huma.Operation{OperationID: "clear-agent-auto-start-override", Method: http.MethodDelete,
		Path: "/api/v1/agent-auto-start/override", Summary: "End the manual agent auto start override", Tags: tags,
		DefaultStatus: http.StatusNoContent},
		func(ctx context.Context, in *autoStartOverrideClearInput) (*noContent, error) {
			if err := s.st.ClearAutoStartOverride(ctx); err != nil {
				return nil, mapErr(err)
			}
			slog.Info("auto start: manual override cleared", "actor", actorFrom(in.Actor))
			if s.autoStart != nil {
				s.autoStart.Wake()
			}
			return &noContent{}, nil
		})
}

// fillAutoStart adds the auto start setting and the scheduler's status to what
// the refine manager returned.
func (s *server) fillAutoStart(ctx context.Context, out *model.Settings) error {
	as, err := s.st.AutoStartSettings(ctx)
	if err != nil {
		return err
	}
	out.AgentAutoStart = as
	out.AgentAutoStartStatus = model.AutoStartStatus{State: model.AutoStartOff, MaxWorking: as.MaxWorking}
	out.AgentAutoStartStatus.TimeZone, out.AgentAutoStartStatus.UTCOffsetMinutes = model.ZoneOf(time.Now())
	if s.autoStart != nil {
		if out.AgentAutoStartStatus, err = s.autoStart.Status(ctx); err != nil {
			return err
		}
	}
	return nil
}

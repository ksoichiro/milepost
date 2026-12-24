package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
)

const (
	settingRefineModel      = "refine_model"
	settingRefineCheckModel = "refine_check_model"
	// The codex backend keeps its own models: a Claude alias means nothing to it.
	settingRefineCodexModel      = "refine_codex_model"
	settingRefineCodexCheckModel = "refine_codex_check_model"
	settingPRWatchMinute         = "pr_watch_minutes"
	settingEventsRetention       = "agent_events_retention_days"
	settingAutoStart             = "agent_auto_start"
	settingAutoStartOver         = "agent_auto_start_override"
	settingRefineAutoStart       = "refine_auto_start_delay"
	settingRefineAutoLimit       = "refine_auto_start_limit"
	settingRefineAutoFallbacks   = "refine_auto_fallbacks"
	settingMergeMethod           = "merge_method"
	settingLaunchTemplate        = "agent_launch_template"
)

// LaunchTemplate returns the server-wide Launch template, or "" when none is
// set and the built-in one applies.
func (s *Store) LaunchTemplate(ctx context.Context) (string, error) {
	return s.modelSetting(ctx, settingLaunchTemplate, "launch template")
}

// SetLaunchTemplate stores the server-wide Launch template. An empty value
// deletes the row so that "unset" has a single representation.
func (s *Store) SetLaunchTemplate(ctx context.Context, actor, value string) error {
	value, err := normalizeLaunchTemplate(value)
	if err != nil {
		return err
	}
	return s.withTx(ctx, func(tx *sql.Tx) error {
		if value == "" {
			_, err := tx.Exec(`DELETE FROM settings WHERE key = ?`, settingLaunchTemplate)
			return err
		}
		_, err := tx.Exec(`INSERT INTO settings (key, value, updated_by, updated_at) VALUES (?, ?, ?, ?)
			ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_by = excluded.updated_by, updated_at = excluded.updated_at`,
			settingLaunchTemplate, value, actor, nowString())
		return err
	})
}

// MergeMethod returns the server-wide merge method, or "" when none is set
// and "merge" applies.
func (s *Store) MergeMethod(ctx context.Context) (string, error) {
	return s.modelSetting(ctx, settingMergeMethod, "merge method")
}

// SetMergeMethod stores the server-wide merge method. An empty value deletes
// the row so that "unset" has a single representation.
func (s *Store) SetMergeMethod(ctx context.Context, actor, value string) error {
	value, err := normalizeMergeMethod(value)
	if err != nil {
		return err
	}
	return s.withTx(ctx, func(tx *sql.Tx) error {
		if value == "" {
			_, err := tx.Exec(`DELETE FROM settings WHERE key = ?`, settingMergeMethod)
			return err
		}
		_, err := tx.Exec(`INSERT INTO settings (key, value, updated_by, updated_at) VALUES (?, ?, ?, ?)
			ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_by = excluded.updated_by, updated_at = excluded.updated_at`,
			settingMergeMethod, value, actor, nowString())
		return err
	})
}

// EffectiveMergeMethod is the method the project's pull requests are merged
// with unless a request names one: the project's, else the server-wide one,
// else "merge".
func (s *Store) EffectiveMergeMethod(ctx context.Context, projectID string) (string, error) {
	var method string
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		return tx.QueryRow(`SELECT merge_method FROM projects WHERE id = ?`, projectID).Scan(&method)
	})
	if err != nil {
		return "", fmt.Errorf("read project merge method: %w", err)
	}
	if method != "" {
		return method, nil
	}
	if method, err = s.MergeMethod(ctx); err != nil {
		return "", err
	}
	if method == "" {
		return model.MergeMethodMerge, nil
	}
	return method, nil
}

// RefineModel returns the server-wide refine model, or "" when none is set
// and the Claude Code default applies.
func (s *Store) RefineModel(ctx context.Context) (string, error) {
	return s.modelSetting(ctx, settingRefineModel, "refine model")
}

// SetRefineModel stores the refine model. An empty value deletes the row so
// that "unset" has a single representation.
func (s *Store) SetRefineModel(ctx context.Context, actor, value string) error {
	return s.setModelSetting(ctx, actor, settingRefineModel, value)
}

// RefineCheckModel returns the model of the blank-label check, or "" when none
// is set and the config or built-in default applies.
func (s *Store) RefineCheckModel(ctx context.Context) (string, error) {
	return s.modelSetting(ctx, settingRefineCheckModel, "refine check model")
}

// RefineCodexModel returns the refine model for the codex backend, or "" when
// Codex chooses.
func (s *Store) RefineCodexModel(ctx context.Context) (string, error) {
	return s.modelSetting(ctx, settingRefineCodexModel, "refine codex model")
}

// SetRefineCodexModel stores the codex refine model, like SetRefineModel.
func (s *Store) SetRefineCodexModel(ctx context.Context, actor, value string) error {
	return s.setModelSetting(ctx, actor, settingRefineCodexModel, value)
}

// RefineCodexCheckModel returns the codex model of the blank-label check.
func (s *Store) RefineCodexCheckModel(ctx context.Context) (string, error) {
	return s.modelSetting(ctx, settingRefineCodexCheckModel, "refine codex check model")
}

// SetRefineCodexCheckModel stores the codex blank-label check model.
func (s *Store) SetRefineCodexCheckModel(ctx context.Context, actor, value string) error {
	return s.setModelSetting(ctx, actor, settingRefineCodexCheckModel, value)
}

// SetRefineCheckModel stores the blank-label check model, like SetRefineModel.
func (s *Store) SetRefineCheckModel(ctx context.Context, actor, value string) error {
	return s.setModelSetting(ctx, actor, settingRefineCheckModel, value)
}

// RefineAutoStartDelay returns the stored wait before automatic refine, or 0
// when none is set and the config default applies.
func (s *Store) RefineAutoStartDelay(ctx context.Context) (time.Duration, error) {
	v, err := s.modelSetting(ctx, settingRefineAutoStart, "refine auto start delay")
	if err != nil || v == "" {
		return 0, err
	}
	d, err := model.ParseRefineAutoStartDelay(v)
	if err != nil {
		return 0, fmt.Errorf("stored refine auto start delay: %w", err)
	}
	return d, nil
}

// SetRefineAutoStartDelay stores the wait before automatic refine. Zero
// deletes the row so that "unset" has a single representation.
func (s *Store) SetRefineAutoStartDelay(ctx context.Context, actor string, d time.Duration) error {
	if d != 0 {
		if _, err := model.ParseRefineAutoStartDelay(d.String()); err != nil {
			return fmt.Errorf("%w: %s", ErrInvalid, err.Error())
		}
	}
	return s.withTx(ctx, func(tx *sql.Tx) error {
		if d == 0 {
			_, err := tx.Exec(`DELETE FROM settings WHERE key = ?`, settingRefineAutoStart)
			return err
		}
		_, err := tx.Exec(`INSERT INTO settings (key, value, updated_by, updated_at) VALUES (?, ?, ?, ?)
			ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_by = excluded.updated_by, updated_at = excluded.updated_at`,
			settingRefineAutoStart, model.FormatRefineAutoStartDelay(d), actor, nowString())
		return err
	})
}

// RefineAutoStartLimit returns the stored number of runs one tick may start, or
// 0 when none is set and the config default applies.
func (s *Store) RefineAutoStartLimit(ctx context.Context) (int, error) {
	v, err := s.modelSetting(ctx, settingRefineAutoLimit, "refine auto start limit")
	if err != nil || v == "" {
		return 0, err
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return 0, fmt.Errorf("stored refine auto start limit %q: %w", v, err)
	}
	return n, nil
}

// SetRefineAutoStartLimit stores the per-tick limit. Zero deletes the row.
func (s *Store) SetRefineAutoStartLimit(ctx context.Context, actor string, n int) error {
	if n != 0 {
		if err := model.ValidateRefineAutoStartLimit(n); err != nil {
			return fmt.Errorf("%w: %s", ErrInvalid, err.Error())
		}
	}
	return s.withTx(ctx, func(tx *sql.Tx) error {
		if n == 0 {
			_, err := tx.Exec(`DELETE FROM settings WHERE key = ?`, settingRefineAutoLimit)
			return err
		}
		_, err := tx.Exec(`INSERT INTO settings (key, value, updated_by, updated_at) VALUES (?, ?, ?, ?)
			ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_by = excluded.updated_by, updated_at = excluded.updated_at`,
			settingRefineAutoLimit, strconv.Itoa(n), actor, nowString())
		return err
	})
}

// RefineAutoFallbacks returns the stored Backends automatic refine falls back
// to, in order. It is never nil.
func (s *Store) RefineAutoFallbacks(ctx context.Context) ([]string, error) {
	v, err := s.modelSetting(ctx, settingRefineAutoFallbacks, "refine auto fallbacks")
	if err != nil || v == "" {
		return []string{}, err
	}
	var list []string
	if err := json.Unmarshal([]byte(v), &list); err != nil {
		return nil, fmt.Errorf("stored refine auto fallbacks %q: %w", v, err)
	}
	return list, nil
}

// SetRefineAutoFallbacks stores the list. An empty list deletes the row.
func (s *Store) SetRefineAutoFallbacks(ctx context.Context, actor string, list []string) error {
	list, err := model.NormalizeRefineAutoFallbacks(list)
	if err != nil {
		return fmt.Errorf("%w: %s", ErrInvalid, err.Error())
	}
	return s.withTx(ctx, func(tx *sql.Tx) error {
		if len(list) == 0 {
			_, err := tx.Exec(`DELETE FROM settings WHERE key = ?`, settingRefineAutoFallbacks)
			return err
		}
		b, err := json.Marshal(list)
		if err != nil {
			return err
		}
		_, err = tx.Exec(`INSERT INTO settings (key, value, updated_by, updated_at) VALUES (?, ?, ?, ?)
			ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_by = excluded.updated_by, updated_at = excluded.updated_at`,
			settingRefineAutoFallbacks, string(b), actor, nowString())
		return err
	})
}

func (s *Store) modelSetting(ctx context.Context, key, what string) (string, error) {
	var value string
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		err := tx.QueryRow(`SELECT value FROM settings WHERE key = ?`, key).Scan(&value)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		return err
	})
	if err != nil {
		return "", fmt.Errorf("read %s: %w", what, err)
	}
	return value, nil
}

func (s *Store) setModelSetting(ctx context.Context, actor, key, value string) error {
	value, err := model.NormalizeRefineModel(value)
	if err != nil {
		return fmt.Errorf("%w: %s", ErrInvalid, err.Error())
	}
	return s.withTx(ctx, func(tx *sql.Tx) error {
		if value == "" {
			_, err := tx.Exec(`DELETE FROM settings WHERE key = ?`, key)
			return err
		}
		_, err := tx.Exec(`INSERT INTO settings (key, value, updated_by, updated_at) VALUES (?, ?, ?, ?)
			ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_by = excluded.updated_by, updated_at = excluded.updated_at`,
			key, value, actor, nowString())
		return err
	})
}

func prWatchMinutesTx(tx *sql.Tx) (int, error) {
	var value string
	err := tx.QueryRow(`SELECT value FROM settings WHERE key = ?`, settingPRWatchMinute).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return model.DefaultPRWatchMinutes, nil
	}
	if err != nil {
		return 0, err
	}
	n, err := strconv.Atoi(value)
	if err != nil {
		return 0, fmt.Errorf("parse %s %q: %w", settingPRWatchMinute, value, err)
	}
	return n, nil
}

// PRWatchMinutes returns how long a linked pull request is watched, in
// minutes. 0 turns watching off.
func (s *Store) PRWatchMinutes(ctx context.Context) (int, error) {
	var n int
	err := s.readTx(ctx, func(tx *sql.Tx) (err error) {
		n, err = prWatchMinutesTx(tx)
		return err
	})
	if err != nil {
		return 0, fmt.Errorf("read pr watch minutes: %w", err)
	}
	return n, nil
}

// SetPRWatchMinutes stores the watch duration (0 to MaxPRWatchMinutes).
func (s *Store) SetPRWatchMinutes(ctx context.Context, actor string, minutes int) error {
	if minutes < 0 || minutes > model.MaxPRWatchMinutes {
		return fmt.Errorf("%w: pr watch minutes must be between 0 and %d", ErrInvalid, model.MaxPRWatchMinutes)
	}
	return s.withTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO settings (key, value, updated_by, updated_at) VALUES (?, ?, ?, ?)
			ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_by = excluded.updated_by, updated_at = excluded.updated_at`,
			settingPRWatchMinute, strconv.Itoa(minutes), actor, nowString())
		return err
	})
}

// AgentEventsRetentionDays returns how many days the long text of a finished
// agent session is kept. 0 keeps it for ever.
func (s *Store) AgentEventsRetentionDays(ctx context.Context) (int, error) {
	n := model.DefaultAgentEventsRetentionDays
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		var value string
		err := tx.QueryRow(`SELECT value FROM settings WHERE key = ?`, settingEventsRetention).Scan(&value)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		n, err = strconv.Atoi(value)
		if err != nil {
			return fmt.Errorf("parse %s %q: %w", settingEventsRetention, value, err)
		}
		return nil
	})
	if err != nil {
		return 0, fmt.Errorf("read agent events retention: %w", err)
	}
	return n, nil
}

// SetAgentEventsRetentionDays stores the retention (0 to MaxAgentEventsRetentionDays).
func (s *Store) SetAgentEventsRetentionDays(ctx context.Context, actor string, days int) error {
	if days < 0 || days > model.MaxAgentEventsRetentionDays {
		return fmt.Errorf("%w: agent events retention days must be between 0 and %d", ErrInvalid, model.MaxAgentEventsRetentionDays)
	}
	return s.withTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO settings (key, value, updated_by, updated_at) VALUES (?, ?, ?, ?)
			ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_by = excluded.updated_by, updated_at = excluded.updated_at`,
			settingEventsRetention, strconv.Itoa(days), actor, nowString())
		return err
	})
}

const (
	settingAgentModel  = "agent_model"
	settingAgentEffort = "agent_effort"
	settingAgentMode   = "agent_mode"

	settingAgentBackend     = "agent_backend"
	settingAgentCodexModel  = "agent_codex_model"
	settingAgentCodexEffort = "agent_codex_effort"
	settingAgentCodexMode   = "agent_codex_mode"
)

// AgentDefaults returns the agent defaults stored from Preferences.
func (s *Store) AgentDefaults(ctx context.Context) (model.AgentDefaults, error) {
	var out model.AgentDefaults
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		rows, err := tx.Query(`SELECT key, value FROM settings WHERE key IN (?, ?, ?, ?, ?, ?, ?)`,
			settingAgentModel, settingAgentEffort, settingAgentMode,
			settingAgentBackend, settingAgentCodexModel, settingAgentCodexEffort, settingAgentCodexMode)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var key, value string
			if err := rows.Scan(&key, &value); err != nil {
				return err
			}
			switch key {
			case settingAgentModel:
				out.Model = value
			case settingAgentEffort:
				out.Effort = value
			case settingAgentMode:
				out.Mode = value
			case settingAgentBackend:
				out.Backend = value
			case settingAgentCodexModel:
				out.CodexModel = value
			case settingAgentCodexEffort:
				out.CodexEffort = value
			case settingAgentCodexMode:
				out.CodexMode = value
			}
		}
		return rows.Err()
	})
	if err != nil {
		return model.AgentDefaults{}, fmt.Errorf("read agent defaults: %w", err)
	}
	return out, nil
}

// SetAgentDefaults stores the fields of p that are present. Every field is
// checked before any is written, and an empty value deletes the row.
func (s *Store) SetAgentDefaults(ctx context.Context, actor string, p model.AgentDefaultsPatch) error {
	p, err := p.Normalize()
	if err != nil {
		return fmt.Errorf("%w: %s", ErrInvalid, err.Error())
	}
	return s.withTx(ctx, func(tx *sql.Tx) error {
		for key, v := range map[string]*string{
			settingAgentModel: p.Model, settingAgentEffort: p.Effort, settingAgentMode: p.Mode,
			settingAgentBackend: p.Backend, settingAgentCodexModel: p.CodexModel,
			settingAgentCodexEffort: p.CodexEffort, settingAgentCodexMode: p.CodexMode,
		} {
			if v == nil {
				continue
			}
			if err := setStringTx(tx, actor, key, *v); err != nil {
				return err
			}
		}
		return nil
	})
}

func setStringTx(tx *sql.Tx, actor, key, value string) error {
	if value == "" {
		_, err := tx.Exec(`DELETE FROM settings WHERE key = ?`, key)
		return err
	}
	_, err := tx.Exec(`INSERT INTO settings (key, value, updated_by, updated_at) VALUES (?, ?, ?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_by = excluded.updated_by, updated_at = excluded.updated_at`,
		key, value, actor, nowString())
	return err
}

// AutoStartSettings returns the agent auto start setting, or the defaults
// when none is saved. A project_ids key left by older versions is ignored:
// the target projects are projects.agent_auto_start.
func (s *Store) AutoStartSettings(ctx context.Context) (model.AutoStartSettings, error) {
	var out model.AutoStartSettings
	err := s.readTx(ctx, func(tx *sql.Tx) (err error) {
		out, err = autoStartSettingsTx(tx)
		return err
	})
	if err != nil {
		return model.AutoStartSettings{}, fmt.Errorf("read agent auto start: %w", err)
	}
	return out, nil
}

func autoStartSettingsTx(tx *sql.Tx) (model.AutoStartSettings, error) {
	out := model.DefaultAutoStartSettings()
	var value string
	err := tx.QueryRow(`SELECT value FROM settings WHERE key = ?`, settingAutoStart).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	// Unmarshal over the defaults so fields missing from older values
	// keep their default.
	if err := json.Unmarshal([]byte(value), &out); err != nil {
		return out, fmt.Errorf("parse %s: %w", settingAutoStart, err)
	}
	if out.Windows == nil {
		out.Windows = []model.AutoStartWindow{}
	}
	if out.Fallbacks == nil {
		out.Fallbacks = []model.AutoStartBackend{}
	}
	return out, nil
}

// SetAutoStartSettings validates and stores the agent auto start setting.
func (s *Store) SetAutoStartSettings(ctx context.Context, actor string, in model.AutoStartSettings) error {
	if err := in.Validate(); err != nil {
		return fmt.Errorf("%w: %s", ErrInvalid, err.Error())
	}
	raw, err := json.Marshal(in)
	if err != nil {
		return fmt.Errorf("encode agent auto start: %w", err)
	}
	return s.withTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO settings (key, value, updated_by, updated_at) VALUES (?, ?, ?, ?)
			ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_by = excluded.updated_by, updated_at = excluded.updated_at`,
			settingAutoStart, string(raw), actor, nowString())
		if err != nil || in.Enabled {
			return err
		}
		// Turning auto start on again later must not start what was finished
		// before or meanwhile.
		_, err = tx.Exec(`DELETE FROM auto_start_releases`)
		return err
	})
}

// AutoStartOverride returns the manual auto start override, or nil when there
// is none. It does not look at the time: the scheduler decides whether the
// override has ended.
func (s *Store) AutoStartOverride(ctx context.Context) (*model.AutoStartOverride, error) {
	var out *model.AutoStartOverride
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		var value string
		err := tx.QueryRow(`SELECT value FROM settings WHERE key = ?`, settingAutoStartOver).Scan(&value)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		var o model.AutoStartOverride
		if err := json.Unmarshal([]byte(value), &o); err != nil {
			return fmt.Errorf("parse %s: %w", settingAutoStartOver, err)
		}
		out = &o
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("read agent auto start override: %w", err)
	}
	return out, nil
}

// SetAutoStartOverride stores the override, replacing any earlier one. It is a
// separate row from the auto start setting so that saving the setting never
// touches it.
func (s *Store) SetAutoStartOverride(ctx context.Context, actor string, in model.AutoStartOverride) error {
	if in.Mode != model.AutoStartOverrideOn && in.Mode != model.AutoStartOverrideOff {
		return fmt.Errorf("%w: override mode must be on or off", ErrInvalid)
	}
	if !in.Until.After(in.Since) {
		return fmt.Errorf("%w: override must end after it starts", ErrInvalid)
	}
	raw, err := json.Marshal(in)
	if err != nil {
		return fmt.Errorf("encode agent auto start override: %w", err)
	}
	return s.withTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO settings (key, value, updated_by, updated_at) VALUES (?, ?, ?, ?)
			ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_by = excluded.updated_by, updated_at = excluded.updated_at`,
			settingAutoStartOver, string(raw), actor, nowString())
		return err
	})
}

// ClearAutoStartOverride removes the override; it is not an error to have none.
func (s *Store) ClearAutoStartOverride(ctx context.Context) error {
	return s.withTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`DELETE FROM settings WHERE key = ?`, settingAutoStartOver)
		return err
	})
}

// ExpireAutoStartOverride removes the override only if it still ends at until,
// the value the scheduler saw expire. A plain delete could remove an override
// the owner set between the scheduler's read and this call.
func (s *Store) ExpireAutoStartOverride(ctx context.Context, until time.Time) error {
	return s.withTx(ctx, func(tx *sql.Tx) error {
		var value string
		err := tx.QueryRow(`SELECT value FROM settings WHERE key = ?`, settingAutoStartOver).Scan(&value)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		var o model.AutoStartOverride
		if err := json.Unmarshal([]byte(value), &o); err != nil {
			return fmt.Errorf("parse %s: %w", settingAutoStartOver, err)
		}
		if !o.Until.Equal(until) {
			return nil
		}
		_, err = tx.Exec(`DELETE FROM settings WHERE key = ?`, settingAutoStartOver)
		return err
	})
}

// RefineLightModel distinguishes an unset setting from an explicitly empty one.
func (s *Store) RefineLightModel(ctx context.Context, backend string) (*string, error) {
	key := "refine_light_model"
	if backend == model.RefineBackendCodex {
		key = "refine_codex_light_model"
	}
	var value string
	var found bool
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		err := tx.QueryRow(`SELECT value FROM settings WHERE key = ?`, key).Scan(&value)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		found = err == nil
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("read refine light model: %w", err)
	}
	if !found {
		return nil, nil
	}
	return &value, nil
}

// SetRefineLightModel stores an empty value as an explicit opt-out.
func (s *Store) SetRefineLightModel(ctx context.Context, actor, backend, value string) error {
	value, err := model.NormalizeRefineModel(value)
	if err != nil {
		return fmt.Errorf("%w: %s", ErrInvalid, err)
	}
	key := "refine_light_model"
	if backend == model.RefineBackendCodex {
		key = "refine_codex_light_model"
	}
	return s.withTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO settings (key, value, updated_by, updated_at) VALUES (?, ?, ?, ?)
   ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_by = excluded.updated_by, updated_at = excluded.updated_at`, key, value, actor, nowString())
		return err
	})
}

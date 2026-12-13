package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
)

const (
	settingVAPIDPrivate = "vapid_private_key"
	settingVAPIDPublic  = "vapid_public_key"
)

// Strict HH:MM so "9:5" and "24:00" are rejected rather than normalized.
var quietTimeRE = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)

func validatePushSubscription(sub model.PushSubscription) error {
	u, err := url.Parse(sub.Endpoint)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("%w: endpoint must be an absolute http or https URL", ErrInvalid)
	}
	if sub.P256dh == "" || sub.Auth == "" {
		return fmt.Errorf("%w: p256dh and auth are required", ErrInvalid)
	}
	set := 0
	for _, v := range []string{sub.QuietStart, sub.QuietEnd, sub.QuietTZ} {
		if v != "" {
			set++
		}
	}
	if set == 0 {
		return nil
	}
	if set != 3 {
		return fmt.Errorf("%w: quiet start, end and time zone must be set together", ErrInvalid)
	}
	if !quietTimeRE.MatchString(sub.QuietStart) || !quietTimeRE.MatchString(sub.QuietEnd) {
		return fmt.Errorf("%w: quiet times must be HH:MM", ErrInvalid)
	}
	if _, err := time.LoadLocation(sub.QuietTZ); err != nil {
		return fmt.Errorf("%w: unknown time zone %q", ErrInvalid, sub.QuietTZ)
	}
	return nil
}

// PutPushSubscription inserts or replaces the subscription for its endpoint,
// including the keys and the quiet window.
func (s *Store) PutPushSubscription(ctx context.Context, sub model.PushSubscription) error {
	// A zone alone says nothing, and browsers always know theirs, so clients
	// send it even with no window. Drop it instead of rejecting the request.
	if sub.QuietStart == "" && sub.QuietEnd == "" {
		sub.QuietTZ = ""
	}
	if err := validatePushSubscription(sub); err != nil {
		return err
	}
	now := nowString()
	return s.withTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO push_subscriptions
			(endpoint, p256dh, auth, quiet_start, quiet_end, quiet_tz, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(endpoint) DO UPDATE SET p256dh = excluded.p256dh, auth = excluded.auth,
				quiet_start = excluded.quiet_start, quiet_end = excluded.quiet_end,
				quiet_tz = excluded.quiet_tz, updated_at = excluded.updated_at`,
			sub.Endpoint, sub.P256dh, sub.Auth, sub.QuietStart, sub.QuietEnd, sub.QuietTZ, now, now)
		return err
	})
}

// DeletePushSubscription removes a subscription. A missing endpoint is not an
// error, so unsubscribing twice and pruning expired endpoints are safe.
func (s *Store) DeletePushSubscription(ctx context.Context, endpoint string) error {
	return s.withTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`DELETE FROM push_subscriptions WHERE endpoint = ?`, endpoint)
		return err
	})
}

// ListPushSubscriptions returns all subscriptions, oldest first.
func (s *Store) ListPushSubscriptions(ctx context.Context) ([]model.PushSubscription, error) {
	var out []model.PushSubscription
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		rows, err := tx.Query(`SELECT endpoint, p256dh, auth, quiet_start, quiet_end, quiet_tz, created_at, updated_at
			FROM push_subscriptions ORDER BY created_at, endpoint`)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var p model.PushSubscription
			var created, updated string
			if err := rows.Scan(&p.Endpoint, &p.P256dh, &p.Auth, &p.QuietStart, &p.QuietEnd, &p.QuietTZ, &created, &updated); err != nil {
				return err
			}
			if p.CreatedAt, err = parseTime(created); err != nil {
				return err
			}
			if p.UpdatedAt, err = parseTime(updated); err != nil {
				return err
			}
			out = append(out, p)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, fmt.Errorf("list push subscriptions: %w", err)
	}
	return out, nil
}

func getSettingTx(tx *sql.Tx, key string) (string, bool, error) {
	var v string
	err := tx.QueryRow(`SELECT value FROM settings WHERE key = ?`, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	return v, err == nil, err
}

func setSettingTx(tx *sql.Tx, actor, key, value string) error {
	_, err := tx.Exec(`INSERT INTO settings (key, value, updated_by, updated_at) VALUES (?, ?, ?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_by = excluded.updated_by, updated_at = excluded.updated_at`,
		key, value, actor, nowString())
	return err
}

// EnsurePushKeys returns the stored VAPID key pair. When none is stored it
// calls gen once inside the write transaction, so concurrent callers cannot
// store two different pairs, and keeps the result.
func (s *Store) EnsurePushKeys(ctx context.Context, gen func() (priv, pub string, err error)) (priv, pub string, err error) {
	err = s.withTx(ctx, func(tx *sql.Tx) error {
		p, okPriv, err := getSettingTx(tx, settingVAPIDPrivate)
		if err != nil {
			return err
		}
		q, okPub, err := getSettingTx(tx, settingVAPIDPublic)
		if err != nil {
			return err
		}
		if okPriv && okPub {
			priv, pub = p, q
			return nil
		}
		p, q, err = gen()
		if err != nil {
			return fmt.Errorf("generate vapid keys: %w", err)
		}
		if err := setSettingTx(tx, "system", settingVAPIDPrivate, p); err != nil {
			return err
		}
		if err := setSettingTx(tx, "system", settingVAPIDPublic, q); err != nil {
			return err
		}
		priv, pub = p, q
		return nil
	})
	if err != nil {
		return "", "", fmt.Errorf("ensure push keys: %w", err)
	}
	return priv, pub, nil
}

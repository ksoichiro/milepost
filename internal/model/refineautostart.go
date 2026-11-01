package model

import (
	"fmt"
	"strings"
	"time"
)

const (
	// DefaultRefineAutoStartDelay is how long a task must stay unedited before
	// automatic refine starts on it, when neither Preferences nor the config
	// says otherwise.
	DefaultRefineAutoStartDelay = 5 * time.Minute
	// MinRefineAutoStartDelay keeps the wait longer than the 30 second loop
	// that acts on it.
	MinRefineAutoStartDelay = time.Minute
)

const (
	// DefaultRefineAutoStartLimit is how many runs one tick may start. One
	// every 30 seconds is about what two concurrent runs finish, so the queue
	// does not grow.
	DefaultRefineAutoStartLimit = 1
	MaxRefineAutoStartLimit     = 20
)

// ValidateRefineAutoStartLimit reports a limit outside 1 to
// MaxRefineAutoStartLimit.
func ValidateRefineAutoStartLimit(n int) error {
	if n < 1 || n > MaxRefineAutoStartLimit {
		return fmt.Errorf("auto start limit %d must be between 1 and %d", n, MaxRefineAutoStartLimit)
	}
	return nil
}

// ParseRefineAutoStartDelay parses a Go duration such as "5m" and enforces
// the minimum.
func ParseRefineAutoStartDelay(s string) (time.Duration, error) {
	d, err := time.ParseDuration(strings.TrimSpace(s))
	if err != nil {
		return 0, fmt.Errorf("auto start delay %q: want a duration such as 5m", s)
	}
	if d < MinRefineAutoStartDelay {
		return 0, fmt.Errorf("auto start delay %q must be at least %s", s, FormatRefineAutoStartDelay(MinRefineAutoStartDelay))
	}
	return d, nil
}

// FormatRefineAutoStartDelay renders d like "5m" or "1h30m" instead of Go's
// "5m0s" and "1h30m0s".
func FormatRefineAutoStartDelay(d time.Duration) string {
	s := d.String()
	if strings.HasSuffix(s, "m0s") {
		s = strings.TrimSuffix(s, "0s")
	}
	if strings.HasSuffix(s, "h0m") {
		s = strings.TrimSuffix(s, "0m")
	}
	return s
}

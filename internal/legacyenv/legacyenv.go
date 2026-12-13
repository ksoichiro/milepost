// Package legacyenv carries the environment variables of the old name into the
// new one. The project was renamed from fuda to milepost, and a launchd plist,
// a shell profile or a token script of the owner may still set FUDA_*.
package legacyenv

import (
	"os"
	"strings"
)

const (
	oldPrefix = "FUDA_"
	newPrefix = "MILEPOST_"
)

// Migrate renames every FUDA_* variable of the process to MILEPOST_*, keeping
// the MILEPOST_* one when both are set. The old name is removed so that it is
// not handed on to children: an agent must never inherit FUDA_TOKEN, which the
// agent environment filters by its new name only. Call it first in main.
func Migrate() {
	for _, kv := range os.Environ() {
		k, v, ok := strings.Cut(kv, "=")
		if !ok || !strings.HasPrefix(k, oldPrefix) {
			continue
		}
		nk := newPrefix + strings.TrimPrefix(k, oldPrefix)
		if _, set := os.LookupEnv(nk); !set {
			_ = os.Setenv(nk, v)
		}
		_ = os.Unsetenv(k)
	}
}

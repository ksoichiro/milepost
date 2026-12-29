package cli

import (
	"path/filepath"
	"testing"

	"github.com/ksoichiro/milepost/internal/agent/images"
	"github.com/ksoichiro/milepost/internal/config"
	"github.com/ksoichiro/milepost/internal/store/storetest"
)

// The Refine status (and so the Launch template preview) must report the
// top-level language, which already folds in the deprecated refine.language
// and the English default.
func TestNewRefineManagerUsesTopLevelLanguage(t *testing.T) {
	tests := []struct {
		name       string
		lang       string
		refineLang string
		want       string
	}{
		{"default", "English", "", "English"},
		{"top-level only", "Japanese", "", "Japanese"},
		{"top-level wins", "Japanese", "French", "Japanese"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			st, err := storetest.Open(t.Context(), filepath.Join(t.TempDir(), "fuda.db"))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = st.Close() })
			cfg := config.Default()
			cfg.Language = tc.lang
			cfg.Refine.Language = tc.refineLang
			m := newRefineManager(st, t.TempDir(), cfg.Refine, cfg.Agent, cfg.Sort, cfg.Language, images.NewTaskStore(t.TempDir()), newDetector(cfg.Refine))
			status, err := m.Status(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if status.DefaultLanguage != tc.want {
				t.Errorf("default_language = %q, want %q", status.DefaultLanguage, tc.want)
			}
		})
	}
}

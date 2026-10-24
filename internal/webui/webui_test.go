package webui_test

import (
	"testing"

	"github.com/ksoichiro/fuda/internal/webui"
)

// A fresh clone holds only .gitkeep in dist, so the server must fall back to
// the plain text root instead of serving a missing index.html.
func TestFSReportsMissingIndex(t *testing.T) {
	if f, ok := webui.FS(); ok || f != nil {
		t.Fatalf("FS() = %v, %v; want nil, false", f, ok)
	}
}

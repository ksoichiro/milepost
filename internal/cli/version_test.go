package cli

import (
	"runtime/debug"
	"testing"
)

func TestResolveVersion(t *testing.T) {
	vcs := func(settings ...debug.BuildSetting) *debug.BuildInfo {
		return &debug.BuildInfo{Settings: settings}
	}
	rev := debug.BuildSetting{Key: "vcs.revision", Value: "5d3ae9ec02fe48dc971ca7ea86e320143a41cec0"}
	tests := []struct {
		name    string
		ldflags string
		info    *debug.BuildInfo
		want    string
	}{
		{"ldflags win", "v1.2.0-3-gabc1234", vcs(rev), "v1.2.0-3-gabc1234"},
		{"revision", "dev", vcs(rev), "5d3ae9e"},
		{"modified", "dev", vcs(rev, debug.BuildSetting{Key: "vcs.modified", Value: "true"}), "5d3ae9e-dirty"},
		{"clean", "dev", vcs(rev, debug.BuildSetting{Key: "vcs.modified", Value: "false"}), "5d3ae9e"},
		{"no vcs", "dev", vcs(), "dev"},
		{"no build info", "dev", nil, "dev"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := resolveVersion(tt.ldflags, tt.info); got != tt.want {
				t.Errorf("resolveVersion() = %q, want %q", got, tt.want)
			}
		})
	}
}

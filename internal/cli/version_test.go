package cli

import (
	"bytes"
	"encoding/json"
	"runtime/debug"
	"testing"

	"github.com/ksoichiro/milepost/internal/model"
)

func TestResolveCommit(t *testing.T) {
	const rev = "5d3ae9ec02fe48dc971ca7ea86e320143a41cec0"
	stamp := func(modified string) *debug.BuildInfo {
		return &debug.BuildInfo{Settings: []debug.BuildSetting{
			{Key: "vcs.revision", Value: rev}, {Key: "vcs.modified", Value: modified},
		}}
	}
	tests := []struct {
		name, commit, tree   string
		info                 *debug.BuildInfo
		wantCommit, wantTree string
	}{
		{"ldflags win", "abc", "clean", stamp("true"), "abc", "clean"},
		{"local changes in ldflags", "abc", "dirty", stamp("false"), "abc", "dirty"},
		{"clean stamp", "", "", stamp("false"), rev, "clean"},
		{"modified stamp", "", "", stamp("true"), rev, ""},
		{"no commit is never clean", "", "clean", &debug.BuildInfo{}, "", ""},
		{"no build info", "", "", nil, "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			commit, tree := resolveCommit(tt.commit, tt.tree, tt.info)
			if commit != tt.wantCommit || tree != tt.wantTree {
				t.Errorf("resolveCommit() = %q, %q, want %q, %q", commit, tree, tt.wantCommit, tt.wantTree)
			}
		})
	}
}

func TestVersionJSON(t *testing.T) {
	cmd := NewRootCmd()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"version", "--json"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatalf("%v: %s", err, out.String())
	}
	if got["version"] != Version || got["commit"] != Commit || got["protocol"] != float64(model.RunnerProtocol) {
		t.Errorf("version --json = %v", got)
	}
	if _, ok := got["clean"].(bool); !ok {
		t.Errorf("clean is missing: %v", got)
	}
	if got["sequence"] != float64(sequence()) {
		t.Errorf("sequence = %v, want %d", got["sequence"], sequence())
	}
}

// A plain go build has no sequence. It must not look like a newer build.
func TestSequence(t *testing.T) {
	old := Sequence
	t.Cleanup(func() { Sequence = old })
	for in, want := range map[string]int{"": 0, "x": 0, "-3": 0, "1234": 1234} {
		Sequence = in
		if got := sequence(); got != want {
			t.Errorf("sequence of %q = %d, want %d", in, got, want)
		}
	}
}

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

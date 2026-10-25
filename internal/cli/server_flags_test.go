package cli

import (
	"testing"

	"github.com/ksoichiro/fuda/internal/config"
)

func TestServerRunFlagsOverrideConfig(t *testing.T) {
	cmd := newServerRunCmd()
	if err := cmd.ParseFlags([]string{"--base-path", "pv", "--instance-label", "preview"}); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	if err := applyServerFlags(cmd, &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.BasePath != "/pv/" || cfg.InstanceLabel != "preview" {
		t.Errorf("got base %q label %q", cfg.BasePath, cfg.InstanceLabel)
	}
}

func TestServerRunFlagsUnsetKeepConfig(t *testing.T) {
	cmd := newServerRunCmd()
	if err := cmd.ParseFlags(nil); err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{BasePath: "/env/", InstanceLabel: "env"}
	if err := applyServerFlags(cmd, &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.BasePath != "/env/" || cfg.InstanceLabel != "env" {
		t.Errorf("got base %q label %q", cfg.BasePath, cfg.InstanceLabel)
	}
}

func TestServerRunRejectsInvalidBasePathFlag(t *testing.T) {
	cmd := newServerRunCmd()
	if err := cmd.ParseFlags([]string{"--base-path", "/a//b"}); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	if err := applyServerFlags(cmd, &cfg); err == nil {
		t.Error("want error for invalid --base-path")
	}
}

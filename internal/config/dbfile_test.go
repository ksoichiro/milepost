package config

import (
	"path/filepath"
	"testing"
)

func TestDBPathIsMilepostDB(t *testing.T) {
	c := Config{DataDir: "/data"}
	if got, want := c.DBPath(), filepath.Join("/data", "milepost.db"); got != want {
		t.Fatalf("DBPath() = %q, want %q", got, want)
	}
}

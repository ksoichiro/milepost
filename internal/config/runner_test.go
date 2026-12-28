package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunnerFileRoundTrip(t *testing.T) {
	isolate(t)
	if _, err := LoadRunner(); err == nil || !strings.Contains(err.Error(), "runner register") {
		t.Fatalf("missing file: %v", err)
	}
	want := Runner{URL: "https://tracker.example", Name: "laptop", Token: "secret", MaxAI: 3, MaxOps: 5}
	for range 2 { // the second write replaces the first
		if err := SaveRunner(want); err != nil {
			t.Fatal(err)
		}
	}
	fi, err := os.Stat(RunnerFilePath())
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %v, %v", fi.Mode(), err)
	}
	if got, err := LoadRunner(); err != nil || got != want {
		t.Fatalf("got %+v, %v", got, err)
	}
	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(RunnerFilePath()), ".runner-*")); len(left) != 0 {
		t.Errorf("temporary files are left: %v", left)
	}
	if err := os.Chmod(RunnerFilePath(), 0o640); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadRunner(); err == nil || !strings.Contains(err.Error(), "chmod 600") {
		t.Errorf("a file others can read was accepted: %v", err)
	}
}

func TestLoadRunnerRefusesBadFiles(t *testing.T) {
	isolate(t)
	if err := SaveRunner(Runner{}); err != nil {
		t.Fatal(err)
	}
	for body, want := range map[string]string{
		`url = "https://a"`: "token is empty",
		"url = \"https://a\"\ntoken = \"x\"\nmax_ai = 0":    "between 1 and 100",
		"url = \"https://a\"\ntoken = \"x\"\nmax_ops = 101": "between 1 and 100",
		"url = \"http://a\"\ntoken = \"x\"":                 "must use https",
		"url = ":                                            "read ",
	} {
		if err := os.WriteFile(RunnerFilePath(), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadRunner(); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: err = %v, want %q", body, err, want)
		}
	}
	if err := os.WriteFile(RunnerFilePath(), []byte("url = \"https://a\"\ntoken = \"x\""), 0o600); err != nil {
		t.Fatal(err)
	}
	if r, err := LoadRunner(); err != nil || r.MaxAI != 2 || r.MaxOps != 4 {
		t.Errorf("defaults: %+v, %v", r, err)
	}
}

func TestCheckRunnerURL(t *testing.T) {
	for raw, ok := range map[string]bool{
		"https://tracker.example:8443": true, "http://127.0.0.1:3832": true, "http://localhost:1": true, "http://[::1]:1": true,
		"http://tracker.example": false, "http://192.168.0.2:3832": false, "http://localhost.example": false, "ftp://localhost": false, "": false, "tracker": false,
	} {
		if err := CheckRunnerURL(raw); (err == nil) != ok {
			t.Errorf("%q: %v", raw, err)
		}
	}
}

func TestLoadWithoutTokenRunsNoCommand(t *testing.T) {
	home := isolate(t)
	marker := filepath.Join(home, "ran")
	if err := os.MkdirAll(filepath.Dir(configFilePath()), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(configFilePath(), []byte("url = \"https://a\"\ntoken_command = \"touch "+marker+"; exit 1\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := LoadWithoutToken()
	if err != nil || c.Token != "" || c.URL != "https://a" {
		t.Fatalf("%+v, %v", c, err)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Error("the token command ran")
	}
	if _, err := Load(); err == nil {
		t.Error("Load ignored the failing token command")
	}
}

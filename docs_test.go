package milepost

import (
	"os"
	"strings"
	"testing"
)

// The embed would go stale only if the directive pointed at a copy, so pin
// that every document equals the file the owner edits.
func TestDocsMatchDisk(t *testing.T) {
	files := map[string]string{
		"readme":        "README.md",
		"configuration": "docs/configuration.md",
		"deploy":        "deploy/README.md",
		"skill":         "plugins/milepost/skills/milepost-workflow/SKILL.md",
		"webui":         "docs/web-ui.md",
	}
	docs := Docs()
	if len(docs) != len(files) {
		t.Fatalf("got %d docs, want %d", len(docs), len(files))
	}
	for _, d := range docs {
		path, ok := files[d.Name]
		if !ok {
			t.Errorf("unexpected doc %q", d.Name)
			continue
		}
		want, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if d.Content != string(want) {
			t.Errorf("%s: embedded content differs from %s", d.Name, path)
		}
	}
}

func TestGetAndIndex(t *testing.T) {
	d, ok := Get(" README ")
	if !ok || !strings.Contains(d.Content, "Quickstart") {
		t.Errorf("Get(README) = %v, %v", ok, len(d.Content))
	}
	// The config keys moved out of the README, so an agent asking how to set
	// one must still find them in the embedded documents.
	c, ok := Get("configuration")
	if !ok || !strings.Contains(c.Content, "config.toml") {
		t.Errorf("Get(configuration) = %v, %v", ok, len(c.Content))
	}
	if _, ok := Get("nope"); ok {
		t.Error("Get(nope) found a document")
	}
	for _, n := range Names() {
		if !strings.Contains(Index(), "- "+n+": ") {
			t.Errorf("index lacks %s", n)
		}
	}
}

// Help answers "how do I use screen X" only from the embedded guide, so every
// screen the Rail and the command palette reach must be named in it.
func TestWebUIGuideCoversScreens(t *testing.T) {
	d, ok := Get("webui")
	if !ok {
		t.Fatal("no webui document")
	}
	for _, screen := range []string{
		"Tasks", "Milestones", "Labels", "Schedules", "Branches", "Merged", "Graph",
		"Ask", "Refine", "Settings", "Preferences", "Ask about milepost",
		"Hide reviewed", "Problem", "Create prevention task", "Copy revert command",
	} {
		if !strings.Contains(d.Content, screen) {
			t.Errorf("web UI guide does not mention %q", screen)
		}
	}
	if !strings.Contains(Index(), "Merged") {
		t.Error("index does not tell an agent that the guide covers the Merged view")
	}
}

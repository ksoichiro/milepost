package fuda

import (
	"os"
	"strings"
	"testing"
)

// The embed would go stale only if the directive pointed at a copy, so pin
// that every document equals the file the owner edits.
func TestDocsMatchDisk(t *testing.T) {
	files := map[string]string{
		"readme": "README.md",
		"deploy": "deploy/README.md",
		"skill":  "plugins/fuda/skills/fuda-workflow/SKILL.md",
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
	if !ok || !strings.Contains(d.Content, "config.toml") {
		t.Errorf("Get(README) = %v, %v", ok, len(d.Content))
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

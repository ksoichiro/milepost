package webui

import (
	"testing"
	"testing/fstest"
)

// A fresh clone holds only .gitkeep in dist, so the server must fall back to
// the plain text root instead of serving a missing index.html.
func TestFSReportsMissingIndex(t *testing.T) {
	root := fstest.MapFS{"dist/.gitkeep": {}}
	if f, ok := sub(root); ok || f != nil {
		t.Fatalf("sub() = %v, %v; want nil, false", f, ok)
	}
}

func TestFSReportsPresentIndex(t *testing.T) {
	root := fstest.MapFS{
		"dist/.gitkeep":   {},
		"dist/index.html": {Data: []byte("<html></html>")},
	}
	f, ok := sub(root)
	if !ok || f == nil {
		t.Fatalf("sub() = %v, %v; want fs, true", f, ok)
	}
	file, err := f.Open("index.html")
	if err != nil {
		t.Fatal(err)
	}
	_ = file.Close()
}

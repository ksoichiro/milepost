// Package webui embeds the web UI build produced by `pnpm build` in web/.
package webui

import (
	"embed"
	"io/fs"
)

// The all: prefix includes dotfiles, so the committed .gitkeep keeps dist
// non-empty and `go build` works on a clone that has never built the web UI.
//
//go:embed all:dist
var dist embed.FS

// FS returns the built web UI and true, or nil and false when the build is
// absent (only .gitkeep present), so the server can fall back to its plain
// text root.
func FS() (fs.FS, bool) {
	return sub(dist)
}

// sub takes the filesystem as a parameter so tests can cover both cases
// without depending on whether the embedded dist holds a build.
func sub(root fs.FS) (fs.FS, bool) {
	d, err := fs.Sub(root, "dist")
	if err != nil {
		return nil, false
	}
	if _, err := fs.Stat(d, "index.html"); err != nil {
		return nil, false
	}
	return d, true
}

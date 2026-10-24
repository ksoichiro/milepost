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
	sub, err := fs.Sub(dist, "dist")
	if err != nil {
		return nil, false
	}
	if _, err := fs.Stat(sub, "index.html"); err != nil {
		return nil, false
	}
	return sub, true
}

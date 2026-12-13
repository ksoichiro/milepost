// Package plugins embeds the Claude Code plugin in plugins/milepost so agent
// sessions can load the plugin that matches the running server, whatever the
// owner installed.
package plugins

import (
	"embed"
	"io/fs"
)

// all: keeps the hidden .claude-plugin directory, which holds plugin.json.
//
//go:embed all:milepost
var files embed.FS

// FS returns the plugin tree rooted at the plugin directory.
func FS() fs.FS {
	sub, err := fs.Sub(files, "milepost")
	if err != nil {
		panic(err) // "milepost" is a literal that the embed directive guarantees
	}
	return sub
}

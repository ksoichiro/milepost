package milepost

import (
	"bytes"
	"embed"
	"errors"
	"html"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// The service files that belong to this build. An update replaces the binary
// only, so the web UI compares them with the installed ones.
//
//go:embed deploy/systemd deploy/launchd
var serviceFiles embed.FS

// SystemdUnits are the units of the server that `make install-vps-units` copies.
// The off-site backup has its own command and is not among them.
var SystemdUnits = []string{
	"milepost.service",
	"milepost-backup.service",
	"milepost-backup.timer",
	"milepost-updater.path",
	"milepost-updater.service",
}

// SystemdUnitsChanged reports whether a unit in dir is missing or is not the one
// of this build.
func SystemdUnitsChanged(dir string) (bool, error) {
	for _, name := range SystemdUnits {
		want, err := serviceFiles.ReadFile("deploy/systemd/" + name)
		if err != nil {
			return false, err
		}
		got, err := os.ReadFile(filepath.Join(dir, name))
		if errors.Is(err, fs.ErrNotExist) {
			return true, nil
		}
		if err != nil {
			return false, err
		}
		if !bytes.Equal(got, want) {
			return true, nil
		}
	}
	return false, nil
}

// PlistsChanged reports whether an agent in dir is not the one of this build for
// the installation directory and label. A missing one does not count: the
// preview agent, say, is removed on purpose on some machines.
func PlistsChanged(dir, installDir, label string) (bool, error) {
	files, err := fs.Glob(serviceFiles, "deploy/launchd/*.plist")
	if err != nil {
		return false, err
	}
	for _, file := range files {
		name := strings.TrimSuffix(filepath.Base(file), ".plist")
		if name == "milepost-runner" {
			continue // installed by a command of its own
		}
		tmpl, err := serviceFiles.ReadFile(file)
		if err != nil {
			return false, err
		}
		got, err := os.ReadFile(filepath.Join(dir, label+strings.TrimPrefix(name, "milepost")+".plist"))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return false, err
		}
		if string(got) != renderPlist(string(tmpl), installDir, label) {
			return true, nil
		}
	}
	return false, nil
}

var shellSafe = regexp.MustCompile(`^[A-Za-z0-9_@%+=:,./-]+$`)

// renderPlist does what scripts/install-plists.py does. A test compares them.
func renderPlist(tmpl, installDir, label string) string {
	quoted := installDir
	if !shellSafe.MatchString(quoted) {
		quoted = "'" + strings.ReplaceAll(quoted, "'", `'"'"'`) + "'"
	}
	esc := func(s string) string {
		// Quotes stay as they are, unlike in html.EscapeString.
		return strings.NewReplacer("&#39;", "'", "&#34;", `"`).Replace(html.EscapeString(s))
	}
	return strings.ReplaceAll(strings.ReplaceAll(tmpl, "@INSTALL_DIR@", esc(quoted)), "@LABEL@", esc(label))
}

// Package gitenv holds the environment milepost's own git commands start from.
//
// The server runs under launchd, whose PATH lacks Homebrew and similar
// directories. git itself is found (/usr/bin/git), but the programs the
// owner's git config names are not: with commit.gpgsign set, every commit
// milepost makes (Create repository, the initial commit of an empty repository,
// local merges) fails with "cannot run gpg". The server therefore sets the
// owner's login shell environment here once at start, as it does for gh, and
// git commands use it as their base. Unset, the base is the process
// environment, which is what tests and a server started from a terminal get.
package gitenv

import (
	"os"
	"slices"
	"sync/atomic"
)

var base atomic.Pointer[[]string]

// Set makes env the base environment of git commands. Nil restores the
// process environment.
func Set(env []string) {
	if env == nil {
		base.Store(nil)
		return
	}
	c := slices.Clone(env)
	base.Store(&c)
}

// Environ returns a copy of the base environment, to append git's own
// variables to.
func Environ() []string {
	if p := base.Load(); p != nil {
		return slices.Clone(*p)
	}
	return os.Environ()
}

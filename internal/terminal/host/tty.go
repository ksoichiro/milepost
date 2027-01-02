package host

import (
	"os"

	"golang.org/x/sys/unix"
)

// foreground returns the process group that reads the keys, 0 when there is
// none.
func foreground(tty *os.File) int {
	group := 0
	if c, err := tty.SyscallConn(); err == nil {
		_ = c.Control(func(fd uintptr) {
			if g, err := unix.IoctlGetInt(int(fd), unix.TIOCGPGRP); err == nil { //nolint:gosec // a file descriptor
				group = g
			}
		})
	}
	return group
}

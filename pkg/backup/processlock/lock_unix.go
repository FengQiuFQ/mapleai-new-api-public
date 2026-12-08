//go:build !windows

package processlock

import (
	"os"

	"golang.org/x/sys/unix"
)

func shared(file *os.File) error    { return unix.Flock(int(file.Fd()), unix.LOCK_SH|unix.LOCK_NB) }
func exclusive(file *os.File) error { return unix.Flock(int(file.Fd()), unix.LOCK_EX|unix.LOCK_NB) }
func unlock(file *os.File) error    { return unix.Flock(int(file.Fd()), unix.LOCK_UN) }

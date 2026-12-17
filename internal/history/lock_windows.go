package history

import (
	"os"

	"golang.org/x/sys/windows"
)

// Closing the lock file (including process termination) releases this lock.
func lockWriter(f *os.File) error {
	return windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_FAIL_IMMEDIATELY|windows.LOCKFILE_EXCLUSIVE_LOCK, 0, 1, 0, &windows.Overlapped{})
}

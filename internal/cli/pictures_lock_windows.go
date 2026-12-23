package cli

import (
	"errors"
	"os"

	"golang.org/x/sys/windows"
)

// lockFolder takes the lock file for this process, which gives it back when it
// ends, however it does; errLocked while another has it.
func lockFolder(path string) (unlock func(), err error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, err
	}
	err = windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY,
		0, 1, 0, &windows.Overlapped{})
	if errors.Is(err, windows.ERROR_LOCK_VIOLATION) {
		f.Close()
		return nil, errLocked
	}
	if err := lockFailed(path, err); err != nil {
		f.Close()
		return nil, err
	}
	return func() { f.Close() }, nil
}

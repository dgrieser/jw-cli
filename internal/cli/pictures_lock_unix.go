//go:build !windows

package cli

import (
	"errors"
	"os"
	"syscall"
)

// lockFolder takes the lock file for this process, which gives it back when it
// ends, however it does; errLocked while another has it.
func lockFolder(path string) (unlock func(), err error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, err
	}
	// a file system that knows no locks goes without
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); errors.Is(err, syscall.EWOULDBLOCK) {
		f.Close()
		return nil, errLocked
	}
	return func() { f.Close() }, nil
}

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
	for {
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if !errors.Is(err, syscall.EINTR) {
			break
		}
	}
	if errors.Is(err, syscall.EWOULDBLOCK) {
		f.Close()
		return nil, errLocked
	}
	if err := lockFailed(path, err); err != nil {
		f.Close()
		return nil, err
	}
	return func() { f.Close() }, nil
}

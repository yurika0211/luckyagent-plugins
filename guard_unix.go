//go:build linux || darwin || freebsd || openbsd || netbsd || dragonfly

package plugins

import (
	"errors"
	"os"
	"syscall"
)

// Keep the inode stable across owners. Closing the descriptor (including on
// process exit) releases the advisory lock.
func acquireGuard(path string) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0600)
	if err != nil {
		return nil, err
	}
	if err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, ErrBusy
		}
		return nil, err
	}
	return f, nil
}

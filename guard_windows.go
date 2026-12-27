package plugins

import (
	"os"
	"syscall"
)

// A zero sharing mode makes the handle exclusive until Close or process exit.
// Opening reparse points directly avoids following a substituted symlink.
func acquireGuard(path string) (*os.File, error) {
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	h, err := syscall.CreateFile(name, syscall.GENERIC_READ|syscall.GENERIC_WRITE, 0, nil, syscall.OPEN_ALWAYS, syscall.FILE_ATTRIBUTE_NORMAL|syscall.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		const sharingViolation = syscall.Errno(32)
		if err == sharingViolation {
			return nil, ErrBusy
		}
		return nil, err
	}
	return os.NewFile(uintptr(h), path), nil
}

//go:build !windows && !linux && !darwin && !freebsd && !openbsd && !netbsd && !dragonfly

package plugins

import "os"

// Other platforms retain the conservative, directory-only protocol.
func acquireGuard(string) (*os.File, error) { return nil, nil }

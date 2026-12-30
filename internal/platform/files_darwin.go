//go:build darwin

package platform

import (
	"errors"

	"golang.org/x/sys/unix"
)

// Why: macOS requires owner read permission for O_RDONLY, while O_SEARCH opens searchable directories (including mode 0300 created under a 0400 umask) on a pinned descriptor for fchmod without requiring read access or pathname-based TOCTOU fallbacks.
func recoverPrivateDirMode(path string) error {
	fd, err := unix.Open(path, unix.O_SEARCH|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	isRoot, err := isUnixRootFD(fd)
	if err != nil {
		return err
	}
	if isRoot {
		return errors.New("cannot protect a filesystem root")
	}
	return unix.Fchmod(fd, 0o700)
}

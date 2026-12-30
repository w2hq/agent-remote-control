//go:build linux

package platform

import (
	"errors"
	"fmt"

	"golang.org/x/sys/unix"
)

// Why: Linux allows opening a directory without read permission via O_PATH so we can verify directory type and non-root identity on the pinned descriptor, then restore 0700 via descriptor-bound fchmodat2(AT_EMPTY_PATH) or /proc/self/fd without any pathname TOCTOU fallback.
func recoverPrivateDirMode(path string) error {
	targetFD, err := unix.Open(path, unix.O_PATH|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	defer unix.Close(targetFD)
	var before unix.Stat_t
	if err := unix.Fstat(targetFD, &before); err != nil {
		return err
	}
	if before.Mode&unix.S_IFMT != unix.S_IFDIR {
		return errors.New("target is not a directory")
	}
	isRoot, err := isUnixRootStat(before)
	if err != nil {
		return err
	}
	if isRoot {
		return errors.New("cannot protect a filesystem root")
	}
	if err := unix.Fchmodat(targetFD, "", 0o700, unix.AT_EMPTY_PATH); err == nil {
		return nil
	} else if !errors.Is(err, unix.EOPNOTSUPP) && !errors.Is(err, unix.ENOSYS) && !errors.Is(err, unix.EINVAL) {
		return err
	}
	return unix.Chmod(fmt.Sprintf("/proc/self/fd/%d", targetFD), 0o700)
}

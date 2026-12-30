//go:build unix

package platform

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

func isUnixRootPath(path string) bool {
	if path == "" {
		return true
	}
	clean := filepath.Clean(path)
	if clean == string(filepath.Separator) {
		return true
	}
	if abs, err := filepath.Abs(clean); err == nil && filepath.Dir(abs) == abs {
		return true
	}
	return false
}

func isUnixRootStat(target unix.Stat_t) (bool, error) {
	var root unix.Stat_t
	if err := unix.Stat("/", &root); err != nil {
		return false, err
	}
	return target.Dev == root.Dev && target.Ino == root.Ino, nil
}

func isUnixRootFD(fd int) (bool, error) {
	var target unix.Stat_t
	if err := unix.Fstat(fd, &target); err != nil {
		return false, err
	}
	return isUnixRootStat(target)
}

// Why: Enforce owner-only 0700 via fchmod on a verified directory descriptor so umask, symlink swaps, or filesystem roots cannot weaken or corrupt permissions, while still recovering owner-owned directories lacking read permission.
func PrivateDir(path string) error {
	if isUnixRootPath(path) {
		return errors.New("Cannot protect the private directory: cannot protect a filesystem root")
	}
	if err := os.MkdirAll(path, 0o700); err != nil {
		return err
	}
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if errors.Is(err, unix.EACCES) {
		if recoverErr := recoverPrivateDirMode(path); recoverErr != nil {
			return fmt.Errorf("Cannot protect the private directory: %w", recoverErr)
		}
		return nil
	}
	if err != nil {
		return fmt.Errorf("Cannot protect the private directory: %w", err)
	}
	defer unix.Close(fd)
	isRoot, err := isUnixRootFD(fd)
	if err != nil {
		return fmt.Errorf("Cannot protect the private directory: %w", err)
	}
	if isRoot {
		return errors.New("Cannot protect the private directory: cannot protect a filesystem root")
	}
	if err := unix.Fchmod(fd, 0o700); err != nil {
		return fmt.Errorf("Cannot protect the private directory: %w", err)
	}
	return nil
}

// Why: Create an exclusive 0600 file in an externally owned directory without modifying the parent directory's mode.
func CreatePrivateFile(path string) (*os.File, error) {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return nil, err
	}
	if err := file.Chmod(0o600); err != nil {
		_ = file.Close()
		_ = os.Remove(path)
		return nil, err
	}
	return file, nil
}

func ClassifyReplaceError(err error) string {
	if err == nil {
		return ""
	}
	if errors.Is(err, os.ErrPermission) {
		return "permission-denied"
	}
	return "io-error"
}

func ReplaceFile(from, to string) error { return os.Rename(from, to) }

func TryLock(file *os.File) (bool, error) { return TryFileLock(file, false) }

func TryFileLock(file *os.File, shared bool) (bool, error) {
	mode := unix.LOCK_EX
	if shared {
		mode = unix.LOCK_SH
	}
	err := unix.Flock(int(file.Fd()), mode|unix.LOCK_NB)
	if errors.Is(err, unix.EWOULDBLOCK) {
		return false, nil
	}
	return err == nil, err
}

func Lock(file *os.File, shared bool) error {
	mode := unix.LOCK_EX
	if shared {
		mode = unix.LOCK_SH
	}
	for {
		err := unix.Flock(int(file.Fd()), mode)
		if !errors.Is(err, unix.EINTR) {
			return err
		}
	}
}

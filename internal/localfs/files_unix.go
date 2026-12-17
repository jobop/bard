//go:build unix

package localfs

import (
	"os"
	"path/filepath"
	"syscall"
)

func Owned(_ string, st os.FileInfo) bool {
	s, ok := st.Sys().(*syscall.Stat_t)
	return ok && int(s.Uid) == os.Getuid()
}

func Private(path string, st os.FileInfo) bool {
	return st.Mode().Perm()&077 == 0 && Owned(path, st)
}

func FileID(st os.FileInfo) (uint64, uint64) {
	if stat, ok := st.Sys().(*syscall.Stat_t); ok {
		return uint64(stat.Dev), uint64(stat.Ino)
	}
	return 0, 0
}

func OpenState(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
}

func Lock(f *os.File) error {
	return syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
}

func Commit(temp, path string) error {
	if err := os.Rename(temp, path); err != nil {
		return err
	}
	parent, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer parent.Close()
	return parent.Sync()
}

const (
	AddressInUse      = syscall.EADDRINUSE
	ConnectionRefused = syscall.ECONNREFUSED
)

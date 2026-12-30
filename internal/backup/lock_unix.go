//go:build !windows

package backup

import (
	"errors"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"

	"github.com/oh-my-cpa/oh-my-cpa/internal/repository"
)

type DataLock struct{ file *os.File }

func LockDatabase(path string) (*DataLock, error) {
	file, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := unix.Flock(int(file.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		file.Close()
		return nil, errors.New("database is already in use by another OMC process")
	}
	// The offline commands and a restore at start-up open the database themselves before
	// repository.Open does, and all of them take this lock first. SQLite on Windows does not
	// read the setting, so that lock leaves it out.
	if err := repository.SetSQLiteTempDirectory(filepath.Dir(path)); err != nil {
		file.Close()
		return nil, err
	}
	return &DataLock{file}, nil
}
func (lock *DataLock) Close() error {
	if lock == nil {
		return nil
	}
	return lock.file.Close()
}
func syncDirectory(path string) error {
	directory, err := os.Open(path)
	if err != nil {
		return err
	}
	defer directory.Close()
	return directory.Sync()
}

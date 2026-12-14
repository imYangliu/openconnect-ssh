// Package privatefs provides Tunless's private state files, locks and durable replacements.
package privatefs

import (
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
)

var ErrBusy = errors.New("private file already locked")

// Lock holds an exclusive, nonblocking lock until Close. Do not unlink a live lock.
func Lock(path string) (*os.File, error) {
	f, err := open(path, os.O_CREATE|os.O_RDWR)
	if err != nil {
		return nil, err
	}
	if err = lock(f); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

func Read(path string) (*os.File, error)   { return open(path, os.O_RDONLY) }
func Append(path string) (*os.File, error) { return open(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND) }
func Create(path string) (*os.File, error) { return open(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY) }
func Temp(dir, prefix string) (*os.File, error) {
	for range 10 {
		f, err := Create(filepath.Join(dir, prefix+rand.Text()))
		if !errors.Is(err, os.ErrExist) {
			return f, err
		}
	}
	return nil, os.ErrExist
}

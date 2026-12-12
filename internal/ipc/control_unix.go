//go:build !windows

// Package ipc implements the private per-user control transport.
package ipc

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"time"

	"github.com/imyangliu/openconnect-ssh/internal/privatefs"
)

func Dial(ctx context.Context, path string) (net.Conn, error) {
	return (&net.Dialer{}).DialContext(ctx, "unix", path)
}

func Listen(path string) (listener net.Listener, release func(), errOut error) {
	dir := filepath.Dir(path)
	if err := privatefs.EnsureDir(dir); err != nil {
		return nil, nil, err
	}
	lock, err := privatefs.Lock(path + ".lock")
	if errors.Is(err, privatefs.ErrBusy) {
		return nil, nil, errors.New("OCH is already serving this socket")
	}
	if err != nil {
		return nil, nil, err
	}
	defer func() {
		if errOut != nil {
			lock.Close()
		}
	}()
	if info, err := os.Lstat(path); err == nil {
		if info.Mode()&os.ModeSocket == 0 {
			return nil, nil, errors.New("refusing to remove a non-socket at socket path")
		}
		probe, err := net.DialTimeout("unix", path, time.Second)
		if err == nil {
			probe.Close()
			return nil, nil, errors.New("socket is already in use")
		}
		if err = os.Remove(path); err != nil {
			return nil, nil, err
		}
	} else if !os.IsNotExist(err) {
		return nil, nil, err
	}

	l, e := net.Listen("unix", path)
	if e != nil {
		return nil, nil, e
	}
	if e = os.Chmod(path, 0600); e != nil {
		l.Close()
		return nil, nil, e
	}
	return l, func() {
		os.Remove(path)
		lock.Close()
	}, nil
}

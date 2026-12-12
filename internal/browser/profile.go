package browser

import (
	"crypto/rand"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/imyangliu/openconnect-ssh/internal/privatefs"
)

const profileMarker = "och-cas-browser-profile-v1\n"

func prepareProfile(path string) (string, func(), error) {
	if path == "" {
		path = filepath.Join(os.TempDir(), "och-cas-browser-"+rand.Text())
		if err := privatefs.EnsureDir(path); err != nil {
			return "", nil, errors.New("cannot create private browser profile")
		}
		return path, func() {
			// Browser helpers may still be releasing handles after their job exits.
			for range 20 {
				if os.RemoveAll(path) == nil {
					return
				}
				time.Sleep(50 * time.Millisecond)
			}
		}, nil
	}
	if !filepath.IsAbs(path) {
		return "", nil, errors.New("OCH browser profile directory must be absolute")
	}
	path = filepath.Clean(path)
	if err := privatefs.EnsureDir(path); err != nil {
		return "", nil, errors.New("cannot use private OCH browser directory; check ownership and permissions")
	}
	if err := checkProfileMarker(path); err != nil {
		return "", nil, err
	}
	lock, err := privatefs.Lock(filepath.Join(path, ".och-profile.lock"))
	if errors.Is(err, privatefs.ErrBusy) {
		return "", nil, errors.New("another OCH login is using this browser profile")
	}
	if err != nil {
		return "", nil, errors.New("cannot lock OCH browser profile")
	}
	return path, func() { _ = lock.Close() }, nil
}

func checkProfileMarker(path string) error {
	marker := filepath.Join(path, ".och-profile")
	file, err := privatefs.Read(marker)
	if err == nil {
		defer file.Close()
		data, readErr := io.ReadAll(io.LimitReader(file, 128))
		if readErr != nil || string(data) != profileMarker {
			return errors.New("invalid OCH browser profile marker")
		}
		return nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return errors.New("cannot inspect OCH browser profile marker")
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		return errors.New("cannot inspect OCH browser profile directory")
	}
	for _, entry := range entries {
		if entry.Name() != ".och-profile.lock" {
			return errors.New("refusing to use an existing non-OCH browser profile")
		}
	}
	file, err = privatefs.Create(marker)
	if err != nil {
		return errors.New("cannot mark OCH browser profile directory")
	}
	_, err = file.WriteString(profileMarker)
	closeErr := file.Close()
	if err != nil || closeErr != nil {
		return errors.New("cannot write OCH browser profile marker")
	}
	return nil
}

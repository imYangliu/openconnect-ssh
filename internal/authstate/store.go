// Package authstate stores gateway-scoped bearer authentication state.
package authstate

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/imyangliu/openconnect-ssh/internal/privatefs"
)

const maxSize = 2 << 20

var errDecrypt = errors.New("cannot decrypt authentication state for this account; use logout to clear it")

type Binding struct {
	Gateway     string `json:"gateway"`
	Protocol    string `json:"protocol"`
	AuthType    string `json:"auth_type"`
	LoginDomain string `json:"login_domain"`
	Username    string `json:"username"`
	AuthGroup   string `json:"auth_group"`
}
type envelope struct {
	Version int             `json:"version"`
	Binding Binding         `json:"binding"`
	SavedAt time.Time       `json:"saved_at"`
	Data    json.RawMessage `json:"data"`
}
type Store struct {
	path    string
	binding Binding
	lock    *os.File
	mu      sync.Mutex
	closed  bool
}

// Open holds an exclusive lock until Close so an old session cannot overwrite a newer login.
func Open(path string, binding Binding) (*Store, error) {
	if !filepath.IsAbs(path) {
		return nil, errors.New("auth_state_file must be absolute")
	}
	if err := privatefs.EnsureDir(filepath.Dir(path)); err != nil {
		return nil, errors.New("cannot use private authentication directory; check ownership and permissions")
	}
	lock, err := privatefs.Lock(path + ".lock")
	if errors.Is(err, privatefs.ErrBusy) {
		return nil, errors.New("authentication state is in use by another session")
	}
	if err != nil {
		return nil, errors.New("cannot open private authentication state lock")
	}
	return &Store{path: path, binding: binding, lock: lock}, nil
}
func (s *Store) read() ([]byte, error) {
	f, err := privatefs.Read(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, errors.New("cannot read private authentication state")
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxStoredSize+1))
	if err != nil || len(b) > maxStoredSize {
		return nil, errors.New("authentication state is unreadable or too large")
	}
	return unprotect(b)
}
func (s *Store) Load() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, errors.New("authentication state store is closed")
	}
	b, err := s.read()
	if err != nil || b == nil {
		return nil, err
	}
	defer clear(b)
	e, err := decodeEnvelope(b, s.binding)
	if err != nil {
		return nil, err
	}

	return append([]byte(nil), e.Data...), nil
}
func decodeEnvelope(b []byte, binding Binding) (envelope, error) {
	var e envelope
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if err := d.Decode(&e); err != nil {
		return envelope{}, errors.New("authentication state is malformed; use logout to clear it")
	}
	var extra any
	if d.Decode(&extra) != io.EOF || e.Version != 1 || len(e.Data) == 0 || !json.Valid(e.Data) {
		return envelope{}, errors.New("authentication state format is invalid")
	}
	if e.Binding != binding {
		return envelope{}, errors.New("authentication state belongs to a different gateway or identity")
	}
	return e, nil
}
func (s *Store) Save(data []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return errors.New("authentication state store is closed")
	}
	if len(data) == 0 || len(data) > maxSize/2 || !json.Valid(data) {
		return errors.New("invalid authentication state payload")
	}
	// Refuse replacement of unsafe existing paths, even though rename would not follow a symlink.
	if old, err := s.read(); err != nil {
		return err
	} else if old != nil {
		defer clear(old)
		if _, err := decodeEnvelope(old, s.binding); err != nil {
			return err
		}
	}
	b, err := json.Marshal(envelope{Version: 1, Binding: s.binding, SavedAt: time.Now().UTC(), Data: append([]byte(nil), data...)})
	if err != nil {
		return errors.New("cannot encode authentication state")
	}
	defer clear(b)
	if len(b) > maxSize {
		return errors.New("authentication state is too large")
	}
	sealed, err := protect(b)
	if err != nil {
		return err
	}
	f, err := privatefs.Temp(filepath.Dir(s.path), ".och-auth-")
	if err != nil {
		return errors.New("cannot write authentication state")
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(sealed); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err == nil {
		err = closeErr
	}
	if err != nil {
		return errors.New("cannot persist authentication state")
	}
	if err = privatefs.Replace(f.Name(), s.path); err != nil {
		return errors.New("cannot replace or sync authentication state")
	}
	return nil
}
func (s *Store) Clear() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return errors.New("authentication state store is closed")
	}
	if old, err := s.read(); err != nil && !errors.Is(err, errDecrypt) {
		return err
	} else if old != nil {
		defer clear(old)
		var e envelope
		if json.Unmarshal(old, &e) == nil && e.Version == 1 && e.Binding != s.binding {
			return errors.New("authentication state belongs to a different gateway or identity")
		}
	}
	err := os.Remove(s.path)
	if err == nil {
		return privatefs.SyncDir(filepath.Dir(s.path))
	}
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}
func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true

	return s.lock.Close()
}
func Clear(path string, binding Binding) error {
	s, e := Open(path, binding)
	if e != nil {
		return e
	}
	defer s.Close()
	return s.Clear()
}

package authstate

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/imyangliu/openconnect-ssh/internal/testutil"
)

func TestWindowsStateCiphertextAndTamper(t *testing.T) {
	path, b := fixture(t)
	b.Username = "private-fixture-name"
	s, err := Open(path, b)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	payload := []byte("{\"cookie\":\"secret-fixture-123\"}")
	var first []byte
	for range 2 {
		if err = s.Save(payload); err != nil {
			t.Fatal(err)
		}
		raw, e := os.ReadFile(path)
		if e != nil {
			t.Fatal(e)
		}
		if !bytes.HasPrefix(raw, []byte(magic)) || bytes.Equal(first, raw) {
			t.Fatal("expected randomized DPAPI ciphertext")
		}
		for _, v := range []string{b.Gateway, b.Username, "secret-fixture-123"} {
			if bytes.Contains(raw, []byte(v)) {
				t.Fatal("private value present on disk")
			}
		}
		first = raw
	}
	first[len(first)/2] ^= 0x80
	if err = os.WriteFile(path, first, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Load(); err == nil {
		t.Fatal("modified state accepted")
	}
	if err = s.Save(payload); err == nil {
		t.Fatal("corrupt state silently replaced")
	}
	if err = s.Clear(); err != nil {
		t.Fatal(err)
	}
	if err = s.Save(payload); err != nil {
		t.Fatal(err)
	}
	testutil.Public(t, path)
	if _, err = s.Load(); err == nil {
		t.Fatal("overly broad DACL accepted")
	}
	if err = s.Clear(); err == nil {
		t.Fatal("insecure file cleared")
	}
}
func TestWindowsStateRefusesSharedDirectory(t *testing.T) {
	path, b := fixture(t)
	if err := os.Mkdir(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	testutil.Public(t, filepath.Dir(path))
	if s, err := Open(path, b); err == nil {
		s.Close()
		t.Fatal("untrusted directory accepted")
	}
	if _, err := os.Stat(path + ".lock"); !os.IsNotExist(err) {
		t.Fatal("created a file in untrusted directory")
	}
}

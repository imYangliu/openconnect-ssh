package authstate

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/imyangliu/openconnect-ssh/internal/privatefs"
	"github.com/imyangliu/openconnect-ssh/internal/testutil"
)

func fixture(t *testing.T) (string, Binding) {
	t.Helper()
	return filepath.Join(t.TempDir(), "auth", "state.json"), Binding{Gateway: "https://vpn.example", Protocol: "atrust", AuthType: "auth/cas", LoginDomain: "campus"}
}
func TestStateSurvivesCloseAndNewOwner(t *testing.T) {
	path, b := fixture(t)
	s, e := Open(path, b)
	if e != nil {
		t.Fatal(e)
	}
	if e = s.Save([]byte(`{"cookies":[{"value":"fixture-bearer"}]}`)); e != nil {
		t.Fatal(e)
	}
	if _, e = Open(path, b); e == nil {
		t.Fatal("parallel writer accepted")
	}
	s.Close()
	s, e = Open(path, b)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	data, e := s.Load()
	if e != nil || !strings.Contains(string(data), "fixture-bearer") {
		t.Fatal("state lost", e)
	}
	f, err := privatefs.Read(path)
	if err != nil {
		t.Fatal("state permissions", err)
	}
	f.Close()
	if e = s.Clear(); e != nil {
		t.Fatal(e)
	}
	data, e = s.Load()
	if e != nil || data != nil {
		t.Fatal("clear failed")
	}
}
func TestBindingCannotBeLoadedOverwrittenOrCleared(t *testing.T) {
	path, b := fixture(t)
	s, _ := Open(path, b)
	s.Save([]byte(`{"token":"private-fixture"}`))
	s.Close()
	b.Gateway = "https://other.example"
	s, e := Open(path, b)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	for _, e = range []error{func() error { _, e := s.Load(); return e }(), s.Save([]byte(`{}`)), s.Clear()} {
		if e == nil || strings.Contains(e.Error(), "private-fixture") {
			t.Fatal("binding or privacy failure", e)
		}
	}
}
func TestStateRejectsUnsafeFilesAndCorruption(t *testing.T) {
	for _, kind := range []string{"mode", "symlink", "corrupt"} {
		t.Run(kind, func(t *testing.T) {
			path, b := fixture(t)
			s, e := Open(path, b)
			if e != nil {
				t.Fatal(e)
			}
			defer s.Close()
			switch kind {
			case "mode":
				if e = s.Save([]byte("{}")); e != nil {
					t.Fatal(e)
				}
				testutil.Public(t, path)
			case "symlink":
				target := filepath.Join(filepath.Dir(path), "target")
				if e = os.WriteFile(target, []byte(`{}`), 0600); e != nil {
					t.Fatal(e)
				}
				testutil.Link(t, target, path)
			case "corrupt":
				// Corrupt an existing store file in place so Windows keeps its
				// explicit owner and ACL, even under an elevated runner account.
				if e = s.Save([]byte("{}")); e != nil {
					t.Fatal(e)
				}
				if e = os.WriteFile(path, []byte(`private-fixture-not-json`), 0600); e != nil {
					t.Fatal(e)
				}
			}
			_, e = s.Load()
			if e == nil || strings.Contains(e.Error(), "private-fixture") {
				t.Fatal("unsafe state accepted", e)
			}
			if e = s.Save([]byte(`{}`)); e == nil {
				t.Fatal("unsafe state overwritten")
			}
			if kind == "corrupt" {
				if e = s.Clear(); e != nil {
					t.Fatal("explicit corrupt-state clear failed", e)
				}
			}
		})
	}
}
func TestStateRejectsSymlinkDirectory(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "real")
	os.Mkdir(target, 0700)
	link := filepath.Join(dir, "link")
	testutil.Link(t, target, link)
	if s, e := Open(filepath.Join(link, "state"), Binding{}); e == nil {
		s.Close()
		t.Fatal("symlink directory accepted")
	}
}

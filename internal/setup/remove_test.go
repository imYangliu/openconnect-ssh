package setup

import (
	"bytes"
	"github.com/imyangliu/openconnect-ssh/internal/config"
	"os"
	"path/filepath"
	"testing"
)

func TestRemoveProfileKeepsOtherProfilesAndProtectsReferences(t *testing.T) {
	path := filepath.Join(workspace(t), "profiles.yaml")
	body := []byte("# preserve\nprofiles:\n  one: {protocol: atrust, server: https://one.invalid}\n  two: {protocol: anyconnect, server: https://two.invalid}\nlisteners:\n  proxy: {via: one, listen: '127.0.0.1:0'}\n")
	for _, ref := range []string{"default_profile: one\n", "policies:\n  shared:\n    rules: [{via: one, domain: internal.test}]\n"} {
		referenced := append(bytes.Clone(body), ref...)
		if e := os.WriteFile(path, referenced, 0600); e != nil {
			t.Fatal(e)
		}
		if e := RemoveProfile(t.Context(), path, "one"); e == nil {
			t.Fatal("removed referenced profile")
		}
		if b, _ := os.ReadFile(path); !bytes.Equal(b, referenced) {
			t.Fatal("modified original on failure")
		}
	}
	if e := os.WriteFile(path, body, 0600); e != nil {
		t.Fatal(e)
	}
	if e := RemoveProfile(t.Context(), path, "one"); e != nil {
		t.Fatal(e)
	}
	cfg, e := config.Load(path)
	if e != nil || len(cfg.Profiles) != 1 || cfg.Profiles["two"].Protocol != "anyconnect" || len(cfg.Listeners) != 0 {
		t.Fatal(cfg, e)
	}
	if b, _ := os.ReadFile(path); !bytes.Contains(b, []byte("# preserve")) {
		t.Fatal("comment lost")
	}
}

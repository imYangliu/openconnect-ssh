package setup

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestWindowsSSHConfigKeepsUserEdits(t *testing.T) {
	home := filepath.Join(t.TempDir(), "测试 user")
	dir := filepath.Join(home, ".ssh")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "config")
	old := []byte("# local settings\r\nHost=Personal\r\n  HostName existing.test\r\n")
	if err := os.WriteFile(path, old, 0600); err != nil {
		t.Fatal(err)
	}
	write := func(alias string) error {
		return WriteSSH(home, filepath.Join(home, "Tunless tools", "tunless.exe"), filepath.Join(home, "VPN 100%", "config.yaml"), "campus", alias, "fixture.invalid", "student", "22")
	}
	for _, alias := range []string{"personal", "CON", "NUL", "invalid alias"} {
		if err := write(alias); err == nil {
			t.Fatalf("accepted reserved or duplicate alias %q", alias)
		}
	}
	if b, e := os.ReadFile(path); e != nil || !bytes.Equal(b, old) {
		t.Fatal("failed operation changed user config")
	}
	for _, alias := range []string{"research", "lab"} {
		if err := write(alias); err != nil {
			t.Fatal(err)
		}
	}
	data, e := os.ReadFile(path)
	if e != nil || !bytes.HasSuffix(data, old) || bytes.Count(data, []byte("Include ")) != 1 || !bytes.Contains(data, []byte(".config\"\r\n")) {
		t.Fatalf("SSH config changed unexpectedly: %s", data)
	}
	managed, e := os.ReadFile(filepath.Join(dir, "tunless.d", "lab.config"))
	if e != nil || !bytes.Contains(managed, []byte("100%%/config.yaml\"")) || !bytes.Contains(managed, []byte("/Tunless tools/tunless.exe\"")) {
		t.Fatalf("invalid ProxyCommand quoting: %s", managed)
	}
}

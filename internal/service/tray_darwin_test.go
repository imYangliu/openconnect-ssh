package service

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMenuLoginAgentIsOptInAndOwned(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	exe := filepath.Join(home, "Tunless & test.app", "Contents", "MacOS", "tunless-tray")
	cfg := filepath.Join(home, "config.yaml")
	file, doc, err := trayDefinition(exe, cfg)
	if err != nil || !strings.Contains(string(doc), "&amp;") || !strings.HasPrefix(file, home+"/") {
		t.Fatal(err)
	}
	if err = SetTrayStartup(t.Context(), exe, cfg, true); err != nil {
		t.Fatal(err)
	}
	if ok, e := TrayInstalled(t.Context(), exe, cfg); e != nil || !ok {
		t.Fatal(ok, e)
	}
	if err = SetTrayStartup(t.Context(), exe, cfg, false); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(file, []byte("user-owned"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = SetTrayStartup(t.Context(), exe, cfg, false); err == nil {
		t.Fatal("deleted other registration")
	}
}

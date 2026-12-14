// Package testutil supplies isolated homes and filesystem fixtures for Tunless tests.
package testutil

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// TempRoot keeps Unix domain socket paths short on macOS.
func TempRoot() string {
	if runtime.GOOS == "windows" {
		return ""
	}
	return "/tmp"
}

func Home(t *testing.T, home string) {
	t.Helper()
	t.Setenv("HOME", home)
	if runtime.GOOS == "windows" {
		t.Setenv("USERPROFILE", home)
		t.Setenv("LOCALAPPDATA", filepath.Join(home, "AppData", "Local"))
	}
}

func Link(t *testing.T, old, new string) {
	t.Helper()
	if err := os.Symlink(old, new); err != nil {
		if runtime.GOOS != "windows" {
			t.Fatal(err)
		}
		// File hard links are available without developer mode on NTFS.
		if info, e := os.Stat(old); e == nil && !info.IsDir() {
			if e = os.Link(old, new); e != nil {
				t.Fatal(e)
			}
			return
		}
		t.Skipf("creating a directory symlink requires Windows developer mode: %v", err)
	}
}

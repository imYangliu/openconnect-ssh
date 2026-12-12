//go:build !windows

package testutil

import (
	"os"
	"testing"
)

func Public(t *testing.T, path string) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(path, info.Mode().Perm()|0044); err != nil {
		t.Fatal(err)
	}
}

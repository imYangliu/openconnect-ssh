package journal

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBoundedLogRotationAndFollow(t *testing.T) {
	log, err := New(filepath.Join(t.TempDir(), "run", "tunless.sock"))
	if err != nil {
		t.Fatal(err)
	}
	log.Limit = 150
	var c Cursor
	for i := 0; i < 30; i++ {
		if err := log.Record(fmt.Sprintf("name-%d\ncontrol", i), "ready", ""); err != nil {
			t.Fatal(err)
		}
		line, e := c.Read(log.Path, 1)
		if e != nil || !strings.Contains(line, fmt.Sprintf("name-%d", i)) || strings.Count(line, "\n") != 1 {
			t.Fatal(line, e)
		}
		if more, e := c.Read(log.Path, 0); more != "" || e != nil {
			t.Fatal("repeated", e)
		}
	}
	entries, e := os.ReadDir(filepath.Dir(log.Path))
	if e != nil || len(entries) != Backups+1 {
		t.Fatal(entries, e)
	}
	for _, entry := range entries {
		info, e := entry.Info()
		if e != nil || info.Size() > log.Limit {
			t.Fatal(info, e)
		}
	}
}

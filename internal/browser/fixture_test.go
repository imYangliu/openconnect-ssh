package browser

import (
	"os"
	"strings"
	"testing"
	"time"
)

// Use the test executable itself, so cancellation really exercises process
// cleanup on both platforms without launching a user's personal browser.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && strings.HasPrefix(os.Args[1], "--user-data-dir=") {
		time.Sleep(30 * time.Second)
		os.Exit(1)
	}
	os.Exit(m.Run())
}
func fixtureBrowser(t *testing.T) string {
	t.Helper()
	path, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return path
}

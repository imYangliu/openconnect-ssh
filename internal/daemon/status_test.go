package daemon

import (
	"encoding/json"
	"github.com/imyangliu/openconnect-ssh/internal/config"
	"github.com/imyangliu/openconnect-ssh/internal/ipc"
	"github.com/imyangliu/openconnect-ssh/internal/testutil"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func controlFixture(t *testing.T, handle func(net.Conn)) config.Config {
	t.Helper()
	dir, err := os.MkdirTemp(testutil.TempRoot(), "och-control-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	c := config.Config{Socket: filepath.Join(dir, "service.sock")}
	l, release, err := ipc.Listen(c.Socket)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		conn, err := l.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		conn.SetDeadline(time.Now().Add(5 * time.Second))
		var request Request
		if err := json.NewDecoder(conn).Decode(&request); err != nil {
			t.Error(err)
			return
		}
		handle(conn)
	}()
	t.Cleanup(func() { l.Close(); <-done; release() })
	return c
}

func TestStatusLegacyDaemon(t *testing.T) {
	for _, version := range []string{"", "older"} {
		c := controlFixture(t, func(conn net.Conn) {
			json.NewEncoder(conn).Encode(Reply{Version: version, Profiles: map[string]string{"campus": "idle"}})
		})
		r, err := Status(t.Context(), c)
		if err != nil || r.ConfigStale != nil || r.VersionMismatch != (version != "") || (r.CLIVersion != "") != r.VersionMismatch || r.Details["campus"].State != "idle" {
			t.Fatal(r, err)
		}
	}
}

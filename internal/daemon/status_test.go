package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/imyangliu/openconnect-ssh/internal/config"
	"github.com/imyangliu/openconnect-ssh/internal/ipc"
	"github.com/imyangliu/openconnect-ssh/internal/testutil"
	"io"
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

func TestStatusDeadlineClosesControlConnection(t *testing.T) {
	closed := make(chan error, 1)
	c := controlFixture(t, func(conn net.Conn) {
		_, err := conn.Read(make([]byte, 1))
		closed <- err
	})
	ctx, cancel := context.WithTimeout(t.Context(), 250*time.Millisecond)
	defer cancel()
	if _, err := Status(ctx, c); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	select {
	case err := <-closed:
		if err == nil {
			t.Fatal("control connection still open")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("client did not close IPC")
	}
}

func TestControlStreamSurvivesSetupCancellation(t *testing.T) {
	c := controlFixture(t, func(conn net.Conn) {
		io.WriteString(conn, "{}\nhello")
		io.Copy(conn, conn)
	})
	ctx, cancel := context.WithCancel(t.Context())
	conn, _, err := RequestControl(ctx, c, Request{Action: "connect"})
	cancel()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(2 * time.Second))
	if _, err := io.WriteString(conn, "!"); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 6)
	if _, err := io.ReadFull(conn, buf); err != nil || string(buf) != "hello!" {
		t.Fatal(string(buf), err)
	}
}

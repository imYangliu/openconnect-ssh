package vpn

import (
	"context"
	"io"
	"net"
	"testing"
	"time"

	"github.com/imyangliu/openconnect-ssh/internal/config"
)

func TestProfileTrafficSurvivesConnectionAndSessionClosure(t *testing.T) {
	m := NewManager(t.Context(), map[string]config.Profile{"one": {}, "two": {}}, func(context.Context, config.Profile) (Session, error) {
		return &testSession{dial: func(context.Context, string, string) (net.Conn, error) {
			a, b := net.Pipe()
			go func() { defer b.Close(); io.CopyN(io.Discard, b, 3); b.Write([]byte("pong")) }()
			return a, nil
		}}, nil
	})
	defer m.Close()
	for _, n := range []string{"tcp", "udp", "ping"} {
		c, err := m.DialNetwork(t.Context(), "one", n, "fixture")
		if err != nil {
			t.Fatal(err)
		}
		c.SetDeadline(time.Now().Add(time.Second))
		if m.Snapshot()["one"].Traffic.Active() != 1 {
			t.Fatal("wrong connection count")
		}
		if _, err = c.Write([]byte("abc")); err != nil {
			t.Fatal(err)
		}
		if _, err = io.ReadFull(c, make([]byte, 4)); err != nil {
			t.Fatal(err)
		}
		c.Close()
		c.Close()
	}
	if err := m.Reconnect(t.Context(), "one"); err != nil {
		t.Fatal(err)
	}
	totals := m.Snapshot()
	if totals["one"].Traffic != (Traffic{Up: 9, Down: 12}) || totals["two"].Traffic != (Traffic{}) {
		t.Fatal(totals)
	}
}

//go:build windows || darwin

package desktop

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/imyangliu/openconnect-ssh/internal/config"
	"github.com/imyangliu/openconnect-ssh/internal/daemon"
	"github.com/imyangliu/openconnect-ssh/internal/testutil"
	"github.com/imyangliu/openconnect-ssh/internal/vpn"
)

type demoSession struct{}

func (demoSession) Close() error { return nil }
func (demoSession) DialContext(context.Context, string, string) (net.Conn, error) {
	return nil, errors.New("no target in this test")
}

func TestTrayLifecycleDoesNotOwnDaemon(t *testing.T) {
	dir, err := os.MkdirTemp(testutil.TempRoot(), "och-ui-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "config.yaml")
	if err = os.WriteFile(path, []byte("profiles:\n  demo: {protocol: anyconnect, server: https://fixture.invalid}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	ready := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- daemon.Serve(ctx, cfg, func(context.Context, config.Profile) (vpn.Session, error) { return demoSession{}, nil }, func(map[string]string) { close(ready) })
	}()
	defer func() {
		cancel()
		if e := <-done; e != nil {
			t.Error(e)
		}
	}()
	select {
	case <-ready:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	ui, exit := context.WithCancel(ctx)
	defer exit()
	a := &app{ctx: ui, path: path}
	for _, op := range []struct{ cmd, state string }{{"connect", "ready"}, {"reconnect", "ready"}, {"disconnect", "disconnected"}, {"connect", "ready"}} {
		if err := a.execute(Action{op.cmd, "demo"}); err != nil {
			t.Fatal(err)
		}
		reply, e := daemon.Status(ctx, cfg)
		if e != nil || reply.Profiles["demo"] != op.state {
			t.Fatal(op, reply.Profiles, e)
		}
	}
	exit()
	r, err := daemon.Status(ctx, cfg)
	if err != nil || r.Profiles["demo"] != "ready" {
		t.Fatal("exiting the menu stopped the VPN", err)
	}
}

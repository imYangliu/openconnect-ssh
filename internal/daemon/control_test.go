package daemon

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"

	"github.com/imyangliu/openconnect-ssh/internal/config"
	"github.com/imyangliu/openconnect-ssh/internal/vpn"
)

func TestProfileCommandsAndNoFallback(t *testing.T) {
	var calls atomic.Int32
	c, _ := startDaemon(t, config.Config{}, func(context.Context, config.Profile) (vpn.Session, error) {
		calls.Add(1)
		return &testSession{}, nil
	})
	for _, op := range []string{"connect", "connect", "disconnect", "connect", "reconnect"} {
		if err := Control(t.Context(), c, op, "campus"); err != nil {
			t.Fatal(op, err)
		}
		if op == "disconnect" {
			if err := Ensure(t.Context(), c, "campus"); err == nil {
				t.Fatal("passive traffic resumed a paused profile")
			}
		}
	}
	if calls.Load() != 3 {
		t.Fatal(calls.Load())
	}
	if err := Control(t.Context(), c, "connect", "direct"); err == nil {
		t.Fatal("direct accepted")
	}
	if err := Control(t.Context(), c, "bogus", "campus"); err == nil {
		t.Fatal("invalid command accepted")
	}
	failed, _ := startDaemon(t, config.Config{}, func(context.Context, config.Profile) (vpn.Session, error) {
		return nil, errors.New("sensitive test detail")
	})
	if err := Control(t.Context(), failed, "connect", "campus"); err == nil || err.Error() == "sensitive test detail" {
		t.Fatal("unsafe failure")
	}
}

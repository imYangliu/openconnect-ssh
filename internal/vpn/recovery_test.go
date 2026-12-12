package vpn

import (
	"context"
	"errors"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/imyangliu/openconnect-ssh/internal/config"
	"github.com/mythologyli/zju-connect/client/atrust/auth"
)

var fastRecovery = recoveryPolicy{25 * time.Millisecond, 100 * time.Millisecond, 10 * time.Millisecond}

func waitFor(t *testing.T, fn func() bool) {
	t.Helper()
	end := time.Now().Add(3 * time.Second)
	for !fn() {
		if time.Now().After(end) {
			t.Fatal("state transition timed out")
		}
		time.Sleep(time.Millisecond)
	}
}

type lossSession struct {
	testSession
	lost    chan struct{}
	expired atomic.Bool
}

func (s *lossSession) Done() <-chan struct{} { return s.lost }
func (s *lossSession) Err() error {
	if s.expired.Load() {
		return auth.ErrSessionInvalid
	}
	return nil
}

func TestIdleLossRecoversBeforeNextRequest(t *testing.T) {
	var starts atomic.Int32
	lost := &lossSession{lost: make(chan struct{})}
	m := newManager(t.Context(), casProfiles(), func(context.Context, config.Profile) (Session, error) {
		if starts.Add(1) == 1 {
			return lost, nil
		}
		return &testSession{}, nil
	}, fastRecovery)
	defer m.Close()
	if err := m.Ensure(t.Context(), "campus"); err != nil {
		t.Fatal(err)
	}
	close(lost.lost)
	waitFor(t, func() bool { return starts.Load() == 2 && m.Status()["campus"] == "ready" })
	if err := m.Ensure(t.Context(), "campus"); err != nil || starts.Load() != 2 || lost.closed.Load() != 1 {
		t.Fatal(err, starts.Load(), lost.closed.Load())
	}
}

func TestRefreshExpiryRequiresExplicitLogin(t *testing.T) {
	var calls atomic.Int32
	old := &lossSession{lost: make(chan struct{})}
	m := newManager(t.Context(), casProfiles(), func(ctx context.Context, _ config.Profile) (Session, error) {
		if calls.Add(1) == 1 {
			return old, nil
		}
		if ctx.Value(casLoginKey{}) == nil {
			t.Error("retried expired authentication")
		}
		return &testSession{}, nil
	}, fastRecovery)
	defer m.Close()
	if err := m.Connect(t.Context(), "campus"); err != nil {
		t.Fatal(err)
	}
	old.expired.Store(true)
	waitFor(t, func() bool { return old.closed.Load() == 1 })
	m.NetworkChanged(false)
	m.NetworkChanged(true)
	if err := m.Ensure(t.Context(), "campus"); !errors.Is(err, ErrLoginRequired) {
		t.Fatal(err)
	}
	if m.Status()["campus"] != "login_required" || calls.Load() != 1 {
		t.Fatal(m.Status(), calls.Load())
	}
	err := m.Login(t.Context(), "campus", BootstrapOptions{Browser: func(context.Context, string) (string, error) { return "", nil }})
	if err != nil || m.Status()["campus"] != "ready" {
		t.Fatal(err, m.Status())
	}
}

func TestTransientRecoveryAndPauseBarrier(t *testing.T) {
	var calls atomic.Int32
	m := newManager(t.Context(), casProfiles(), func(context.Context, config.Profile) (Session, error) {
		if calls.Add(1) < 3 {
			return nil, &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("fixture offline")}
		}
		return &testSession{}, nil
	}, fastRecovery)
	defer m.Close()
	if err := m.Connect(t.Context(), "campus"); err == nil {
		t.Fatal("offline gateway accepted")
	}
	waitFor(t, func() bool { return m.Status()["campus"] == "ready" })
	if err := m.Disconnect(t.Context(), "campus"); err != nil {
		t.Fatal(err)
	}
	m.NetworkChanged(false)
	m.NetworkChanged(true)
	if err := m.Ensure(t.Context(), "campus"); !errors.Is(err, ErrDisconnected) {
		t.Fatal(err)
	}
	time.Sleep(120 * time.Millisecond)
	if calls.Load() != 3 {
		t.Fatal("background work bypassed pause")
	}
	if err := m.Connect(t.Context(), "campus"); err != nil {
		t.Fatal(err)
	}
	if err := m.Reconnect(t.Context(), "campus"); err != nil || calls.Load() != 5 {
		t.Fatal(err, calls.Load())
	}
}

func TestOfflineAndWakeOnlyRecoverWantedProfiles(t *testing.T) {
	profiles := map[string]config.Profile{"campus": {AuthStateFile: "fixture"}, "idle": {}}
	var calls atomic.Int32
	m := newManager(t.Context(), profiles, func(context.Context, config.Profile) (Session, error) { calls.Add(1); return &testSession{}, nil }, fastRecovery)
	defer m.Close()
	m.NetworkChanged(false)
	if err := m.Connect(t.Context(), "campus"); !errors.Is(err, ErrOffline) || calls.Load() != 0 {
		t.Fatal(err, calls.Load())
	}
	m.NetworkChanged(true)
	waitFor(t, func() bool { return m.Status()["campus"] == "ready" })
	if m.Status()["idle"] != "idle" || calls.Load() != 1 {
		t.Fatal(m.Status())
	}
	m.NetworkChanged(true)
	waitFor(t, func() bool { return m.Status()["campus"] == "ready" && calls.Load() == 2 })
}

func TestLateSessionCannotSurviveDisconnect(t *testing.T) {
	started := make(chan struct{})
	old := &testSession{}
	m := newManager(t.Context(), casProfiles(), func(ctx context.Context, p config.Profile) (Session, error) {
		close(started)
		<-ctx.Done()
		return old, nil
	}, fastRecovery)
	defer m.Close()
	done := make(chan error, 1)
	go func() { done <- m.Connect(context.Background(), "campus") }()
	<-started
	if err := m.Disconnect(t.Context(), "campus"); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err == nil || old.closed.Load() != 1 || m.Status()["campus"] != "disconnected" {
		t.Fatal(err, m.Status())
	}
}

func TestConcurrentReconnectJoinsOneGeneration(t *testing.T) {
	var attempts atomic.Int32
	ready, release := make(chan struct{}), make(chan struct{})
	m := newManager(t.Context(), casProfiles(), func(context.Context, config.Profile) (Session, error) {
		if attempts.Add(1) == 2 {
			close(ready)
			<-release
		}
		return &testSession{}, nil
	}, fastRecovery)
	defer m.Close()
	if err := m.Ensure(t.Context(), "campus"); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		if err := m.Reconnect(t.Context(), "campus"); err != nil {
			t.Error(err)
		}
	}()
	<-ready
	for range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := m.Ensure(t.Context(), "campus"); err != nil {
				t.Error(err)
			}
		}()
	}
	close(release)
	wg.Wait()
	if attempts.Load() != 2 {
		t.Fatal(attempts.Load())
	}
}

func TestPauseCancelsPendingDialAndPreventsAutomaticWake(t *testing.T) {
	entered := make(chan struct{})
	m := NewManager(t.Context(), casProfiles(), func(context.Context, config.Profile) (Session, error) {
		return &testSession{dial: func(ctx context.Context, _, _ string) (net.Conn, error) {
			close(entered)
			<-ctx.Done()
			return nil, ctx.Err()
		}}, nil
	})
	defer m.Close()
	done := make(chan error, 1)
	go func() { _, err := m.Dial(t.Context(), "campus", "target:22"); done <- err }()
	<-entered
	if err := m.Disconnect(t.Context(), "campus"); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("pending dial ignored pause")
	}
	m.NetworkChanged(true)
	if m.Status()["campus"] != "disconnected" {
		t.Fatal(m.Status())
	}
}
func TestFreshLoginReplacesHealthyGeneration(t *testing.T) {
	var calls atomic.Int32
	first := &testSession{}
	m := NewManager(t.Context(), casProfiles(), func(ctx context.Context, p config.Profile) (Session, error) {
		if calls.Add(1) == 1 {
			return first, nil
		}
		options, _ := ctx.Value(bootstrapKey{}).(*BootstrapOptions)
		if options == nil || !options.Fresh {
			t.Error("renewal did not request fresh credentials")
		}
		return &testSession{}, nil
	})
	defer m.Close()
	if err := m.Connect(t.Context(), "campus"); err != nil {
		t.Fatal(err)
	}
	if err := m.Login(t.Context(), "campus", BootstrapOptions{Fresh: true, Browser: func(context.Context, string) (string, error) { return "", nil }}); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 2 || first.closed.Load() != 1 || m.Status()["campus"] != "ready" {
		t.Fatal(calls.Load(), m.Status())
	}
}

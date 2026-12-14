package vpn

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sync"
	"time"

	"github.com/imyangliu/tunless/internal/config"
)

type Session interface {
	DialContext(context.Context, string, string) (net.Conn, error)
	Close() error
}
type Factory func(context.Context, config.Profile) (Session, error)

var (
	ErrDisconnected = errors.New("VPN is paused; run tunless connect to resume")
	ErrOffline      = errors.New("network is offline; Tunless will retry when it returns")
	errStopping     = errors.New("session service is stopping")
	errSuperseded   = errors.New("VPN operation superseded by a newer command")
)

// An entry is a generation. A replacement always waits for its predecessor to
// release its store and transport. No backend operations run under Manager.mu.
type sessionEntry struct {
	ready          chan struct{}
	cancel         context.CancelFunc
	session        *trackedSession
	err            error
	state, reason  string
	since, retryAt time.Time
	attempt        int
}

type Manager struct {
	ctx             context.Context
	cancel          context.CancelFunc
	profiles        map[string]config.Profile
	factory         Factory
	traffic         map[string]*counters
	events          chan<- Event
	mu              sync.Mutex
	entries         map[string]*sessionEntry
	closed, offline bool
	policy          recoveryPolicy
}

func NewManager(ctx context.Context, profiles map[string]config.Profile, factory Factory) *Manager {
	return newManager(ctx, profiles, factory, defaultRecovery)
}
func newManager(ctx context.Context, profiles map[string]config.Profile, factory Factory, policy recoveryPolicy) *Manager {
	ctx, cancel := context.WithCancel(ctx)
	metrics := make(map[string]*counters, len(profiles))
	for name := range profiles {
		metrics[name] = &counters{}
	}
	return &Manager{traffic: metrics, ctx: ctx, cancel: cancel, profiles: profiles, factory: factory, entries: make(map[string]*sessionEntry), policy: policy}
}
func (m *Manager) Dial(ctx context.Context, via, address string) (net.Conn, error) {
	return m.DialNetwork(ctx, via, "tcp", address)
}
func (m *Manager) DialNetwork(ctx context.Context, via, network, address string) (net.Conn, error) {
	switch network {
	case "tcp", "udp", "ping", "ping4", "ping6":
	default:
		return nil, errors.New("unsupported VPN network")
	}
	if via == "direct" {
		if network != "tcp" {
			return nil, errors.New("UDP and ping require a named VPN profile")
		}
		return (&net.Dialer{}).DialContext(ctx, "tcp", address)
	}
	e, err := m.getEntry(ctx, via)
	if err != nil {
		return nil, err
	}
	conn, err := e.session.DialContext(ctx, network, address)
	if err != nil {
		// Target refusal and DNS failures must never invalidate a healthy VPN.
		if terminal := e.session.Err(); terminal != nil {
			m.invalidate(via, e, terminal)
		} else if authenticationLost(err) {
			m.invalidate(via, e, ErrLoginRequired)
		}
	}
	return conn, err
}

func (m *Manager) SessionDone(ctx context.Context, via string) (<-chan struct{}, error) {
	e, err := m.getEntry(ctx, via)
	if err != nil {
		return nil, err
	}
	return e.session.done, nil
}

func (m *Manager) valid(name string) error {
	if _, ok := m.profiles[name]; !ok || name == "direct" {
		return fmt.Errorf("unknown VPN profile %q", name)
	}
	return nil
}

func (e *sessionEntry) complete() bool {
	select {
	case <-e.ready:
		return true
	default:
		return false
	}
}

// retire may run concurrently with a caller that has just acquired the old
// session. trackedSession serializes Close against any outstanding dials.
func retire(e *sessionEntry) {
	if e == nil {
		return
	}
	if e.cancel != nil {
		e.cancel()
	}
	<-e.ready
	if e.session != nil {
		e.session.Close()
	}
}

func (m *Manager) beginLocked(base context.Context, name string, prev *sessionEntry, attempt int) *sessionEntry {
	ctx, cancel := context.WithCancel(base)
	e := &sessionEntry{ready: make(chan struct{}), cancel: cancel, state: "connecting", since: time.Now(), attempt: attempt}
	if attempt > 0 {
		e.state = "reconnecting"
	}
	m.entries[name] = e
	m.emitLocked(name, e)
	go func() {
		retire(prev)
		m.initialize(ctx, name, e)
	}()
	return e
}

func (m *Manager) initialize(ctx context.Context, name string, e *sessionEntry) {
	var s Session
	err := ctx.Err()
	attempt, interactive := ctx.Value(casLoginKey{}).(*casLoginAttempt)
	stopAttempt := func() bool { return true }
	if interactive && attempt.abort != nil {
		stopAttempt = context.AfterFunc(ctx, attempt.abort)
	}
	if err == nil {
		s, err = m.factory(ctx, m.profiles[name])
	}
	stopAttempt()
	if interactive && attempt.ctx.Err() != nil {
		err = attempt.ctx.Err()
	}
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	if err == nil && s == nil {
		err = errors.New("VPN backend returned no session")
	}
	if err != nil && s != nil {
		s.Close()
		s = nil
	}
	if interactive && err != nil {
		code, status := LoginFailureDetails(err)
		err = LoginFailure(code, status)
	}
	m.mu.Lock()
	if m.entries[name] != e || m.closed || ctx.Err() != nil {
		m.mu.Unlock()
		if s != nil {
			s.Close()
		}
		e.cancel()
		e.err = errSuperseded
		if interactive {
			e.err = context.Canceled
		}
		close(e.ready)
		return
	}
	e.since = time.Now()
	if err != nil {
		m.failureLocked(name, e, err, false, !interactive)
	} else {
		e.session = newTrackedSession(ctx, s, m.traffic[name])
		e.state = "ready"
		e.attempt = 0
	}
	close(e.ready)
	m.emitLocked(name, e)
	m.mu.Unlock()
	if err != nil {
		e.cancel()
		return
	}
	go m.watch(ctx, name, e)
}

func (m *Manager) wait(ctx context.Context, name string, e *sessionEntry) (*sessionEntry, error) {
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-m.ctx.Done():
		return nil, errStopping
	case <-e.ready:
	}
	if e.err != nil {
		return nil, fmt.Errorf("VPN %s: %w", name, e.err)
	}
	if e.session == nil {
		return nil, errSuperseded
	}
	if err := e.session.Err(); err != nil {
		m.invalidate(name, e, err)
		return nil, fmt.Errorf("VPN %s unavailable: %w", name, err)
	}
	return e, nil
}
func (m *Manager) getEntry(ctx context.Context, name string) (*sessionEntry, error) {
	entry, err := m.acquire(ctx, name, "demand")
	if err == nil || ctx.Err() != nil {
		return entry, err
	}
	// Bridge only the first, brief transport outage. Never retry a target
	// operation here: no application bytes or dial attempts have been issued.
	m.mu.Lock()
	next := m.entries[name]
	if m.closed || m.offline || next == nil || next.state != "reconnecting" || next.attempt != 0 || next.retryAt.IsZero() {
		m.mu.Unlock()
		return nil, err
	}
	delay := time.Until(next.retryAt)
	m.mu.Unlock()
	if end, ok := ctx.Deadline(); ok && time.Until(end) <= delay {
		return nil, err
	}
	timer := time.NewTimer(max(0, delay))
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-m.ctx.Done():
		return nil, errStopping
	case <-timer.C:
		return m.acquire(ctx, name, "demand")
	}
}

func (m *Manager) acquire(ctx context.Context, name, action string) (*sessionEntry, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := m.valid(name); err != nil {
		return nil, err
	}
	m.mu.Lock()
	if m.closed || m.ctx.Err() != nil {
		m.mu.Unlock()
		return nil, errStopping
	}
	e := m.entries[name]
	if m.offline {
		if action != "demand" || e == nil {
			if e == nil || e.complete() && e.session == nil {
				e = m.offlineLocked(name)
			}
		}
		m.mu.Unlock()
		if e != nil && e.complete() && (errors.Is(e.err, ErrDisconnected) || errors.Is(e.err, ErrLoginRequired)) {
			return nil, e.err
		}
		return nil, ErrOffline
	}
	switch {
	case e == nil:
		e = m.beginLocked(m.ctx, name, nil, 0)
	case !e.complete():
		// Concurrent callers share the same initialization or wait for logout.
	case action == "reconnect" || action == "connect" && e.err != nil:
		e = m.beginLocked(m.ctx, name, e, 0)
	case e.err != nil && !e.retryAt.IsZero() && !time.Now().Before(e.retryAt):
		e = m.beginLocked(m.ctx, name, e, e.attempt+1)
	}
	m.mu.Unlock()
	return m.wait(ctx, name, e)
}

func (m *Manager) Ensure(ctx context.Context, name string) error {
	_, err := m.getEntry(ctx, name)
	return err
}
func (m *Manager) Connect(ctx context.Context, name string) error {
	_, err := m.acquire(ctx, name, "connect")
	return err
}
func (m *Manager) Reconnect(ctx context.Context, name string) error {
	_, err := m.acquire(ctx, name, "reconnect")
	return err
}
func (m *Manager) Disconnect(ctx context.Context, name string) error {
	return m.stopProfile(ctx, name, false)
}
func (m *Manager) Logout(ctx context.Context, name string) error {
	return m.stopProfile(ctx, name, true)
}

func (m *Manager) stopProfile(ctx context.Context, name string, forget bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := m.valid(name); err != nil {
		return err
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return errStopping
	}
	old := m.entries[name]
	if old != nil && old.state == "disconnecting" {
		m.mu.Unlock()
		return errors.New("VPN is already disconnecting")
	}
	barrier := &sessionEntry{ready: make(chan struct{}), state: "disconnecting", since: time.Now()}
	m.entries[name] = barrier
	m.mu.Unlock()
	retire(old)
	var err error
	if forget {
		err = ClearAuthentication(m.profiles[name])
	}
	m.mu.Lock()
	barrier.since = time.Now()
	barrier.state, barrier.err = "disconnected", ErrDisconnected
	if forget {
		barrier.state, barrier.err = "logged_out", ErrLoginRequired
		if err != nil {
			barrier.err = err
			barrier.reason = "state_clear_failed"
		}
	}
	close(barrier.ready)
	m.emitLocked(name, barrier)
	m.mu.Unlock()
	return err
}

func (m *Manager) Close() {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.closed = true
	entries := make([]*sessionEntry, 0, len(m.entries))
	for _, e := range m.entries {
		entries = append(entries, e)
	}
	m.mu.Unlock()
	m.cancel()
	for _, e := range entries {
		retire(e)
	}
}

func (m *Manager) Status() map[string]string {
	details := m.Snapshot()
	out := make(map[string]string, len(details))
	for name, p := range details {
		out[name] = p.State
	}
	return out
}

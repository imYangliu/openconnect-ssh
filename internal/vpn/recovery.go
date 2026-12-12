package vpn

import (
	"context"
	"errors"
	"io"
	"net"
	"time"

	"github.com/mythologyli/zju-connect/client/atrust/auth"
	oc "github.com/sagernet/sing-openconnect"
)

type recoveryPolicy struct{ first, limit, health time.Duration }

var defaultRecovery = recoveryPolicy{time.Second, time.Minute, 5 * time.Second}

func authenticationLost(err error) bool {
	return errors.Is(err, ErrLoginRequired) || errors.Is(err, auth.ErrSessionInvalid) || errors.Is(err, auth.ErrLoginRequired) || errors.Is(err, oc.ErrSessionRejected) || errors.Is(err, oc.ErrAuthenticationFailed)
}

// Use only stable, non-sensitive categories in status and logs. Retry
// transport errors, never rejected credentials or a new certificate.
func failureKind(err error, terminal bool) (string, bool) {
	if authenticationLost(err) {
		return "login_required", false
	}
	code, _ := LoginFailureDetails(err)
	if code == "unknown" {
		code, _ = LoginFailureDetails(classifyCASFailure(err))
	}
	switch code {
	case "network", "network_timeout", "timeout", "node", "tunnel":
		return "network", true
	case "unknown":
		if terminal || errors.Is(err, net.ErrClosed) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return "network", true
		}
	}
	return code, false
}

func (m *Manager) failureLocked(name string, e *sessionEntry, err error, terminal, automatic bool) {
	reason, retry := failureKind(err, terminal)
	e.err, e.state, e.reason = err, "failed", reason
	if reason == "login_required" {
		e.err = ErrLoginRequired
		e.state = "login_required"
		return
	}
	if !retry || !automatic {
		// A later explicit request may retry an unclassified failure. Do not
		// repeatedly submit passwords or open an interactive browser in the background.
		if reason == "unknown" || reason == "canceled" {
			e.retryAt = e.since.Add(5 * time.Second)
		}
		return
	}
	if m.offline {
		e.state = "offline"
		e.err = ErrOffline
		return
	}
	delay := m.policy.first
	for n := 0; n < e.attempt && delay < m.policy.limit; n++ {
		delay = min(delay*2, m.policy.limit)
	}
	e.retryAt = e.since.Add(delay)
	e.state = "reconnecting"
	go m.retry(name, e)
}

func (m *Manager) retry(name string, e *sessionEntry) {
	timer := time.NewTimer(max(0, time.Until(e.retryAt)))
	defer timer.Stop()
	select {
	case <-m.ctx.Done():
		return
	case <-timer.C:
	}
	select {
	case <-m.ctx.Done():
		return
	case <-e.ready:
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.entries[name] == e && !m.closed && !m.offline && m.ctx.Err() == nil {
		m.beginLocked(m.ctx, name, e, e.attempt+1)
	}
}

func (m *Manager) invalidate(name string, e *sessionEntry, cause error) {
	m.mu.Lock()
	if m.closed || m.entries[name] != e || m.ctx.Err() != nil {
		m.mu.Unlock()
		return
	}
	failed := &sessionEntry{ready: make(chan struct{}), since: time.Now()}
	m.entries[name] = failed
	m.failureLocked(name, failed, cause, true, true)
	m.emitLocked(name, failed)
	m.mu.Unlock()
	retire(e)
	close(failed.ready)
}

// watch observes the backend's own heartbeat and refresh results. It never
// generates a probe or designates an arbitrary remote host as a health oracle.
func (m *Manager) watch(ctx context.Context, name string, e *sessionEntry) {
	var done <-chan struct{}
	if h, ok := e.session.Session.(interface{ Done() <-chan struct{} }); ok {
		done = h.Done()
	}
	tick := time.NewTicker(m.policy.health)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-done:
			cause := e.session.Err()
			if cause == nil {
				cause = net.ErrClosed
			}
			m.invalidate(name, e, cause)
			return
		case <-tick.C:
			if cause := e.session.Err(); cause != nil {
				m.invalidate(name, e, cause)
				return
			}
		}
	}
}

func (m *Manager) offlineLocked(name string) *sessionEntry {
	e := &sessionEntry{ready: make(chan struct{}), state: "offline", reason: "network", err: ErrOffline, since: time.Now()}
	close(e.ready)
	m.entries[name] = e
	m.emitLocked(name, e)
	return e
}

// NetworkChanged is called after debouncing link changes or a wall clock
// gap. Never wake an idle, paused, logged-out or expired profile.
func (m *Manager) NetworkChanged(online bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || m.ctx.Err() != nil {
		return
	}
	m.offline = !online
	for name, e := range m.entries {
		if !e.complete() {
			continue
		}
		if e.state == "reconnecting" || e.state == "offline" {
			if online {
				m.beginLocked(m.ctx, name, e, 1)
			} else {
				m.offlineLocked(name)
			}
			continue
		}
		if e.state != "ready" {
			continue
		}
		if !online {
			m.emitLocked(name, &sessionEntry{state: "offline", reason: "network"})
		} else {
			e.session.clearDNS()
			p := m.profiles[name]
			// Keep live SSH streams and in-memory-only logins intact. The protocol
			// supervisor handles short interruptions, the watcher handles terminal loss.
			if e.session.idle() && (p.AuthStateFile != "" || p.CookieEnv != "" || p.PasswordEnv != "") {
				m.beginLocked(m.ctx, name, e, 1)
			} else {
				m.emitLocked(name, e)
			}
		}
	}
}

type SessionInfo struct {
	Traffic  Traffic   `json:"traffic"`
	State    string    `json:"state"`
	Protocol string    `json:"protocol"`
	Reason   string    `json:"reason,omitempty"`
	Since    time.Time `json:"since,omitzero"`
	RetryAt  time.Time `json:"retry_at,omitzero"`
	Attempt  int       `json:"attempt,omitempty"`
}

func (m *Manager) Snapshot() map[string]SessionInfo {
	m.mu.Lock()
	profiles := make(map[string]SessionInfo, len(m.profiles))
	live := make(map[string]*trackedSession)
	for name, p := range m.profiles {
		info := SessionInfo{State: "idle", Protocol: p.Protocol, Traffic: m.traffic[name].snapshot()}
		if e := m.entries[name]; e != nil {
			info.State, info.Reason, info.Since, info.RetryAt, info.Attempt = e.state, e.reason, e.since, e.retryAt, e.attempt
			if e.state == "ready" && e.complete() {
				if m.offline {
					info.State, info.Reason = "offline", "network"
				} else {
					live[name] = e.session
				}
			}
		}
		profiles[name] = info
	}
	m.mu.Unlock()
	for name, s := range live {
		info := profiles[name]
		if err := s.Err(); err != nil {
			info.State = "failed"
			info.Reason, _ = failureKind(err, true)
			if info.Reason == "login_required" {
				info.State = "login_required"
			}
		} else if !s.transportReady() {
			info.State, info.Reason = "reconnecting", "network"
		}
		profiles[name] = info
	}
	return profiles
}

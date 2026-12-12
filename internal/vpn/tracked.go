package vpn

import (
	"context"
	"errors"
	"net"
	"sync"
)

type trackedSession struct {
	Session
	mu          sync.Mutex
	closed      bool
	done        chan struct{}
	life        context.Context
	dialing     int
	traffic     *counters
	connections map[*trackedConn]struct{}
}
type trackedConn struct {
	net.Conn
	owner   *trackedSession
	network string
	once    sync.Once
}

func newTrackedSession(life context.Context, s Session, traffic *counters) *trackedSession {
	tracked := &trackedSession{Session: s, life: life, traffic: traffic, connections: make(map[*trackedConn]struct{}), done: make(chan struct{})}
	return tracked
}
func (s *trackedSession) DialContext(ctx context.Context, n, a string) (net.Conn, error) {
	s.mu.Lock()
	if s.closed || s.life.Err() != nil {
		s.mu.Unlock()
		return nil, net.ErrClosed
	}
	s.dialing++
	s.mu.Unlock()
	dialCtx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(s.life, cancel)
	c, err := s.Session.DialContext(dialCtx, n, a)
	stop()
	cancel()
	s.mu.Lock()
	s.dialing--
	if s.closed || s.life.Err() != nil || err != nil || c == nil || ctx.Err() != nil {
		s.mu.Unlock()
		if c != nil {
			c.Close()
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err != nil {
			return nil, err
		}
		return nil, net.ErrClosed
	}
	defer s.mu.Unlock()
	wrapped := &trackedConn{Conn: c, owner: s, network: n}
	s.connections[wrapped] = struct{}{}
	s.traffic.active(n).Add(1)
	return wrapped, nil
}
func (c *trackedConn) Close() error {
	var e error
	c.once.Do(func() {
		c.owner.mu.Lock()
		delete(c.owner.connections, c)
		c.owner.traffic.active(c.network).Add(-1)
		c.owner.mu.Unlock()
		e = c.Conn.Close()
	})
	return e
}
func (c *trackedConn) CloseWrite() error {
	if x, ok := c.Conn.(interface{ CloseWrite() error }); ok {
		return x.CloseWrite()
	}
	return errors.New("connection does not support half-close")
}
func (s *trackedSession) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	close(s.done)
	conns := make([]*trackedConn, 0, len(s.connections))
	for c := range s.connections {
		conns = append(conns, c)
	}
	s.mu.Unlock()
	for _, c := range conns {
		c.Close()
	}
	return s.Session.Close()
}
func (s *trackedSession) Err() error {
	s.mu.Lock()
	closed := s.closed
	s.mu.Unlock()
	if closed {
		return net.ErrClosed
	}
	if x, ok := s.Session.(interface{ Err() error }); ok {
		return x.Err()
	}
	return nil
}

func (s *trackedSession) idle() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.dialing == 0 && len(s.connections) == 0
}
func (s *trackedSession) underlying() Session {
	if store, ok := s.Session.(*storedSession); ok {
		return store.Session
	}
	return s.Session
}
func (s *trackedSession) clearDNS() {
	switch v := s.underlying().(type) {
	case *packetSession:
		v.dns.clear()
	case *aTrustSession:
		v.packets.dns.clear()
	}
}
func (s *trackedSession) transportReady() bool {
	switch v := s.underlying().(type) {
	case *packetSession:
		return v.ready == nil || v.ready()
	case *aTrustSession:
		return !v.client.Reconnecting()
	}
	return true
}

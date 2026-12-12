package vpn

import (
	"context"
	"errors"
	"net/netip"
	"slices"
	"sync"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

const (
	maxDNSCache   = 256
	maxDNSFlights = 128
	maxDNSTTL     = 5 * time.Minute
)

type dnsKey struct {
	name string
	kind dnsmessage.Type
}
type dnsValue struct {
	ips     []netip.Addr
	expires time.Time
}
type dnsFlight struct {
	ready   chan struct{}
	cancel  context.CancelFunc
	waiters int
	value   dnsValue
	err     error
}

// Each packet session owns one resolver. Never share a split-horizon answer
// between VPNs, or let the first caller's deadline govern other waiters.
type dnsCache struct {
	mu      sync.Mutex
	entries map[dnsKey]dnsValue
	flights map[dnsKey]*dnsFlight
}

func (c *dnsCache) clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, f := range c.flights {
		f.cancel()
	}
	c.entries = nil
	c.flights = nil
}

func (c *dnsCache) resolve(ctx, life context.Context, key dnsKey, lookup func(context.Context) (dnsValue, error)) ([]netip.Addr, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := life.Err(); err != nil {
		return nil, err
	}
	c.mu.Lock()
	if v, ok := c.entries[key]; ok && time.Now().Before(v.expires) {
		c.mu.Unlock()
		return slices.Clone(v.ips), nil
	}
	f := c.flights[key]
	if f == nil {
		if len(c.flights) >= maxDNSFlights {
			c.mu.Unlock()
			return nil, errors.New("too many distinct VPN DNS queries")
		}
		if c.flights == nil {
			c.flights = make(map[dnsKey]*dnsFlight)
		}
		shared, cancel := context.WithTimeout(life, 15*time.Second)
		f = &dnsFlight{ready: make(chan struct{}), cancel: cancel}
		c.flights[key] = f
		go c.run(shared, key, f, lookup)
	}
	f.waiters++
	c.mu.Unlock()
	select {
	case <-ctx.Done():
		c.mu.Lock()
		f.waiters--
		if f.waiters == 0 && c.flights[key] == f {
			delete(c.flights, key)
			f.cancel()
		}
		c.mu.Unlock()
		return nil, ctx.Err()
	case <-f.ready:
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		return slices.Clone(f.value.ips), f.err
	}
}

func (c *dnsCache) run(ctx context.Context, key dnsKey, f *dnsFlight, lookup func(context.Context) (dnsValue, error)) {
	defer f.cancel()
	value, err := lookup(ctx)
	c.mu.Lock()
	defer c.mu.Unlock()
	if ctx.Err() != nil {
		value, err = dnsValue{}, ctx.Err()
	}
	f.value, f.err = value, err
	if c.flights[key] == f {
		delete(c.flights, key)
		if err == nil && len(value.ips) > 0 && time.Now().Before(value.expires) {
			if c.entries == nil {
				c.entries = make(map[dnsKey]dnsValue)
			}
			if len(c.entries) >= maxDNSCache {
				var victim dnsKey
				var first time.Time
				for k, v := range c.entries {
					if first.IsZero() || v.expires.Before(first) {
						victim, first = k, v.expires
					}
				}
				delete(c.entries, victim)
			}
			c.entries[key] = value
		}
	}
	close(f.ready)
}

func (s *packetSession) record(ctx context.Context, name dnsmessage.Name, kind dnsmessage.Type) ([]netip.Addr, error) {
	return s.dns.resolve(ctx, s.life, dnsKey{name.String(), kind}, func(shared context.Context) (dnsValue, error) {
		expiry := time.Now().Add(maxDNSTTL)
		ips, err := s.lookupDNSRecord(shared, name, kind, 0, &expiry)
		return dnsValue{ips, expiry}, err
	})
}

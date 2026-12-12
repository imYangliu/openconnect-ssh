package vpn

import (
	"context"
	"errors"
	"net/netip"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

func TestSharedDNSIndependentCancellationAndExpiry(t *testing.T) {
	var cache dnsCache
	key := dnsKey{"campus.test.", dnsmessage.TypeA}
	addr := netip.MustParseAddr("192.0.2.19")
	gate := make(chan struct{})
	var calls atomic.Int32
	query := func(ctx context.Context) (dnsValue, error) {
		calls.Add(1)
		select {
		case <-gate:
		case <-ctx.Done():
			return dnsValue{}, ctx.Err()
		}
		return dnsValue{[]netip.Addr{addr}, time.Now().Add(time.Hour)}, nil
	}
	first, cancel := context.WithCancel(t.Context())
	defer cancel()
	failed := make(chan error, 1)
	go func() { _, err := cache.resolve(first, t.Context(), key, query); failed <- err }()
	replies := make(chan []netip.Addr, 20)
	for range 20 {
		go func() {
			ips, err := cache.resolve(t.Context(), t.Context(), key, query)
			if err != nil {
				t.Error(err)
			}
			replies <- ips
		}()
	}
	waitFor(t, func() bool {
		cache.mu.Lock()
		defer cache.mu.Unlock()
		f := cache.flights[key]
		return f != nil && f.waiters == 21
	})
	cancel()
	if !errors.Is(<-failed, context.Canceled) {
		t.Fatal("first cancellation lost")
	}
	close(gate)
	for range 20 {
		ips := <-replies
		if len(ips) != 1 || ips[0] != addr {
			t.Fatal(ips)
		}
		ips[0] = netip.Addr{}
	}
	ips, err := cache.resolve(t.Context(), t.Context(), key, query)
	if err != nil || len(ips) != 1 || ips[0] != addr || calls.Load() != 1 {
		t.Fatal(ips, err, calls.Load())
	}
	cache.entries[key] = dnsValue{ips, time.Now().Add(-time.Second)}
	cache.resolve(t.Context(), t.Context(), key, query)
	cache.clear()
	cache.resolve(t.Context(), t.Context(), key, query)
	if calls.Load() != 3 {
		t.Fatal("stale DNS entry was reused")
	}
}
func TestDNSNoNegativeOrZeroTTLCache(t *testing.T) {
	var c dnsCache
	var calls int
	for range 4 {
		c.resolve(t.Context(), t.Context(), dnsKey{"test.", dnsmessage.TypeA}, func(context.Context) (dnsValue, error) {
			calls++
			if calls == 1 {
				return dnsValue{}, errors.New("unavailable")
			}
			return dnsValue{[]netip.Addr{netip.MustParseAddr("192.0.2.1")}, time.Now()}, nil
		})
	}
	if calls != 4 {
		t.Fatal(calls)
	}
}

func TestDualStackSlowAAAAAndAliasTTL(t *testing.T) {
	a, b := packetTestPair(t, false, true)
	s := &packetSession{stack: a.stack, life: a.life, addresses: []netip.Addr{a.addresses[0], netip.MustParseAddr("fd99::1")}, dnsServers: a.dnsServers}
	dns, err := b.stack.ListenUDPAddrPort(netip.AddrPortFrom(b.addresses[0], 53))
	if err != nil {
		t.Fatal(err)
	}
	defer dns.Close()
	var aCount, aaaaCount atomic.Int32
	go func() {
		buf := make([]byte, 1500)
		for {
			n, peer, e := dns.ReadFrom(buf)
			if e != nil {
				return
			}
			var req dnsmessage.Message
			if req.Unpack(buf[:n]) != nil || len(req.Questions) != 1 {
				continue
			}
			q := req.Questions[0]
			if q.Type == dnsmessage.TypeAAAA {
				aaaaCount.Add(1)
				continue
			}
			aCount.Add(1)
			alias := dnsmessage.MustNewName("target.test.")
			resp := dnsmessage.Message{Header: dnsmessage.Header{ID: req.ID, Response: true}, Questions: req.Questions, Answers: []dnsmessage.Resource{
				{Header: dnsmessage.ResourceHeader{Name: q.Name, Type: dnsmessage.TypeCNAME, Class: q.Class, TTL: 2}, Body: &dnsmessage.CNAMEResource{CNAME: alias}},
				{Header: dnsmessage.ResourceHeader{Name: alias, Type: dnsmessage.TypeA, Class: q.Class, TTL: 60}, Body: &dnsmessage.AResource{A: b.addresses[0].As4()}},
			}}
			wire, _ := resp.Pack()
			dns.WriteTo(wire, peer)
		}
	}()
	ctx, cancel := context.WithTimeout(t.Context(), 700*time.Millisecond)
	defer cancel()
	ips, e := s.lookupPacketHost(ctx, "Fixture.Test.", nil)
	if e != nil || len(ips) != 1 || ips[0] != b.addresses[0] {
		t.Fatal(ips, e)
	}
	_, e = s.lookupHost(ctx, "fixture.test", nil, "ping4")
	if e != nil || aCount.Load() != 1 || aaaaCount.Load() != 1 {
		t.Fatal(e, aCount.Load(), aaaaCount.Load())
	}
	s.dns.mu.Lock()
	ttl := time.Until(s.dns.entries[dnsKey{"fixture.test.", dnsmessage.TypeA}].expires)
	s.dns.mu.Unlock()
	if ttl <= 0 || ttl > 2*time.Second {
		t.Fatal("wrong alias chain lifetime", ttl)
	}
}

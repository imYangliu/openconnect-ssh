package vpn

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"github.com/imyangliu/openconnect-ssh/internal/dialplan"
)

func (s *packetSession) dialTCP(ctx context.Context, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	if _, err := netip.ParseAddr(host); err == nil {
		return s.stack.DialContext(ctx, "tcp", address)
	}
	lookup, cancel := context.WithCancel(ctx)
	defer cancel()
	results, n, err := s.queryFamilies(lookup, host, "tcp")
	if err != nil {
		return nil, fmt.Errorf("VPN DNS lookup failed: %w", err)
	}
	var lastDial error
	for ; n > 0; n-- {
		var r dnsResult
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case r = <-results:
		}
		if r.err != nil {
			err = r.err
			continue
		}
		// Start with the first family to respond, keeping the second lookup
		// alive for failover even when it is slower than the first one.
		dialCtx := ctx
		stop := func() {}
		if n > 1 {
			budget := 3 * time.Second
			if deadline, ok := ctx.Deadline(); ok {
				budget = min(budget, time.Until(deadline)/2)
			}
			dialCtx, stop = context.WithTimeout(ctx, budget)
		}
		conn, e := dialplan.Try(dialCtx, r.ips, func(attempt context.Context, ip netip.Addr) (net.Conn, error) {
			return s.stack.DialContext(attempt, "tcp", net.JoinHostPort(ip.Unmap().String(), port))
		}, nil)
		stop()
		if e == nil {
			return conn, nil
		}
		lastDial = e
	}
	if lastDial != nil {
		return nil, lastDial
	}
	return nil, fmt.Errorf("VPN DNS lookup failed: %w", err)
}

var (
	ErrResourceDenied = errors.New("VPN target is not permitted")
	ErrAddressFamily  = errors.New("VPN does not support the target address family")
)

func (s *packetSession) lookupPacketHost(ctx context.Context, host string, hosts map[string][]net.IP) ([]netip.Addr, error) {
	return s.lookupHost(ctx, host, hosts, "")
}
func (s *packetSession) lookupHost(ctx context.Context, host string, hosts map[string][]net.IP, network string) ([]netip.Addr, error) {
	if ip, err := netip.ParseAddr(host); err == nil {
		return []netip.Addr{ip.Unmap()}, nil
	}
	canonical := strings.ToLower(strings.TrimSuffix(host, "."))
	var addresses []netip.Addr
	if mapped := hosts[canonical]; len(mapped) > 0 {
		for _, ip := range mapped {
			if addr, ok := netip.AddrFromSlice(ip); ok {
				addresses = append(addresses, addr.Unmap())
			}
		}
	} else {
		resolved, err := s.lookupTunnelDNS(ctx, canonical, network)
		if err != nil {
			return nil, fmt.Errorf("VPN DNS lookup failed: %w", err)
		}
		for _, ip := range resolved {
			addresses = append(addresses, ip.Unmap())
		}
	}
	if len(addresses) == 0 {
		return nil, errors.New("VPN DNS returned no addresses")
	}
	return addresses, nil
}

func (s *packetSession) dialPacket(ctx context.Context, network, address string, hosts map[string][]net.IP, check func(netip.Addr, string, int) error) (net.Conn, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := s.Err(); err != nil {
		return nil, err
	}
	host, port, protocol := address, -1, "icmp"
	switch network {
	case "udp":
		var portText string
		var err error
		host, portText, err = net.SplitHostPort(address)
		if err != nil {
			return nil, err
		}
		port, err = strconv.Atoi(portText)
		if err != nil || port < 1 || port > 65535 {
			return nil, errors.New("invalid UDP target port")
		}
		protocol = "udp"
	case "ping", "ping4", "ping6":
	default:
		return nil, errors.New("unsupported VPN packet network")
	}
	addresses, err := s.lookupHost(ctx, host, hosts, network)
	if err != nil {
		return nil, err
	}
	lastError := ErrAddressFamily
	for _, remote := range addresses {
		if remote.Zone() != "" || remote.IsUnspecified() || remote.IsMulticast() {
			continue
		}
		if network == "ping4" && !remote.Is4() || network == "ping6" && !remote.Is6() {
			continue
		}
		var local netip.Addr
		for _, candidate := range s.addresses {
			candidate = candidate.Unmap()
			if candidate.Is4() == remote.Is4() {
				local = candidate
				break
			}
		}
		if !local.IsValid() {
			continue
		}
		if check != nil {
			if err := check(remote, protocol, port); err != nil {
				lastError = err
				continue
			}
		}
		if protocol == "udp" {
			return s.stack.DialContext(ctx, "udp", net.JoinHostPort(remote.String(), strconv.Itoa(port)))
		}
		return s.newEchoConn(local, remote)
	}
	return nil, lastError
}

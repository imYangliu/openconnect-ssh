package daemon

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"sort"
	"strings"
	"time"
)

// Poll local interface addresses only. No request to an Internet host is
// needed, and a missing interface enumeration is not treated as a link loss.
func linkSignature() (string, error) {
	links, err := net.Interfaces()
	if err != nil {
		return "", err
	}
	var signature []string
	for _, link := range links {
		if link.Flags&net.FlagUp == 0 || link.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := link.Addrs()
		if err != nil {
			return "", err
		}
		for _, a := range addrs {
			p, err := netip.ParsePrefix(a.String())
			if err != nil || !p.Addr().IsGlobalUnicast() {
				continue
			}
			// Ignore rotations of IPv6 privacy addresses on the same subnet.
			if p.Addr().Is6() && p.Bits() >= 64 {
				p = netip.PrefixFrom(p.Addr(), 64).Masked()
			}
			signature = append(signature, fmt.Sprintf("%d/%s", link.Index, p))
		}
	}
	sort.Strings(signature)
	return strings.Join(signature, ";"), nil
}

type linkDetector struct {
	lastWall             int64
	current, pending     string
	initialized, confirm bool
}

func (d *linkDetector) observe(now time.Time, signature string) (changed, online bool) {
	// Wall time includes system sleep even where the monotonic clock stops.
	wall := now.UnixNano()
	wake := d.initialized && wall-d.lastWall > int64(25*time.Second)
	d.lastWall = wall
	online = signature != ""
	if !d.initialized || wake {
		d.initialized = true
		d.current = signature
		d.confirm = false
		return wake || !online, online
	}
	if signature == d.current {
		d.confirm = false
		return false, online
	}
	if !d.confirm || d.pending != signature {
		d.pending = signature
		d.confirm = true
		return false, online
	}
	d.current = signature
	d.confirm = false
	return true, online
}
func watchNetwork(ctx context.Context, changed func(bool)) {
	var d linkDetector
	tick := time.NewTicker(3 * time.Second)
	defer tick.Stop()
	for {
		if sig, err := linkSignature(); err == nil {
			if event, online := d.observe(time.Now(), sig); event {
				changed(online)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

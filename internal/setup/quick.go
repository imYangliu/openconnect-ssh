package setup

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"github.com/imyangliu/openconnect-ssh/internal/config"
	"github.com/imyangliu/openconnect-ssh/internal/discovery"
	"golang.org/x/net/publicsuffix"
)

// Work from the registrable domain, not the first label ("vpn", "ssl", ...).
// Names are just local identifiers. Never infer the authentication domain.
func suggestedName(server string) string {
	u, err := url.Parse(server)
	if err != nil {
		return "campus"
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if net.ParseIP(host) != nil {
		return "campus"
	}
	domain, err := publicsuffix.EffectiveTLDPlusOne(host)
	if err != nil {
		return "campus"
	}
	name, _, _ := strings.Cut(domain, ".")
	if name == "direct" || !validName.MatchString(name) {
		return "campus"
	}
	return name
}

func freeName(c config.Config, base string) string {
	for i := 1; ; i++ {
		candidate := base
		if i > 1 {
			suffix := "-" + strconv.Itoa(i)
			candidate = base[:min(len(base), 64-len(suffix))] + suffix
		}
		_, profile := c.Profiles[candidate]
		_, listener := c.Listeners[candidate]
		if !profile && !listener {
			return candidate
		}
	}
}

// Quick setup is additive. Repeating a known gateway must not silently change
// its profile identity, its certificate pins, or an existing listener.
func (r *Runner) quickDefaults(o *Options, c config.Config) (bool, error) {
	server, err := discovery.NormalizeServer(o.Server)
	if err != nil {
		return false, err
	}
	o.Server = server
	if o.Name == "" {
		var matches []string
		for name, p := range c.Profiles {
			if normalized, err := discovery.NormalizeServer(p.Server); err == nil && normalized == server {
				matches = append(matches, name)
			}
		}
		switch len(matches) {
		case 0:
			o.Name = freeName(c, suggestedName(server))
		case 1:
			o.Name = matches[0]
		default:
			return false, errors.New("multiple profiles use this gateway; select one with --name")
		}
	}
	if !validName.MatchString(o.Name) || o.Name == "direct" {
		return false, errors.New("invalid VPN profile name; choose another with --name")
	}
	existing, exists := c.Profiles[o.Name]
	if !exists {
		if _, ok := c.Listeners[o.Name]; ok {
			return false, errors.New("listener name already in use; choose another --name")
		}
		return false, nil
	}
	normalized, _ := discovery.NormalizeServer(existing.Server)
	if o.AddOnly || normalized != server {
		return false, fmt.Errorf("profile %q already exists; choose another --name", o.Name)
	}
	if o.InstallService || o.Username != "" || o.AuthType != "" || o.AuthGroup != "" || o.LoginDomain != "" || o.PasswordEnv != "" || o.Protocol != "" && o.Protocol != existing.Protocol {
		return false, fmt.Errorf("profile %q already exists; use setup --server with --name to edit it explicitly", o.Name)
	}
	if o.Listen != "" {
		addr, e := normalizeListener(o.Listen, "")
		if e != nil {
			return false, e
		}
		l, ok := c.Listeners[o.Name]
		if !ok || l.Via != o.Name || l.Listen != addr {
			return false, fmt.Errorf("profile %q already exists; change the port with och config set %s.listen PORT", o.Name, o.Name)
		}
	}
	var addresses []string
	for _, l := range c.Listeners {
		if l.Via == o.Name {
			addresses = append(addresses, l.Listen)
		}
	}
	sort.Strings(addresses)
	fmt.Fprintf(r.Output, "Already configured: %s (%s)\n", o.Name, existing.Protocol)
	for _, address := range addresses {
		fmt.Fprintln(r.Output, "Mixed proxy:", address)
	}
	fmt.Fprintf(r.Output, "Configuration unchanged. Use och connect %s to connect.\n", o.Name)
	return true, nil
}

// A bare port keeps the current loopback host, including ::1.
func normalizeListener(raw, current string) (string, error) {
	if raw != "" && strings.Trim(raw, "0123456789") == "" {
		host, _, _ := net.SplitHostPort(current)
		if host == "" {
			host = "127.0.0.1"
		}
		raw = net.JoinHostPort(host, raw)
	}
	if err := validateListener(raw); err != nil {
		return "", err
	}
	host, port, _ := net.SplitHostPort(raw)
	n, _ := strconv.Atoi(port)
	return net.JoinHostPort(net.ParseIP(host).String(), strconv.Itoa(n)), nil
}

func listenerAvailable(c config.Config, id, address string) error {
	next, err := netip.ParseAddrPort(address)
	if err != nil {
		return err
	}
	for other, l := range c.Listeners {
		if other == id {
			continue
		}
		if a, e := netip.ParseAddrPort(l.Listen); e == nil && a.Port() == next.Port() && a.Addr().Unmap() == next.Addr().Unmap() {
			return fmt.Errorf("address %s already belongs to listener %q", address, other)
		}
	}
	return nil
}

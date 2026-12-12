package setup

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sort"
	"strings"

	"github.com/imyangliu/openconnect-ssh/internal/config"
	"github.com/imyangliu/openconnect-ssh/internal/service"
	"go.yaml.in/yaml/v3"
)

type ListenerUpdate struct {
	Name, Address    string
	Changed, Running bool
}

func listenerID(c config.Config, key string) (string, string, error) {
	target, ok := strings.CutSuffix(key, ".listen")
	if !ok || target == "" {
		return "", "", errors.New("expected PROFILE.listen or listeners.ID.listen")
	}
	if id, explicit := strings.CutPrefix(target, "listeners."); explicit {
		l, ok := c.Listeners[id]
		if !ok {
			return "", "", fmt.Errorf("unknown listener %q", id)
		}
		return id, l.Via, nil
	}
	if _, ok := c.Profiles[target]; !ok {
		return "", "", fmt.Errorf("unknown VPN profile %q", target)
	}
	var ids []string
	for id, l := range c.Listeners {
		if l.Via == target {
			ids = append(ids, id)
		}
	}
	switch len(ids) {
	case 0:
		if _, used := c.Listeners[target]; used {
			return "", "", errors.New("listener name is already in use by another VPN")
		}
		return target, target, nil
	case 1:
		return ids[0], target, nil
	default:
		sort.Strings(ids)
		return "", "", fmt.Errorf("profile has multiple listeners %q; specify listeners.ID.listen", ids)
	}
}

// SetListener changes the file only. A running daemon keeps its bound ports
// until an explicit restart, so updating a setting never kills a live stream.
func SetListener(ctx context.Context, path, key, value string) (ListenerUpdate, error) {
	var result ListenerUpdate
	err := editConfig(ctx, path, func(c config.Config, root *yaml.Node) (bool, error) {
		id, via, err := listenerID(c, key)
		if err != nil {
			return false, err
		}
		old, exists := c.Listeners[id]
		address, err := normalizeListener(value, old.Listen)
		if err != nil {
			return false, err
		}
		result.Name, result.Address = id, address
		if exists && address == old.Listen {
			return false, nil
		}
		if err = listenerAvailable(c, id, address); err != nil {
			return false, err
		}
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		result.Running = service.IsRunning(ctx, c)
		probe, err := net.Listen("tcp", address)
		if err != nil {
			return false, fmt.Errorf("address %s is unavailable; choose an unused loopback port", address)
		}
		probe.Close()
		var effective map[string]yaml.Node
		if err = root.Decode(&effective); err != nil {
			return false, errors.New("invalid existing YAML mapping")
		}
		listeners, err := mappingNode(root, "listeners", effective["listeners"])
		if err != nil {
			return false, err
		}
		if exists {
			var resolved map[string]yaml.Node
			if err = listeners.Decode(&resolved); err != nil {
				return false, errors.New("invalid listener mapping")
			}
			entry, err := mappingNode(listeners, id, resolved[id])
			if err != nil {
				return false, err
			}
			found := false
			for i := 0; i < len(entry.Content); i += 2 {
				if entry.Content[i].Value == "listen" {
					entry.Content[i+1].SetString(address)
					found = true
					break
				}
			}
			if !found {
				setNode(entry, "listen", address)
			}
		} else {
			setNode(listeners, id, config.Listener{Via: via, Listen: address})
		}
		result.Changed = true
		return true, nil
	})
	if err != nil {
		return ListenerUpdate{}, err
	}
	return result, nil
}

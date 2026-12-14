package setup

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/imyangliu/openconnect-ssh/internal/config"
	"github.com/imyangliu/openconnect-ssh/internal/service"
	"go.yaml.in/yaml/v3"
)

// ConfirmRemoval reuses the cancelable input handling used by setup.
func ConfirmRemoval(ctx context.Context, in io.Reader, out io.Writer, name string) (bool, error) {
	r := Runner{reader: in, Output: out, context: ctx}
	return r.confirm(fmt.Sprintf("Remove profile %q and its listeners, keeping authentication files?", name), false)
}

// RemoveProfile only edits YAML, preserving comments, independent profiles
// and auth state. Reject ambiguous inherited definitions and dangling routes.
func RemoveProfile(ctx context.Context, path, name string) error {
	return editConfig(ctx, path, func(c config.Config, root *yaml.Node) (bool, error) {
		if _, ok := c.Profiles[name]; !ok {
			return false, fmt.Errorf("unknown VPN profile %q", name)
		}
		if service.IsRunning(ctx, c) {
			return false, errors.New("stop the OCH service before changing its configuration")
		}
		if c.DefaultProfile == name {
			return false, errors.New("change or remove default_profile before removing this profile")
		}
		for key, p := range c.Policies {
			for _, rule := range p.Rules {
				if rule.Via == name {
					return false, fmt.Errorf("profile is still referenced by policy %q", key)
				}
			}
		}
		for k, endpoint := range c.SSH {
			if endpoint.Via == name {
				return false, fmt.Errorf("profile is still referenced by SSH %q", k)
			}
		}
		for k, f := range c.Forwards {
			if f.Via == name {
				return false, fmt.Errorf("profile is still referenced by forward %q", k)
			}
		}
		for i := 0; i < len(root.Content); i += 2 {
			key, mapping := root.Content[i].Value, root.Content[i+1]
			if key == "<<" {
				return false, errors.New("expand YAML merges before removing a profile")
			}
			if (key != "profiles" && key != "listeners") || mapping.Kind != yaml.MappingNode {
				continue
			}
			for j := len(mapping.Content) - 2; j >= 0; j -= 2 {
				id := mapping.Content[j].Value
				if id == "<<" {
					return false, errors.New("expand YAML merges before removing a profile")
				}
				if key == "profiles" && id == name || key == "listeners" && c.Listeners[id].Via == name {
					mapping.Content = append(mapping.Content[:j], mapping.Content[j+2:]...)
				}
			}
		}
		return true, nil
	})
}

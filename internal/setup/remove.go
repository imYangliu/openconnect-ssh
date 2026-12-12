package setup

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/imyangliu/openconnect-ssh/internal/config"
	"github.com/imyangliu/openconnect-ssh/internal/privatefs"
	"github.com/imyangliu/openconnect-ssh/internal/service"
	"go.yaml.in/yaml/v3"
)

// RemoveProfile only edits YAML, preserving comments, independent profiles
// and auth state. Reject ambiguous inherited definitions and dangling routes.
func RemoveProfile(ctx context.Context, path, name string) error {
	path, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	if info, e := os.Lstat(path); e != nil || !info.Mode().IsRegular() {
		return errors.New("configuration must be an existing regular file")
	}
	lock, err := privatefs.Lock(path + ".setup.lock")
	if err != nil {
		return err
	}
	defer lock.Close()
	before, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	c, err := config.Load(path)
	if err != nil {
		return err
	}
	if _, ok := c.Profiles[name]; !ok {
		return fmt.Errorf("unknown VPN profile %q", name)
	}
	if service.IsRunning(ctx, c) {
		return errors.New("stop the OCH service before changing its configuration")
	}
	for key, p := range c.Policies {
		for _, rule := range p.Rules {
			if rule.Via == name {
				return fmt.Errorf("profile is still referenced by policy %q", key)
			}
		}
	}
	for k, endpoint := range c.SSH {
		if endpoint.Via == name {
			return fmt.Errorf("profile is still referenced by SSH %q", k)
		}
	}
	for k, f := range c.Forwards {
		if f.Via == name {
			return fmt.Errorf("profile is still referenced by forward %q", k)
		}
	}
	var doc yaml.Node
	if yaml.Unmarshal(before, &doc) != nil || len(doc.Content) != 1 {
		return errors.New("invalid YAML configuration")
	}
	node, err := copyYAMLNode(&doc)
	if err != nil {
		return err
	}
	root := node.Content[0]
	for i := 0; i < len(root.Content); i += 2 {
		key, mapping := root.Content[i].Value, root.Content[i+1]
		if key == "<<" {
			return errors.New("expand YAML merges before removing a profile")
		}
		if (key != "profiles" && key != "listeners") || mapping.Kind != yaml.MappingNode {
			continue
		}
		for j := len(mapping.Content) - 2; j >= 0; j -= 2 {
			id := mapping.Content[j].Value
			if id == "<<" {
				return errors.New("expand YAML merges before removing a profile")
			}
			if key == "profiles" && id == name || key == "listeners" && c.Listeners[id].Via == name {
				mapping.Content = append(mapping.Content[:j], mapping.Content[j+2:]...)
			}
		}
	}
	var out bytes.Buffer
	enc := yaml.NewEncoder(&out)
	enc.SetIndent(2)
	if err = enc.Encode(node); err != nil {
		return err
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return saveConfig(path, out.Bytes(), before, true)
}

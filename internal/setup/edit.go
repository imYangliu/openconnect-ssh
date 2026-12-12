package setup

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"

	"github.com/imyangliu/openconnect-ssh/internal/config"
	"github.com/imyangliu/openconnect-ssh/internal/privatefs"
	"go.yaml.in/yaml/v3"
)

// editConfig holds the same lock as setup and rechecks the original bytes
// before committing a validated replacement. Declined and no-op edits never write.
func editConfig(ctx context.Context, path string, edit func(config.Config, *yaml.Node) (bool, error)) error {
	path, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	if info, e := os.Lstat(path); e != nil || !info.Mode().IsRegular() {
		return errors.New("configuration must be an existing regular file; run och setup first")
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
	var doc yaml.Node
	if yaml.Unmarshal(before, &doc) != nil || len(doc.Content) != 1 {
		return errors.New("invalid YAML configuration")
	}
	node, err := copyYAMLNode(&doc)
	if err != nil {
		return err
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	changed, err := edit(c, node.Content[0])
	if err != nil || !changed {
		return err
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

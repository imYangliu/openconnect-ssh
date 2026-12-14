package config

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
)

// RuntimeDigest identifies the configuration loaded by the daemon.
func (c Config) RuntimeDigest() string {
	runtime := struct {
		Socket    string
		Profiles  map[string]Profile  `json:",omitempty"`
		Policies  map[string]Policy   `json:",omitempty"`
		Listeners map[string]Listener `json:",omitempty"`
	}{c.Socket, c.Profiles, c.Policies, c.Listeners}
	// The runtime fields contain only strings, booleans, maps, slices and structs.
	// JSON sorts map keys and preserves the order of policy rules.
	data, _ := json.Marshal(runtime)
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

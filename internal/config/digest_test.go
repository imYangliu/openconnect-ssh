package config

import (
	"encoding/hex"
	"testing"
)

func TestRuntimeDigest(t *testing.T) {
	newConfig := func() Config {
		return Config{
			Socket: "/tmp/tunless.sock",
			Profiles: map[string]Profile{
				"campus": {Protocol: "anyconnect", Server: "https://vpn.example.test"},
				"lab":    {Protocol: "atrust", Server: "https://lab.example.test"},
			},
			Policies: map[string]Policy{"auto": {Rules: []Rule{
				{DomainSuffix: "example.test", Via: "campus"},
				{Domain: "lab.example.test", Via: "lab"},
			}}},
			Listeners: map[string]Listener{"mixed": {Listen: "127.0.0.1:1080", Via: "campus"}},
		}
	}
	want := newConfig().RuntimeDigest()
	if digest, err := hex.DecodeString(want); err != nil || len(digest) != 32 {
		t.Fatalf("invalid SHA-256 digest %q", want)
	}
	for _, tc := range []struct {
		name   string
		edit   func(*Config)
		change bool
	}{
		{"socket", func(c *Config) { c.Socket += ".new" }, true},
		{"profile", func(c *Config) { c.Profiles["campus"] = c.Profiles["lab"] }, true},
		{"listener", func(c *Config) { c.Listeners["mixed"] = Listener{Listen: "127.0.0.1:1081", Via: "campus"} }, true},
		{"policy rule order", func(c *Config) {
			rules := c.Policies["auto"].Rules
			rules[0], rules[1] = rules[1], rules[0]
		}, true},
		{"ssh", func(c *Config) { c.SSH = map[string]SSHProfile{"compute": {Via: "campus"}} }, false},
		{"forwards", func(c *Config) { c.Forwards = map[string]Forward{"test": {Via: "campus"}} }, false},
		{"default profile", func(c *Config) { c.DefaultProfile = "lab" }, false},
		{"map order", func(c *Config) {
			c.Profiles = map[string]Profile{"lab": c.Profiles["lab"], "campus": c.Profiles["campus"]}
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := newConfig()
			tc.edit(&c)
			if got := c.RuntimeDigest(); (got != want) != tc.change {
				t.Fatalf("got digest %s, original %s, want change %v", got, want, tc.change)
			}
		})
	}
}

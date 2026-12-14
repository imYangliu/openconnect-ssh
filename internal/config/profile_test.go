package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestResolveVPNProfile(t *testing.T) {
	single := Config{Profiles: map[string]Profile{"campus": {}}}
	multiple := Config{Profiles: map[string]Profile{"campus": {}, "lab": {}}}
	withDefault := multiple
	withDefault.DefaultProfile = "lab"
	for _, tc := range []struct {
		name               string
		config             Config
		via, want, wantErr string
	}{
		{"single", single, "", "campus", ""},
		{"default", withDefault, "", "lab", ""},
		{"explicit", withDefault, "campus", "campus", ""},
		{"empty", Config{}, "", "", "no VPN profiles are configured"},
		{"ambiguous", multiple, "", "", "pass --via NAME or set default_profile"},
		{"direct", withDefault, "direct", "", "a configured VPN profile is required"},
		{"unknown", withDefault, "missing", "", `unknown VPN profile "missing"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := tc.config.ResolveVPNProfile(tc.via)
			if got != tc.want || (err == nil) != (tc.wantErr == "") || err != nil && !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("ResolveVPNProfile(%q) = %q, %v", tc.via, got, err)
			}
		})
	}
}

func TestYAMLDefaultProfile(t *testing.T) {
	const body = "profiles:\n  campus:\n    protocol: anyconnect\n    server: https://vpn.invalid\n"
	for _, name := range []string{"campus", "direct", "missing"} {
		path := filepath.Join(t.TempDir(), "test.yaml")
		if err := os.WriteFile(path, []byte(testSocket()+"default_profile: "+name+"\n"+body), 0600); err != nil {
			t.Fatal(err)
		}
		c, err := Load(path)
		if name == "campus" {
			if err != nil || c.DefaultProfile != name {
				t.Fatalf("valid default_profile: %q, %v", c.DefaultProfile, err)
			}
		} else if err == nil || !strings.Contains(err.Error(), "default_profile:") {
			t.Fatalf("invalid default_profile %q: %v", name, err)
		}
	}
}

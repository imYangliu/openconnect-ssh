package cli

import (
	"bytes"
	"encoding/json"
	"flag"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/imyangliu/openconnect-ssh/internal/config"
	"github.com/imyangliu/openconnect-ssh/internal/testutil"
)

func TestQuickArguments(t *testing.T) {
	for _, tc := range []struct {
		args              []string
		add, quick, valid bool
		host              string
	}{
		{nil, false, false, true, ""},
		{[]string{"vpn.ecnu.edu.cn", "--name", "campus", "--listen", "10808"}, false, true, true, "vpn.ecnu.edu.cn"},
		{[]string{"--config", "test.yaml", "--skip-login", "vpn.lab.edu", "--no-start"}, false, true, true, "vpn.lab.edu"},
		{[]string{"--server", "https://vpn.example.com"}, false, false, true, "https://vpn.example.com"},
		{[]string{"--server=vpn.example.com"}, true, true, true, "vpn.example.com"},
		{[]string{"vpn.example.com"}, true, true, true, "vpn.example.com"},
		{nil, true, false, false, ""},
		{[]string{"vpn.a.edu", "--server", "vpn.a.edu"}, false, false, false, ""},
		{[]string{"vpn.a.edu", "vpn.b.edu"}, false, false, false, ""},
		{[]string{"vpn.a.edu", "--listen"}, false, false, false, ""},
		{[]string{"vpn.a.edu", "--does-not-exist"}, false, false, false, ""},
	} {
		fs := flag.NewFlagSet("setup", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		server := fs.String("server", "", "")
		for _, n := range []string{"config", "name", "listen"} {
			fs.String(n, "", "")
		}
		for _, n := range []string{"no-start", "skip-login"} {
			fs.Bool(n, false, "")
		}
		err := parseSettings(fs, tc.args)
		if err != nil {
			if tc.valid {
				t.Fatal(tc.args, err)
			}
			continue
		}
		host, quick, e := setupGateway(fs, *server, tc.add)
		if tc.valid != (e == nil) || tc.valid && (host != tc.host || quick != tc.quick) {
			t.Fatal(tc.args, host, quick, e)
		}
	}
}

func TestConfigSummaryNeverShowsSecrets(t *testing.T) {
	p := config.Profile{Protocol: "atrust", AuthType: "auth/cas", LoginDomain: "ecnu.edu.cn", Server: "https://user:secret@vpn.ecnu.edu.cn/secret?ticket=secret", AuthStateFile: "/secret/auth", TunnelCertificateFile: "/secret/file", Username: "secret", PasswordEnv: "secret", CookieEnv: "secret"}
	c := config.Config{Profiles: map[string]config.Profile{"ecnu": p}, Listeners: map[string]config.Listener{"mixed": {Listen: "127.0.0.1:10808", Via: "ecnu"}}}
	for _, mode := range []bool{true, false} {
		var out bytes.Buffer
		if err := showConfig(&out, c, "ecnu", mode); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(out.String(), "secret") || !strings.Contains(out.String(), "vpn.ecnu.edu.cn") || !strings.Contains(out.String(), "127.0.0.1:10808") {
			t.Fatal("invalid redaction or missing fields")
		}
		if mode && !json.Valid(out.Bytes()) {
			t.Fatal("expected JSON")
		}
	}
}

func TestConfigCLIEditAndRemove(t *testing.T) {
	dir, e := os.MkdirTemp(testutil.TempRoot(), "och-quick-")
	if e != nil {
		t.Fatal(e)
	}
	defer os.RemoveAll(dir)
	p := filepath.Join(dir, "config.yaml")
	content := []byte("profiles: {campus: {protocol: anyconnect, server: vpn.invalid}}\n")
	if e = os.WriteFile(p, content, 0600); e != nil {
		t.Fatal(e)
	}
	l, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	addr := l.Addr().String()
	l.Close()
	_, port, _ := net.SplitHostPort(addr)
	for _, args := range [][]string{
		{"config", "set", "campus.listen", port, "--config", p},
		{"config", "show", "--config", p, "campus", "--json"},
		{"profile", "show", "campus", "--config", p},
		{"setup", "vpn.invalid", "--config", p, "--non-interactive", "--skip-login", "--no-start"},
	} {
		if err := Run(args); err != nil {
			t.Fatal(args, err)
		}
	}
	c, err := config.Load(p)
	if err != nil || c.Listeners["campus"].Listen != addr {
		t.Fatal(err, c)
	}
	if e = Run([]string{"add", "vpn.invalid", "--config", p, "--non-interactive", "--skip-login", "--no-start"}); e == nil {
		t.Fatal("add replaced existing profile")
	}
	if err = Run([]string{"remove", "--yes", "campus", "--config", p}); err != nil {
		t.Fatal(err)
	}
	c, err = config.Load(p)
	if err != nil || len(c.Profiles) != 0 || len(c.Listeners) != 0 {
		t.Fatal(err, c)
	}
}

func TestCommandsRejectAmbiguousOrEmptyProfile(t *testing.T) {
	dir, err := os.MkdirTemp(testutil.TempRoot(), "och-select-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "c.yaml")
	const body = "profiles:\n  a: {protocol: atrust, server: https://a.invalid}\n  b: {protocol: atrust, server: https://b.invalid}\n"
	for _, def := range []string{"", "default_profile: a\n"} {
		if err := os.WriteFile(path, []byte(def+body), 0600); err != nil {
			t.Fatal(err)
		}
		for _, cmd := range []string{"login", "logout", "ping", "tcping"} {
			args := []string{cmd, "--config", path}
			want := "pass --via NAME"
			if def != "" {
				args = append(args, "--via=")
				want = "--via requires"
			}
			if err := Run(args); err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("%v: %v", args, err)
			}
		}
	}
}

func TestServiceAliases(t *testing.T) {
	for _, action := range []string{"start", "restart"} {
		if err := Run([]string{action, "extra"}); err == nil || !strings.Contains(err.Error(), "service takes no positional arguments") {
			t.Fatal(action, err)
		}
	}
}

package setup

import (
	"bytes"
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/imyangliu/openconnect-ssh/internal/config"
	"github.com/imyangliu/openconnect-ssh/internal/daemon"
	"github.com/imyangliu/openconnect-ssh/internal/discovery"
	"github.com/imyangliu/openconnect-ssh/internal/privatefs"
	"github.com/imyangliu/openconnect-ssh/internal/testutil"
	"github.com/imyangliu/openconnect-ssh/internal/vpn"
)

func TestGatewayNameAndCollision(t *testing.T) {
	for input, want := range map[string]string{
		"https://vpn.ecnu.edu.cn":             "ecnu",
		"https://VPN.Example.CO.UK:443/group": "example",
		"https://vpn.example.edu":             "example",
		"https://127.0.0.1:4443":              "campus",
		"https://[::1]":                       "campus",
		"https://localhost":                   "campus",
		"https://direct.edu":                  "campus",
	} {
		if got := suggestedName(input); got != want {
			t.Errorf("name for %q = %q, want %q", input, got, want)
		}
	}
	c := config.Config{Profiles: map[string]config.Profile{"ecnu": {}}, Listeners: map[string]config.Listener{"ecnu-2": {}}}
	if got := freeName(c, "ecnu"); got != "ecnu-3" {
		t.Fatal(got)
	}
}

func TestQuickSetupAndRepeatUseOnlyRequiredSteps(t *testing.T) {
	home := workspace(t)
	testutil.Home(t, home)
	path := filepath.Join(home, "config.yaml")
	var out bytes.Buffer
	r := fixtureRunner(home, &out)
	discoveryCalls, bootstrapCalls, starts, ensures := 0, 0, 0, 0
	r.Discover = func(ctx context.Context, host, protocol string) (discovery.Result, error) {
		discoveryCalls++
		if host != "https://vpn.ecnu.edu.cn" || protocol != "" {
			t.Fatal(host, protocol)
		}
		return discovery.Result{Server: host, Protocol: "atrust", Methods: []discovery.Method{
			{Type: "auth/cas", Domain: "ecnu.edu.cn", Name: "CAS", Supported: true},
			{Type: "auth/qrcode", Name: "QR"},
		}}, nil
	}
	r.Bootstrap = func(ctx context.Context, p config.Profile, o vpn.BootstrapOptions) (config.Profile, error) {
		bootstrapCalls++
		if p.AuthType != "auth/cas" || p.LoginDomain != "ecnu.edu.cn" || p.AuthStateFile == "" {
			t.Fatal(p)
		}
		if o.TrustCertificates == nil {
			t.Fatal("missing interactive trust check")
		}
		p.TunnelCertificateFile = p.AuthStateFile + ".certificates.pem"
		return p, nil
	}
	r.Install = func(context.Context, string, string) error { t.Fatal("unexpected autostart"); return nil }
	r.Start = func(_ context.Context, _ string, _ string, c config.Config) error {
		starts++
		if c.Listeners["ecnu"].Via != "ecnu" || validateListener(c.Listeners["ecnu"].Listen) != nil {
			t.Fatal(c.Listeners)
		}
		return nil
	}
	r.Ensure = func(_ context.Context, _ config.Config, name string) error {
		ensures++
		if name != "ecnu" {
			t.Fatal(name)
		}
		return nil
	}
	opt := Options{Quick: true, ConfigPath: path, Server: "VPN.ECNU.EDU.CN/"}
	if err := r.Run(t.Context(), opt); err != nil {
		t.Fatal(err, out.String())
	}
	before, e := os.ReadFile(path)
	if e != nil || !bytes.Contains(before, []byte("tunnel_certificate_file: auto")) || !bytes.Contains(before, []byte("auth_state_file: auto")) {
		t.Fatal(string(before), e)
	}
	if err := r.Run(t.Context(), opt); err != nil {
		t.Fatal(err)
	}
	opt.AddOnly = true
	if err := r.Run(t.Context(), opt); err == nil {
		t.Fatal("duplicate add accepted")
	}
	after, _ := os.ReadFile(path)
	if !bytes.Equal(before, after) || discoveryCalls != 1 || bootstrapCalls != 1 || starts != 1 || ensures != 1 {
		t.Fatal("repeat changed a working profile", out.String())
	}
	if _, err := os.Stat(filepath.Join(home, ".ssh")); !os.IsNotExist(err) {
		t.Fatal("unexpected SSH changes")
	}
}

func TestQuickSetupKeepsConfirmationAndIsolatesNames(t *testing.T) {
	var out bytes.Buffer
	home := workspace(t)
	path := filepath.Join(home, "config.yaml")
	r := fixtureRunner(home, &out)
	r.Discover = func(_ context.Context, s, _ string) (discovery.Result, error) {
		return discovery.Result{Server: s, Protocol: "atrust", Methods: []discovery.Method{{Type: "auth/cas", Domain: "one", Supported: true}, {Type: "auth/psw", Domain: "two", Supported: true}}}, nil
	}
	opt := Options{Quick: true, ConfigPath: path, Server: "vpn.ecnu.edu.cn", NonInteractive: true, SkipLogin: true, NoStart: true}
	if err := r.Run(t.Context(), opt); err == nil || !strings.Contains(err.Error(), "multiple authentication") {
		t.Fatal(err)
	}
	opt.AuthType = "auth/cas"
	opt.LoginDomain = "one"
	if err := r.Run(t.Context(), opt); err != nil {
		t.Fatal(err)
	}
	opt.Server = "other.ecnu.edu.cn"
	opt.AddOnly = true
	if err := r.Run(t.Context(), opt); err != nil {
		t.Fatal(err)
	}
	c, err := config.Load(path)
	if err != nil || len(c.Profiles) != 2 || c.Listeners["ecnu-2"].Via != "ecnu-2" || c.Listeners["ecnu-2"].Listen == c.Listeners["ecnu"].Listen {
		t.Fatal(c, err)
	}
	opt.Name = "ecnu"
	if err := r.Run(t.Context(), opt); err == nil {
		t.Fatal("overwrote occupied name")
	}
}

func TestListenerEditPreservesData(t *testing.T) {
	home := workspace(t)
	testutil.Home(t, home)
	path := filepath.Join(home, "config.yaml")
	before := []byte(`# Keep this file
profiles:
  ecnu:
    protocol: atrust
    server: https://vpn.ecnu.edu.cn
    auth_type: auth/cas
    login_domain: ecnu.edu.cn
    auth_state_file: auto
    tunnel_certificate_file: auto
  lab: {protocol: anyconnect, server: https://other.invalid}
listeners:
  mixed:
    via: ecnu
    listen: 127.0.0.1:10101 # keep listener note
  lab: {via: lab, listen: '127.0.0.1:10102'}
policies:
  campus: {rules: [{domain: keep.invalid, via: ecnu}]}
`)
	if err := os.WriteFile(path, before, 0600); err != nil {
		t.Fatal(err)
	}
	if r, e := SetListener(t.Context(), path, "ecnu.listen", "10101"); r.Changed || e != nil {
		t.Fatal(r, e)
	}
	busy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	for _, v := range []string{"0", "-1", "65536", "10102", "bad", "0.0.0.0:9000", "[::]:9000", "192.0.2.1:22", busy.Addr().String()} {
		if _, err := SetListener(t.Context(), path, "ecnu.listen", v); err == nil {
			t.Errorf("accepted invalid or occupied value %q", v)
		}
	}
	for _, key := range []string{"ecnu.insecure", "ghost.listen", "listeners.ghost.listen", "listen"} {
		if _, err := SetListener(t.Context(), path, key, "10808"); err == nil {
			t.Errorf("accepted key %q", key)
		}
	}
	lock, err := privatefs.Lock(path + ".setup.lock")
	if err != nil {
		t.Fatal(err)
	}
	_, err = SetListener(t.Context(), path, "ecnu.listen", "10808")
	lock.Close()
	if !errors.Is(err, privatefs.ErrBusy) {
		t.Fatal("concurrent change accepted", err)
	}
	if b, _ := os.ReadFile(path); !bytes.Equal(before, b) {
		t.Fatal("failed operation modified file")
	}
	address := availableListener("127.0.0.1:10101", "127.0.0.1:10102")
	_, port, _ := net.SplitHostPort(address)
	r, err := SetListener(t.Context(), path, "ecnu.listen", port)
	if err != nil || !r.Changed || r.Name != "mixed" || r.Address != address {
		t.Fatal(r, err)
	}
	c, err := config.Load(path)
	if err != nil || len(c.Listeners) != 2 || c.Listeners["mixed"].Listen != address || c.Listeners["lab"].Listen != "127.0.0.1:10102" || len(c.Policies) != 1 {
		t.Fatal(c, err)
	}
	b, _ := os.ReadFile(path)
	for _, keep := range []string{"# Keep this file", "# keep listener note", "auth_state_file: auto", "tunnel_certificate_file: auto", "keep.invalid"} {
		if !bytes.Contains(b, []byte(keep)) {
			t.Fatalf("lost %q", keep)
		}
	}
}

func TestListenerSelectionAndIPv6(t *testing.T) {
	c := config.Config{Profiles: map[string]config.Profile{"campus": {}}, Listeners: map[string]config.Listener{"a": {Via: "campus"}, "b": {Via: "campus"}}}
	if _, _, e := listenerID(c, "campus.listen"); e == nil {
		t.Fatal("ambiguous selection accepted")
	}
	if id, via, e := listenerID(c, "listeners.b.listen"); e != nil || id != "b" || via != "campus" {
		t.Fatal(id, via, e)
	}
	if addr, e := normalizeListener("10081", "[::1]:10080"); e != nil || addr != "[::1]:10081" {
		t.Fatal(addr, e)
	}
	home := workspace(t)
	path := filepath.Join(home, "config.yaml")
	if err := os.WriteFile(path, []byte("profiles: {campus: {protocol: anyconnect, server: vpn.invalid}}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := strconv.Itoa(l.Addr().(*net.TCPAddr).Port)
	l.Close()
	if _, e := SetListener(t.Context(), path, "campus.listen", port); e != nil {
		t.Fatal(e)
	}
	got, e := config.Load(path)
	if e != nil || got.Listeners["campus"].Via != "campus" {
		t.Fatal(got, e)
	}
}

func TestQuickCommandsPreserveLiveService(t *testing.T) {
	home := workspace(t)
	testutil.Home(t, home)
	path := filepath.Join(home, "config.yaml")
	original := []byte("profiles: {campus: {protocol: anyconnect, server: https://demo.invalid}}\nlisteners: {existing: {listen: '127.0.0.1:0', via: campus}}\n")
	if e := os.WriteFile(path, original, 0600); e != nil {
		t.Fatal(e)
	}
	c, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	ready := make(chan map[string]string, 1)
	done := make(chan error, 1)
	go func() {
		done <- daemon.Serve(ctx, c, func(context.Context, config.Profile) (vpn.Session, error) {
			return nil, errors.New("unexpected real login")
		}, func(s map[string]string) { ready <- s })
	}()
	var active string
	select {
	case addresses := <-ready:
		active = addresses["existing"]
	case e := <-done:
		cancel()
		t.Fatal(e)
	case <-ctx.Done():
		cancel()
		t.Fatal(ctx.Err())
	}
	defer func() {
		cancel()
		if e := <-done; e != nil {
			t.Error(e)
		}
	}()
	var out bytes.Buffer
	r := fixtureRunner(home, &out)
	r.Start = func(context.Context, string, string, config.Config) error {
		t.Fatal("service was restarted")
		return nil
	}
	r.Bootstrap = func(_ context.Context, p config.Profile, _ vpn.BootstrapOptions) (config.Profile, error) {
		return p, nil
	}
	if e := r.Run(ctx, Options{ConfigPath: path}); e != nil {
		t.Fatal(e)
	}
	if e := r.Run(ctx, Options{ConfigPath: path, Quick: true, Server: "demo.invalid"}); e != nil {
		t.Fatal(e)
	}
	if got, _ := os.ReadFile(path); !bytes.Equal(got, original) {
		t.Fatal("existing setup was changed")
	}
	if e := r.Run(ctx, Options{ConfigPath: path, Quick: true, AddOnly: true, Server: "vpn.example.com"}); e != nil {
		t.Fatal(e)
	}
	if !strings.Contains(out.String(), "service restart") {
		t.Fatal("missing restart guidance")
	}
	address := availableListener(active)
	result, err := SetListener(ctx, path, "campus.listen", address)
	if err != nil || !result.Changed || !result.Running {
		t.Fatal(result, err)
	}
	if e := RemoveProfile(ctx, path, "campus"); e == nil {
		t.Fatal("live removal accepted")
	}
	saved, err := config.Load(path)
	if err != nil || len(saved.Profiles) != 2 || saved.Listeners["existing"].Listen != address {
		t.Fatal(saved, err)
	}
	status, err := daemon.Status(ctx, c)
	if err != nil || status.Listeners["existing"] != active || len(status.Profiles) != 1 {
		t.Fatal(status, err)
	}
}

func TestRemovalPromptDefaultsToNo(t *testing.T) {
	for _, answer := range []string{"\n", "n\n", "yes\r\n"} {
		var out bytes.Buffer
		yes, err := ConfirmRemoval(t.Context(), strings.NewReader(answer), &out, "demo")
		if err != nil || yes != strings.HasPrefix(answer, "yes") || !strings.Contains(out.String(), "demo") {
			t.Fatal(answer, yes, err)
		}
	}
}

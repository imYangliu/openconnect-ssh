package smoke

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/imyangliu/openconnect-ssh/internal/config"
	"github.com/imyangliu/openconnect-ssh/internal/daemon"
	"github.com/imyangliu/openconnect-ssh/internal/discovery"
	"github.com/imyangliu/openconnect-ssh/internal/service"
	"github.com/imyangliu/openconnect-ssh/internal/setup"
	"github.com/imyangliu/openconnect-ssh/internal/testutil"
)

// The wizard uses a loopback-only HTTPS fixture. The compiled background
// process gets no password or token and must reopen the DPAPI file itself.
func TestSetupRestoresInBackground(t *testing.T) {
	exe := os.Getenv("OCH_TEST_EXE")
	if exe == "" {
		t.Skip("set OCH_TEST_EXE to the compiled Windows binary")
	}
	home := filepath.Join(t.TempDir(), "测试 user")
	testutil.Home(t, home)
	path := config.DefaultPath()
	if !strings.HasPrefix(path, home+string(os.PathSeparator)) {
		t.Fatal("test config escaped isolated home")
	}
	var posts, connections atomic.Int32
	gateway := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "CONNECT" {
			cookie, err := r.Cookie("webvpn")
			if err != nil || cookie.Value != "loopback-session" {
				http.Error(w, "expected fixture", 401)
				return
			}
			con, rw, err := w.(http.Hijacker).Hijack()
			if err != nil {
				t.Error(err)
				return
			}
			defer con.Close()
			connections.Add(1)
			rw.WriteString("HTTP/1.1 200 CONNECTED\r\nX-CSTP-Version: 1\r\nX-CSTP-MTU: 1400\r\nX-CSTP-Address: 10.20.0.2\r\nX-CSTP-Netmask: 255.255.255.0\r\n\r\n")
			rw.Flush()
			io.Copy(io.Discard, con)
			return
		}
		body, _ := io.ReadAll(io.LimitReader(r.Body, 65536))
		w.Header().Set("Content-Type", "text/xml")
		if bytes.Contains(body, []byte("loopback-password")) {
			posts.Add(1)
			fmt.Fprint(w, `<config-auth><auth id="success"/><session-token>loopback-session</session-token></config-auth>`)
		} else {
			fmt.Fprint(w, `<config-auth><auth id="main"><form method="post" action="/auth"><input type="text" name="username"/><input type="password" name="password"/></form></auth></config-auth>`)
		}
	}))
	defer gateway.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
	defer cancel()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	// The existing test-only profile accepts the ephemeral httptest certificate.
	data := fmt.Sprintf("profiles:\n  campus: {protocol: anyconnect, username: fixture, server: %s, insecure: true}\n", gateway.URL)
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	c, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		cleanup, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		if service.IsRunning(cleanup, c) {
			con, _, e := daemon.RequestControl(cleanup, c, daemon.Request{Action: "stop"})
			if e != nil {
				t.Error(e)
			} else {
				con.Close()
			}
		}
		for service.IsRunning(cleanup, c) && cleanup.Err() == nil {
			time.Sleep(20 * time.Millisecond)
		}
	}()
	var output bytes.Buffer
	runner := setup.Runner{
		Home: home, Executable: exe, Output: &output,
		// Confirm replacement of only the temporary profile, accept the proposed
		// listener, decline autostart and SSH integration on the host.
		Input:      strings.NewReader("y\r\n\r\nn\r\nn\r\n"),
		Discover:   discovery.Client{HTTP: gateway.Client()}.Discover,
		ReadSecret: func(context.Context) (string, error) { return "loopback-password", nil },
		Install:    func(context.Context, string, string) error { t.Fatal("unexpected logon registration"); return nil },
	}
	if err = runner.Run(ctx, setup.Options{ConfigPath: path, Server: gateway.URL, Protocol: "anyconnect", Name: "campus", Username: "fixture"}); err != nil {
		t.Fatalf("setup: %v %s", err, output.String())
	}
	if !strings.Contains(output.String(), "VPN ready") || posts.Load() != 1 || connections.Load() != 2 {
		t.Fatalf("setup failed to restore: posts=%d connections=%d", posts.Load(), connections.Load())
	}
	c, err = config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	state := c.Profiles["campus"].AuthStateFile
	if !strings.HasPrefix(state, home+string(os.PathSeparator)) || filepath.Ext(state) != ".dpapi" {
		t.Fatal("unexpected state path")
	}
	for _, p := range []string{state, path, filepath.Join(filepath.Dir(c.Socket), "service.log")} {
		b, e := os.ReadFile(p)
		if e != nil {
			t.Fatal(e)
		}
		if bytes.Contains(b, []byte("loopback-session")) || bytes.Contains(b, []byte("loopback-password")) {
			t.Fatal("plaintext fixture in output")
		}
	}
	if _, e := os.Stat(filepath.Join(home, ".ssh")); !os.IsNotExist(e) {
		t.Fatal("unexpected SSH edits")
	}
	run := func(args ...string) {
		t.Helper()
		if out, e := exec.CommandContext(ctx, exe, args...).CombinedOutput(); e != nil {
			t.Fatalf("%s: %v %s", args[0], e, out)
		}
	}
	run("service", "start")
	run("service", "restart")
	if err = daemon.Ensure(ctx, c, "campus"); err != nil {
		t.Fatal(err)
	}
	if posts.Load() != 1 || connections.Load() != 3 {
		t.Fatalf("restart did not reuse cached session: posts=%d connections=%d", posts.Load(), connections.Load())
	}
	run("disconnect", "campus")
	if e := daemon.Ensure(ctx, c, "campus"); e == nil {
		t.Fatal("paused profile reconnected")
	}
	if _, e := os.Stat(state); e != nil {
		t.Fatal("disconnect erased authentication", e)
	}
	run("connect", "campus")
	run("reconnect", "campus")
	if posts.Load() != 1 || connections.Load() != 5 {
		t.Fatalf("pause or reconnect required another login: posts=%d connections=%d", posts.Load(), connections.Load())
	}
	run("status", "--watch", "--json", "--count", "2", "--interval", "250ms")
	run("status", "--text")
	run("profile", "show", "campus", "--json")
	run("logs", "--tail", "10")
	run("logout", "--via", "campus")
	if _, e := os.Stat(state); !os.IsNotExist(e) {
		t.Fatal("logout left authentication state on disk")
	}
	run("stop")
}

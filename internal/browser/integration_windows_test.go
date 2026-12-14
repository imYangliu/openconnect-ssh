package browser

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// Exercise real Edge/Chrome against a synthetic, loopback-only CAS gateway.
// Only this disposable profile trusts the test server's exact public key.
func TestWindowsBrowsers(t *testing.T) {
	if os.Getenv("TUNLESS_TEST_BROWSERS") != "1" {
		t.Skip("set TUNLESS_TEST_BROWSERS=1 to run installed browsers in isolated headless profiles")
	}
	seen := map[string]bool{}
	for _, exe := range windowsCandidates() {
		name := filepath.Base(exe)
		if _, err := os.Stat(exe); err != nil || seen[name] {
			continue
		}
		seen[name] = true
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			var reached, consumed atomic.Bool
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/passport/v1/public/casLogin":
					reached.Store(true)
					http.Redirect(w, r, "/passport/v1/auth/cas?sfDomain=campus&ticket=fixture", http.StatusFound)
				case "/passport/v1/auth/cas":
					consumed.Store(true)
				default:
					http.NotFound(w, r)
				}
			}))
			defer srv.Close()
			fp := sha256.Sum256(srv.Certificate().RawSubjectPublicKeyInfo)
			url := srv.URL + "/passport/v1/public/casLogin?sfDomain=campus"
			gateway, domain, err := parseLoginURL(url)
			if err != nil {
				t.Fatal(err)
			}
			profile, release, err := prepareProfile("")
			if err != nil {
				t.Fatal(err)
			}
			defer release()
			cmd := browserCommand(exe, profile)
			cmd.Args = append([]string{cmd.Args[0], "--headless=new", "--disable-gpu", "--ignore-certificate-errors-spki-list=" + base64.StdEncoding.EncodeToString(fp[:])}, cmd.Args[1:]...)
			done, stop, err := startBrowser(cmd)
			if err != nil {
				t.Fatal(err)
			}
			defer stop()
			port, err := waitDebugger(ctx, profile, done)
			if err != nil {
				t.Fatal(err)
			}
			callback, err := loginTarget(ctx, port, url, gateway, domain)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.HasPrefix(callback, srv.URL+"/passport/v1/auth/cas?") || !reached.Load() || consumed.Load() {
				t.Fatal("local CAS handoff failed")
			}
		})
	}
	if len(seen) == 0 {
		t.Fatal("no installed Edge or Chrome found")
	}
}

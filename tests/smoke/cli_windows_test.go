//go:build windows

package smoke

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestWindowsCLI(t *testing.T) {
	exe, err := filepath.Abs(os.Getenv("TUNLESS_TEST_EXE"))
	if err != nil || os.Getenv("TUNLESS_TEST_EXE") == "" {
		t.Skip("set TUNLESS_TEST_EXE to the compiled Windows binary")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	cfg := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(cfg, []byte("profiles:\n  demo: {protocol: anyconnect, server: https://vpn.invalid}\npolicies:\n  local: {}\nlisteners:\n  demo: {listen: '127.0.0.1:0', via: demo}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	cmd := func(action string, args ...string) *exec.Cmd {
		return exec.CommandContext(ctx, exe, append([]string{action, "--config", cfg}, args...)...)
	}
	server := cmd("serve")
	server.Stderr = os.Stderr
	if err = server.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if server.ProcessState == nil {
			server.Process.Kill()
			server.Wait()
		}
	}()
	var status []byte
	for i := 0; i < 30; i++ {
		status, err = cmd("status").CombinedOutput()
		if err == nil {
			break
		}
		time.Sleep(70 * time.Millisecond)
	}
	if err != nil || !bytes.Contains(status, []byte("idle")) {
		t.Fatalf("status %s %v", status, err)
	}
	t.Logf("status %s", status)
	if out, e := cmd("doctor", "--json").CombinedOutput(); e != nil {
		t.Fatalf("doctor: %s %v", out, e)
	}
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go func() {
		c, e := l.Accept()
		if e != nil {
			return
		}
		defer c.Close()
		c.SetDeadline(time.Now().Add(10 * time.Second))
		data, e := io.ReadAll(c)
		if e == nil {
			c.Write(data)
		}
	}()
	payload := bytes.Repeat([]byte{0, 255, 10, 13, 26, 128, 42, 32}, 32768)
	proxy := cmd("proxy-command", "--policy", "local", "127.0.0.1", fmt.Sprint(l.Addr().(*net.TCPAddr).Port))
	proxy.Stdin = bytes.NewReader(payload)
	proxy.Stderr = os.Stderr
	out, e := proxy.Output()
	if e != nil || !bytes.Equal(out, payload) {
		t.Fatalf("proxy-command: %d/%d bytes %v", len(out), len(payload), e)
	}
	t.Log("256 KiB binary loopback with half-close passed")
	if out, e := cmd("stop").CombinedOutput(); e != nil {
		t.Fatalf("stop %s: %v", out, e)
	}
	if err = server.Wait(); err != nil {
		t.Fatal(err)
	}
}

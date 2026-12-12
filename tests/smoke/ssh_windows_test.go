package smoke

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/imyangliu/openconnect-ssh/internal/config"
	"github.com/imyangliu/openconnect-ssh/internal/daemon"
	"github.com/imyangliu/openconnect-ssh/internal/privatefs"
	"github.com/imyangliu/openconnect-ssh/internal/setup"
	"github.com/imyangliu/openconnect-ssh/internal/vpn"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

// Only the exact temporary loopback endpoint is available to this synthetic VPN.
type localSession string

func (s localSession) DialContext(ctx context.Context, n, a string) (net.Conn, error) {
	if n != "tcp" || a != string(s) {
		return nil, errors.New("unexpected fixture address")
	}
	return (&net.Dialer{}).DialContext(ctx, n, a)
}

func (localSession) Close() error { return nil }

func TestWindowsOpenSSH(t *testing.T) {
	binary := os.Getenv("OCH_TEST_EXE")
	if binary == "" {
		t.Skip("set OCH_TEST_EXE to the compiled Windows binary")
	}
	sshExe := filepath.Join(os.Getenv("SystemRoot"), "System32", "OpenSSH", "ssh.exe")
	if _, err := os.Stat(sshExe); err != nil {
		var e error
		sshExe, e = exec.LookPath("ssh.exe")
		if e != nil {
			t.Skip("Windows OpenSSH client is not installed")
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	root := t.TempDir()
	home := filepath.Join(root, "用户 测试")
	if err := os.Mkdir(home, 0700); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(home, "och.exe")
	src, err := os.Open(binary)
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	dst, err := os.Create(exe)
	if err != nil {
		t.Fatal(err)
	}
	_, err = io.Copy(dst, src)
	if e := dst.Close(); e != nil || err != nil {
		t.Fatal(err, e)
	}
	path := filepath.Join(home, "VPN 配置.yaml")
	if err = os.WriteFile(path, []byte("profiles:\n  campus: {protocol: anyconnect, server: https://vpn.invalid}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	c, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	host, port, _ := net.SplitHostPort(ln.Addr().String())
	if err = setup.WriteSSH(home, exe, path, "campus", "och-test", host, "fixture", port); err != nil {
		t.Fatal(err)
	}
	cfg := filepath.Join(home, ".ssh", "config")
	cmd := exec.CommandContext(ctx, sshExe, "-F", cfg, "-G", "och-test")
	check, err := cmd.CombinedOutput()
	if err != nil || !bytes.Contains(check, []byte("proxycommand ")) || !bytes.Contains(check, []byte("hostname 127.0.0.1")) {
		t.Fatalf("Windows OpenSSH did not load the generated alias: %v\n%s", err, check)
	}

	// Generate an ephemeral identity and pin only the in-memory server.
	identity := filepath.Join(root, "id_fixture")
	known := filepath.Join(root, "known_hosts")
	_, hostKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(hostKey)
	if err != nil {
		t.Fatal(err)
	}
	_, clientKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	client, err := ssh.NewSignerFromKey(clientKey)
	if err != nil {
		t.Fatal(err)
	}
	key, err := ssh.MarshalPrivateKey(clientKey, "fixture")
	if err != nil {
		t.Fatal(err)
	}
	file, err := privatefs.Create(identity)
	if err != nil {
		t.Fatal(err)
	}
	err = pem.Encode(file, key)
	if e := file.Close(); e != nil || err != nil {
		t.Fatal(e, err)
	}
	line := knownhosts.Line([]string{knownhosts.Normalize(ln.Addr().String())}, signer.PublicKey()) + "\n"
	if err = os.WriteFile(known, []byte(line), 0600); err != nil {
		t.Fatal(err)
	}
	server := &ssh.ServerConfig{PublicKeyCallback: func(meta ssh.ConnMetadata, k ssh.PublicKey) (*ssh.Permissions, error) {
		if meta.User() == "fixture" && bytes.Equal(k.Marshal(), client.PublicKey().Marshal()) {
			return nil, nil
		}
		return nil, errors.New("unexpected identity")
	}}
	server.AddHostKey(signer)
	go func() {
		raw, e := ln.Accept()
		if e != nil {
			return
		}
		defer raw.Close()
		raw.SetDeadline(time.Now().Add(15 * time.Second))
		sc, channels, requests, e := ssh.NewServerConn(raw, server)
		if e != nil {
			return
		}
		defer sc.Close()
		go ssh.DiscardRequests(requests)
		for req := range channels {
			if req.ChannelType() != "session" {
				req.Reject(ssh.UnknownChannelType, "session only")
				continue
			}
			ch, rs, e := req.Accept()
			if e != nil {
				return
			}
			for r := range rs {
				if r.Type != "exec" {
					r.Reply(false, nil)
					continue
				}
				r.Reply(true, nil)
				fmt.Fprint(ch, "OCH-SSH-OK\n")
				ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{0}))
				ch.Close()
				break
			}
		}
	}()
	ready := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- daemon.Serve(ctx, c, func(context.Context, config.Profile) (vpn.Session, error) {
			return localSession(ln.Addr().String()), nil
		}, func(map[string]string) { close(ready) })
	}()
	select {
	case <-ready:
	case e := <-done:
		t.Fatal(e)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	defer func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(3 * time.Second):
			t.Error("daemon did not stop")
		}
	}()
	cmd = exec.CommandContext(ctx, sshExe, "-F", cfg, "-T", "-o", "IdentityAgent=none", "-o", "IdentitiesOnly=yes", "-o", "BatchMode=yes", "-o", "StrictHostKeyChecking=yes", "-o", "ConnectTimeout=5", "-o", "GlobalKnownHostsFile=none", "-o", "UserKnownHostsFile=\""+filepath.ToSlash(known)+"\"", "-i", identity, "och-test", "fixture")
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "OCH-SSH-OK") {
		t.Fatalf("isolated OpenSSH failed: %v %s", err, out)
	}
	t.Log("Windows OpenSSH login via generated alias and ProxyCommand passed")
}

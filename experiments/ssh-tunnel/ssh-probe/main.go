// Client timing starts with ProxyCommand, excluding the test driver's own startup.
package main

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"time"

	"golang.org/x/crypto/ssh"
)

type pipeConn struct {
	r io.ReadCloser
	w io.WriteCloser
}

func (p *pipeConn) Read(b []byte) (int, error)       { return p.r.Read(b) }
func (p *pipeConn) Write(b []byte) (int, error)      { return p.w.Write(b) }
func (p *pipeConn) Close() error                     { p.w.Close(); return p.r.Close() }
func (p *pipeConn) LocalAddr() net.Addr              { return &net.UnixAddr{Name: "lab", Net: "unix"} }
func (p *pipeConn) RemoteAddr() net.Addr             { return &net.TCPAddr{IP: net.IPv4(10, 20, 0, 1), Port: 2222} }
func (p *pipeConn) SetDeadline(time.Time) error      { return nil }
func (p *pipeConn) SetReadDeadline(time.Time) error  { return nil }
func (p *pipeConn) SetWriteDeadline(time.Time) error { return nil }
func check(err error) {
	if err != nil {
		panic(err)
	}
}
func main() {
	b, err := base64.StdEncoding.DecodeString(os.Args[1])
	check(err)
	pub, err := ssh.ParsePublicKey(b)
	check(err)
	config := &ssh.ClientConfig{User: "fixture", HostKeyCallback: ssh.FixedHostKey(pub)}
	cmd := exec.Command(os.Args[2], os.Args[3:]...)
	cmd.Stderr = os.Stderr
	r, err := cmd.StdoutPipe()
	check(err)
	w, err := cmd.StdinPipe()
	check(err)
	p := &pipeConn{r, w}
	t0 := time.Now()
	check(cmd.Start())
	defer func() {
		if cmd.ProcessState == nil {
			cmd.Process.Kill()
			cmd.Wait()
		}
	}()
	c, channels, requests, err := ssh.NewClientConn(p, "10.20.0.1:2222", config)
	check(err)
	auth := time.Since(t0)
	client := ssh.NewClient(c, channels, requests)
	session, err := client.NewSession()
	check(err)
	if os.Getenv("OCH_LAB_BULK") != "" {
		out := bulk(session)
		out["auth_ms"] = float64(auth) / 1e6
		client.Close()
		check(cmd.Wait())
		check(json.NewEncoder(os.Stdout).Encode(out))
		return
	}
	out, err := session.Output("fixture")
	check(err)
	complete := time.Since(t0)
	if string(out) != "ready\n" {
		panic(fmt.Sprint("SSH output differed length ", len(out)))
	}
	client.Close()
	check(cmd.Wait())
	check(json.NewEncoder(os.Stdout).Encode(map[string]float64{"auth_ms": float64(auth) / 1e6, "command_ms": float64(complete) / 1e6}))
}

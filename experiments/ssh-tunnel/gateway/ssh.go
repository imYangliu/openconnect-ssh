package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"io"
	"net"
	"time"

	"golang.org/x/crypto/ssh"
)

var sshConfig *ssh.ServerConfig

func setupSSH() []byte {
	_, private, err := ed25519.GenerateKey(rand.Reader)
	check(err)
	signer, err := ssh.NewSignerFromKey(private)
	check(err)
	sshConfig = &ssh.ServerConfig{NoClientAuth: true}
	sshConfig.AddHostKey(signer)
	return signer.PublicKey().Marshal()
}
func handleSSH(raw net.Conn) {
	raw.SetDeadline(time.Now().Add(10 * time.Second))
	c, channels, requests, e := ssh.NewServerConn(raw, sshConfig)
	if e != nil {
		return
	}
	defer c.Close()
	go ssh.DiscardRequests(requests)
	for open := range channels {
		if open.ChannelType() != "session" {
			open.Reject(ssh.UnknownChannelType, "unsupported")
			continue
		}
		ch, reqs, e := open.Accept()
		if e != nil {
			return
		}
		for r := range reqs {
			var input struct{ Command string }
			if r.Type != "exec" || ssh.Unmarshal(r.Payload, &input) != nil || (input.Command != "fixture" && input.Command != "fixture-stream") {
				r.Reply(false, nil)
				continue
			}
			r.Reply(true, nil)
			if input.Command == "fixture-stream" {
				serveBytes(ch, raw)
			} else {
				io.WriteString(ch, "ready\n")
			}
			ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{0}))
			ch.Close()
			break
		}
	}
}

// Loopback-only lab peer. A fresh in-memory TCP/IP stack per TLS connection.
package main

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/binary"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"sync"
	"time"

	"golang.zx2c4.com/wireguard/tun/netstack"
)

var drop = flag.Bool("drop-one", false, "omit one inner TCP segment after 2.5 MiB of upload per connection")
var rate = flag.Int("mbps", 0, "cap in each direction, 0 disables it")
var rtt = flag.Duration("rtt", 0, "extra round-trip propagation delay")
var block [32768]byte

func main() {
	flag.Parse()
	publicKey := setupSSH()
	for i := range block {
		block[i] = byte((i * 31) ^ (i >> 8))
	}
	// Use a separate leaf. The built-in httptest certificate is also a CA.
	key := func() *ecdsa.PrivateKey { k, e := ecdsa.GenerateKey(elliptic.P256(), rand.Reader); check(e); return k }
	caKey, serverKey := key(), key()
	now := time.Now()
	ca := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "OCH local fixture"}, NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	root, e := x509.CreateCertificate(rand.Reader, ca, ca, &caKey.PublicKey, caKey)
	check(e)
	leaf := &x509.Certificate{SerialNumber: big.NewInt(2), IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)}, NotBefore: ca.NotBefore, NotAfter: ca.NotAfter, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	cert, e := x509.CreateCertificate(rand.Reader, leaf, ca, &serverKey.PublicKey, caKey)
	check(e)
	srv := httptest.NewUnstartedServer(http.HandlerFunc(serve))
	srv.TLS = &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{{Certificate: [][]byte{cert}, PrivateKey: serverKey}}}
	srv.StartTLS()
	defer srv.Close()
	check(json.NewEncoder(os.Stdout).Encode(map[string]any{"url": srv.URL, "der": root, "ssh": publicKey}))
	io.Copy(io.Discard, os.Stdin)
}
func check(e error) {
	if e != nil {
		log.Fatal(e)
	}
}
func accept(l net.Listener) {
	for {
		c, e := l.Accept()
		if e != nil {
			return
		}
		go func() { defer c.Close(); handleSSH(c) }()
	}
}
func serveBytes(c io.ReadWriter, raw net.Conn) {
	var h [5]byte
	buf := make([]byte, len(block))
	for {
		raw.SetDeadline(time.Now().Add(2 * time.Minute))
		if _, e := io.ReadFull(c, h[:]); e != nil {
			return
		}
		n := int(binary.BigEndian.Uint32(h[1:]))
		if n > 512<<20 {
			return
		}
		switch h[0] {
		case 'U', 'D':
			for n > 0 {
				sz := min(n, len(block))
				if h[0] == 'U' {
					if _, e := io.ReadFull(c, buf[:sz]); e != nil {
						return
					}
					if !bytes.Equal(buf[:sz], block[:sz]) {
						log.Print("bad upload")
						return
					}
				} else if m, e := c.Write(block[:sz]); m != sz || e != nil {
					return
				}
				n -= sz
			}
			if _, e := c.Write([]byte{'!'}); e != nil {
				return
			}
		case 'Q':
			return
		default:
			return
		}
	}
}

type frame struct {
	due  time.Time
	data []byte
}

// Schedule complete IP packets. Unlimited queues would hide backpressure.
func shape(ctx context.Context, cancel context.CancelFunc, output func([]byte) error) func([]byte) error {
	if *rate == 0 && *rtt == 0 {
		return output
	}
	q := make(chan frame, 2048)
	go func() {
		defer cancel()
		for {
			select {
			case f := <-q:
				if wait := time.Until(f.due); wait > 0 {
					time.Sleep(wait)
				}
				if ctx.Err() != nil || output(f.data) != nil {
					return
				}
			case <-ctx.Done():
				return
			}
		}
	}()
	var last time.Time
	return func(p []byte) error {
		now := time.Now()
		if last.Before(now) {
			last = now
		}
		if *rate != 0 {
			last = last.Add(time.Duration(len(p) * 8000 / *rate))
		}
		select {
		case q <- frame{last.Add(*rtt / 2), bytes.Clone(p)}:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}
func serve(w http.ResponseWriter, req *http.Request) {
	cookie, e := req.Cookie("webvpn")
	if req.Method != "CONNECT" || e != nil || cookie.Value != "fixture-only" {
		http.Error(w, "fixture required", http.StatusBadRequest)
		return
	}
	conn, rw, e := w.(http.Hijacker).Hijack()
	if e != nil {
		return
	}
	defer conn.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	dev, stack, e := netstack.CreateNetTUN([]netip.Addr{netip.MustParseAddr("10.20.0.1")}, nil, 1400)
	if e != nil {
		log.Print(e)
		return
	}
	defer dev.Close()
	l, e := stack.ListenTCPAddrPort(netip.MustParseAddrPort("10.20.0.1:2222"))
	if e != nil {
		log.Print(e)
		return
	}
	defer l.Close()
	go accept(l)
	fmt.Fprint(rw, "HTTP/1.1 200 CONNECTED\r\nX-CSTP-Version: 1\r\nX-CSTP-MTU: 1400\r\nX-CSTP-Address: 10.20.0.2\r\nX-CSTP-Netmask: 255.255.255.0\r\n\r\n")
	if rw.Flush() != nil {
		return
	}
	var mu sync.Mutex
	send := func(p []byte) error {
		mu.Lock()
		defer mu.Unlock()
		_, e := conn.Write(p)
		return e
	}
	// Keep draining netstack output during shutdown.
	out := shape(ctx, cancel, send)
	go func() {
		buf := make([]byte, 65535+8)
		copy(buf, "STF\x01")
		sizes := make([]int, 1)
		for {
			_, e := dev.Read([][]byte{buf}, sizes, 8)
			if e != nil {
				return
			}
			if ctx.Err() != nil {
				continue
			}
			binary.BigEndian.PutUint16(buf[4:6], uint16(sizes[0]))
			if out(buf[:sizes[0]+8]) != nil {
				cancel()
			}
		}
	}()
	go func() { <-ctx.Done(); conn.Close() }()
	in := shape(ctx, cancel, func(p []byte) error { _, e := dev.Write([][]byte{p}, 0); return e })
	defer cancel()
	packet := make([]byte, 65535)
	var header [8]byte
	var total, packets, overlap uint64
	var next uint32
	var seen bool
	var tracked uint16
	var discarded uint64
	for {
		if _, e := io.ReadFull(rw, header[:]); e != nil {
			return
		}
		if string(header[:4]) != "STF\x01" || header[7] != 0 {
			return
		}
		n := int(binary.BigEndian.Uint16(header[4:6]))
		if _, e := io.ReadFull(rw, packet[:n]); e != nil {
			return
		}
		switch header[6] {
		case 0:
			if n >= 40 && packet[0] == 0x45 && packet[9] == 6 {
				src := binary.BigEndian.Uint16(packet[20:22])
				if packet[33]&2 != 0 {
					tracked = src
				}
				if tracked != 0 && tracked == src {
					off := 20 + 4*int(packet[32]>>4)
					seq := binary.BigEndian.Uint32(packet[24:28])
					if n > off {
						packets++
						total += uint64(n - off)
						if seen && int32(next-seq) > 0 {
							overlap += uint64(min(n-off, int(next-seq)))
						}
						end := seq + uint32(n-off)
						if !seen || int32(end-next) > 0 {
							next = end
						}
						seen = true
					}
					if packet[33]&1 != 0 {
						json.NewEncoder(os.Stdout).Encode(map[string]any{"packets": packets, "payload": total, "overlap": overlap, "cipher": tls.CipherSuiteName(req.TLS.CipherSuite), "omitted": discarded})
						total, packets, overlap = 0, 0, 0
						discarded = 0
						tracked = 0
						seen = false
					}
				}
			}
			if *drop && total >= 5<<19 && discarded == 0 {
				discarded = 1
				continue
			}
			if n == 0 || n > 1400 || in(packet[:n]) != nil {
				return
			}
		case 3:
			header[6] = 4
			if send(append(header[:], packet[:n]...)) != nil {
				return
			}
		case 4, 7:
		case 5, 9:
			return
		default:
			log.Printf("unexpected record %d", header[6])
			return
		}
	}
}

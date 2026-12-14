package main

import (
	"bytes"
	"encoding/binary"
	"io"
	"os"
	"strconv"
	"time"

	"golang.org/x/crypto/ssh"
)

// Transfer a deterministic file in each direction inside an SSH channel.
// Avoid local filesystem, shell and SFTP metadata costs. The receipt is part of
// the timed interval and the recipient validates every byte before success.
func bulk(s *ssh.Session) map[string]float64 {
	mib, err := strconv.Atoi(os.Getenv("OCH_LAB_BULK"))
	check(err)
	order := os.Getenv("OCH_LAB_ORDER")
	if mib < 1 || mib > 64 || (order != "UD" && order != "DU") {
		panic("invalid size or direction")
	}
	stdin, err := s.StdinPipe()
	check(err)
	stdout, err := s.StdoutPipe()
	check(err)
	check(s.Start("fixture-stream"))
	var block, buf [32768]byte
	for i := range block {
		block[i] = byte((i * 31) ^ (i >> 8))
	}
	send := func(p []byte) {
		n, err := stdin.Write(p)
		check(err)
		if n != len(p) {
			panic("short SSH write")
		}
	}
	xfer := func(op byte, n int) time.Duration {
		var h [5]byte
		h[0] = op
		binary.BigEndian.PutUint32(h[1:], uint32(n))
		start := time.Now()
		send(h[:])
		for n > 0 {
			if op == 'U' {
				send(block[:])
			} else {
				_, err := io.ReadFull(stdout, buf[:])
				check(err)
				if !bytes.Equal(buf[:], block[:]) {
					panic("bad SSH payload")
				}
			}
			n -= len(block)
		}
		_, err := io.ReadFull(stdout, h[:1])
		check(err)
		if h[0] != '!' {
			panic("missing SSH receipt")
		}
		return time.Since(start)
	}
	xfer('U', 2<<20)
	xfer('D', 2<<20)
	result := make(map[string]float64)
	for _, op := range []byte(order) {
		elapsed := xfer(op, mib<<20)
		result[string(op)+"_s"] = elapsed.Seconds()
		result[string(op)+"_mbps"] = float64(mib<<20) * 8 / 1e6 / elapsed.Seconds()
	}
	send([]byte{'Q', 0, 0, 0, 0})
	check(stdin.Close())
	check(s.Wait())
	return result
}

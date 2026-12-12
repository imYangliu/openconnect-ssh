package vpn

import (
	"context"
	"net"
	"testing"
	"time"

	"golang.zx2c4.com/wireguard/tun"
)

// Model the unbuffered handoff in netstack.WriteNotify during TCP teardown.
type closingDevice struct {
	tun.Device
	packets chan struct{}
}

func (d *closingDevice) Read(buf [][]byte, sizes []int, offset int) (int, error) {
	if _, ok := <-d.packets; !ok {
		return 0, net.ErrClosed
	}
	sizes[0] = 1
	return 1, nil
}
func TestOutboundDrainsUntilDeviceClose(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	dev := &closingDevice{packets: make(chan struct{})}
	s := &packetSession{life: ctx, device: dev}
	done := make(chan struct{})
	go func() { s.readOutbound(); close(done) }()
	for range 3 {
		select {
		case dev.packets <- struct{}{}:
		case <-done:
			t.Fatal("outbound reader exited before device closure")
		case <-time.After(2 * time.Second):
			t.Fatal("TCP teardown blocked on packet delivery")
		}
	}
	close(dev.packets)
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("reader ignored device closure")
	}
}

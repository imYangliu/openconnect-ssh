package vpn

import "sync/atomic"

// Counters are owned by the profile, not an individual session generation.
// Count bytes accepted by the stream APIs, excluding VPN framing/retransmits.
type counters struct {
	tcp, udp, echo atomic.Int64
	up, down       atomic.Uint64
}
type Traffic struct {
	TCP  int64  `json:"tcp"`
	UDP  int64  `json:"udp"`
	Echo int64  `json:"echo"`
	Up   uint64 `json:"bytes_sent"`
	Down uint64 `json:"bytes_received"`
}

func (t Traffic) Active() int64 { return t.TCP + t.UDP + t.Echo }
func (c *counters) snapshot() Traffic {
	return Traffic{TCP: c.tcp.Load(), UDP: c.udp.Load(), Echo: c.echo.Load(), Up: c.up.Load(), Down: c.down.Load()}
}
func (c *counters) active(network string) *atomic.Int64 {
	switch network {
	case "tcp":
		return &c.tcp
	case "udp":
		return &c.udp
	default:
		return &c.echo
	}
}
func (c *trackedConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	c.owner.traffic.down.Add(uint64(n))
	return n, err
}
func (c *trackedConn) Write(p []byte) (int, error) {
	n, err := c.Conn.Write(p)
	c.owner.traffic.up.Add(uint64(n))
	return n, err
}

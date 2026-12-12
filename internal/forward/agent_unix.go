//go:build !windows

package forward

import (
	"context"
	"net"
	"os"
)

func agentAddress(required bool) string { return os.Getenv("SSH_AUTH_SOCK") }
func dialAgent(ctx context.Context, address string) (net.Conn, error) {
	return (&net.Dialer{}).DialContext(ctx, "unix", address)
}

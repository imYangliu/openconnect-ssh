package forward

import (
	"context"
	"net"
	"os"
	"strings"
	"time"

	"github.com/Microsoft/go-winio"
)

func agentAddress(required bool) string {
	if address, set := os.LookupEnv("SSH_AUTH_SOCK"); set {
		return address
	}
	if required {
		return "\\\\.\\pipe\\openssh-ssh-agent"
	}
	return ""
}

func dialAgent(ctx context.Context, address string) (net.Conn, error) {
	if strings.HasPrefix(strings.ToLower(address), "\\\\.\\pipe\\") {
		agentCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		return winio.DialPipeContext(agentCtx, address)
	}
	return (&net.Dialer{}).DialContext(ctx, "unix", address)
}

package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"time"

	"github.com/imyangliu/openconnect-ssh/internal/config"
	"github.com/imyangliu/openconnect-ssh/internal/routing"
	"github.com/imyangliu/openconnect-ssh/internal/vpn"
)

var profileActions = map[string]string{"connect": "resume", "disconnect": "pause", "reconnect": "reconnect"}

// Control changes a single profile. "connect" in the original wire protocol
// means a stream, so the management operation uses a distinct action.
func Control(ctx context.Context, c config.Config, action, name string) error {
	wire, ok := profileActions[action]
	if !ok {
		return errors.New("invalid profile action")
	}
	if _, ok = c.Profiles[name]; !ok || name == "direct" {
		return fmt.Errorf("unknown VPN profile %q", name)
	}
	conn, reply, err := RequestControl(ctx, c, Request{Action: wire, Request: routing.Request{Via: name}})
	if conn != nil {
		conn.Close()
	}
	if reply.Error == "unknown action" {
		return errors.New("old OCH service; restart with the current build")
	}
	if reply.Code == "login_required" {
		return fmt.Errorf("VPN authentication required; run och login --via %q", name)
	}
	return err
}
func (d *daemon) profileControl(ctx context.Context, conn net.Conn, request Request) {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	var err error
	switch request.Action {
	case "resume":
		err = d.sessions.Connect(ctx, request.Via)
	case "pause":
		err = d.sessions.Disconnect(ctx, request.Via)
	case "reconnect":
		err = d.sessions.Reconnect(ctx, request.Via)
	}
	reply := Reply{}
	if err != nil {
		code, _ := vpn.LoginFailureDetails(err)
		switch {
		case errors.Is(err, vpn.ErrOffline):
			code = "offline"
			reply.Error = vpn.ErrOffline.Error()
		case errors.Is(err, vpn.ErrLoginRequired):
			reply.Error = "VPN authentication required"
		case errors.Is(err, context.DeadlineExceeded):
			reply.Error = "VPN connection timed out"
		default:
			reply.Error = "VPN operation failed; check och status and och doctor"
		}
		reply.Code = code
	}
	json.NewEncoder(conn).Encode(reply)
}

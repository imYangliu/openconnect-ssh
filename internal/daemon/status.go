package daemon

import (
	"context"
	"time"

	"github.com/imyangliu/openconnect-ssh/internal/buildinfo"
	"github.com/imyangliu/openconnect-ssh/internal/config"
	"github.com/imyangliu/openconnect-ssh/internal/vpn"
)

// Status returns a single snapshot, including compatibility with v0.0.3.
func Status(ctx context.Context, c config.Config) (Reply, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	conn, r, err := RequestControl(ctx, c, Request{Action: "status", ConfigDigest: c.RuntimeDigest()})
	if conn != nil {
		conn.Close()
	}
	if err != nil {
		return Reply{}, err
	}
	r.VersionMismatch = r.Version != "" && r.Version != buildinfo.Version
	if r.VersionMismatch {
		r.CLIVersion = buildinfo.Version
	}
	if r.Details == nil {
		r.Details = make(map[string]vpn.SessionInfo, len(r.Profiles))
		for name, state := range r.Profiles {
			r.Details[name] = vpn.SessionInfo{State: state, Protocol: c.Profiles[name].Protocol}
		}
	}
	return r, nil
}

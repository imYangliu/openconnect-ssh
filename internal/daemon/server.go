package daemon

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"sync"
	"time"

	"github.com/imyangliu/openconnect-ssh/internal/buildinfo"
	"github.com/imyangliu/openconnect-ssh/internal/config"
	"github.com/imyangliu/openconnect-ssh/internal/diagnostic"
	"github.com/imyangliu/openconnect-ssh/internal/ipc"
	"github.com/imyangliu/openconnect-ssh/internal/proxy"
	"github.com/imyangliu/openconnect-ssh/internal/routing"
	"github.com/imyangliu/openconnect-ssh/internal/vpn"
)

type Reply struct {
	ConfigStale     *bool                      `json:"config_stale,omitempty"`
	VersionMismatch bool                       `json:"version_mismatch,omitempty"`
	CLIVersion      string                     `json:"cli_version,omitempty"`
	Version         string                     `json:"version,omitempty"`
	Started         time.Time                  `json:"started_at,omitzero"`
	Details         map[string]vpn.SessionInfo `json:"details,omitempty"`

	Code          string             `json:"code,omitempty"`
	TCPingVersion int                `json:"tcping_version,omitempty"`
	TCPing        *TCPingResult      `json:"tcping,omitempty"`
	PingVersion   int                `json:"ping_version,omitempty"`
	Ping          *vpn.PingResult    `json:"ping,omitempty"`
	Error         string             `json:"error,omitempty"`
	Diagnostic    *diagnostic.Report `json:"diagnostic,omitempty"`
	Profiles      map[string]string  `json:"profiles,omitempty"`
	Listeners     map[string]string  `json:"listeners,omitempty"`
}
type daemon struct {
	configDigest string
	started      time.Time
	router       *routing.Router
	sessions     *vpn.Manager
	cancel       context.CancelFunc
	mu           sync.Mutex
	listeners    []listenerBinding
	active       map[net.Conn]struct{}
	wg           sync.WaitGroup
}

type listenerBinding struct {
	net.Listener
	via string
}

func Serve(ctx context.Context, c config.Config, factory vpn.Factory, ready func(map[string]string)) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	sessions := vpn.NewManager(ctx, c.Profiles, factory)
	defer sessions.Close()
	d := &daemon{configDigest: c.RuntimeDigest(), started: time.Now().UTC(), sessions: sessions, cancel: cancel, active: make(map[net.Conn]struct{})}
	d.router = routing.New(c, sessions)
	go watchNetwork(ctx, sessions.NetworkChanged)
	control, release, err := ipc.Listen(c.Socket)
	if err != nil {
		return err
	}
	d.listeners = append(d.listeners, listenerBinding{Listener: control})
	defer func() {
		for _, l := range d.listeners {
			l.Close()
		}
		release()
	}()
	addresses := make(map[string]string)
	for name, l := range c.Listeners {
		listener, err := net.Listen("tcp", l.Listen)
		if err != nil {
			return fmt.Errorf("listener %s: %w", name, err)
		}
		d.listeners = append(d.listeners, listenerBinding{Listener: listener, via: l.Via})
		addresses[name] = listener.Addr().String()
	}
	stopEvents := observeEvents(c.Socket, sessions)
	defer stopEvents()
	d.wg.Add(1)
	go d.accept(ctx, control, func(c net.Conn) { d.handleControl(ctx, c, addresses) })
	mixed := proxy.NewHandler(sessions)
	for _, listener := range d.listeners[1:] {
		d.wg.Add(1)
		go d.accept(ctx, listener.Listener, func(conn net.Conn) { mixed.HandleMixed(ctx, conn, listener.via) })
	}
	if ready != nil {
		ready(addresses)
	}
	<-ctx.Done()
	for _, l := range d.listeners {
		l.Close()
	}
	d.mu.Lock()
	for conn := range d.active {
		conn.Close()
	}
	d.mu.Unlock()
	sessions.Close()
	d.wg.Wait()
	return nil
}
func (d *daemon) accept(ctx context.Context, listener net.Listener, handler func(net.Conn)) {
	defer d.wg.Done()
	for {
		conn, err := proxy.Accept(ctx, listener)
		if err != nil {
			return
		}
		d.mu.Lock()
		if ctx.Err() != nil {
			d.mu.Unlock()
			conn.Close()
			return
		}
		d.active[conn] = struct{}{}
		d.wg.Add(1)
		d.mu.Unlock()
		go func() {
			defer d.wg.Done()
			defer conn.Close()
			defer func() { d.mu.Lock(); delete(d.active, conn); d.mu.Unlock() }()
			handler(conn)
		}()
	}
}
func (d *daemon) handleControl(ctx context.Context, conn net.Conn, addresses map[string]string) {
	conn.SetDeadline(time.Now().Add(65 * time.Second))
	reader := bufio.NewReaderSize(conn, 16*1024)
	line, err := reader.ReadSlice('\n')
	if err != nil {
		return
	}
	var request Request
	if err = json.Unmarshal(line, &request); err != nil {
		json.NewEncoder(conn).Encode(Reply{Error: "invalid request"})
		return
	}
	reply := Reply{}
	switch request.Action {
	case "tcping":
		d.handleTCPing(ctx, conn, reader, request)
	case "ping":
		d.handlePing(ctx, conn, reader, request)
	case "diagnose":
		// A diagnostic exchange has no payload after the request.
		probeCtx, cancel := context.WithCancel(ctx)
		defer cancel()
		go func() { reader.ReadByte(); cancel() }()
		result := d.diagnose(probeCtx, request)
		json.NewEncoder(conn).Encode(Reply{Diagnostic: &result})
	case "login":
		d.handleLogin(ctx, conn, reader, request.Via, request.Fresh)
	case "resume", "pause", "reconnect":
		d.profileControl(ctx, conn, request)
	case "ensure":
		ensureCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
		defer cancel()
		if err := d.sessions.Ensure(ensureCtx, request.Via); err != nil {
			reply.Error = err.Error()
		}
		json.NewEncoder(conn).Encode(reply)
	case "logout":
		if err := d.sessions.Logout(ctx, request.Via); err != nil {
			reply.Error = err.Error()
		}
		json.NewEncoder(conn).Encode(reply)
	case "status":
		reply.Version = buildinfo.Version
		if request.ConfigDigest != "" {
			stale := request.ConfigDigest != d.configDigest
			reply.ConfigStale = &stale
		}
		reply.Started = d.started
		reply.Details = d.sessions.Snapshot()
		reply.Profiles = make(map[string]string, len(reply.Details))
		for name, p := range reply.Details {
			reply.Profiles[name] = p.State
		}
		reply.Listeners = addresses
		json.NewEncoder(conn).Encode(reply)
	case "stop":
		json.NewEncoder(conn).Encode(reply)
		d.cancel()
	case "connect":
		dialCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
		defer cancel()
		remote, err := d.router.Dial(dialCtx, request.Request)
		if err != nil {
			json.NewEncoder(conn).Encode(Reply{Error: err.Error()})
			return
		}
		defer remote.Close()
		if err = json.NewEncoder(conn).Encode(reply); err != nil {
			return
		}
		conn.SetDeadline(time.Time{})
		proxy.Relay(ctx, proxy.Buffered(conn, reader), remote)
	default:
		json.NewEncoder(conn).Encode(Reply{Error: "unknown action"})
	}
}

type Request struct {
	ConfigDigest string        `json:"config_digest,omitempty"`
	Fresh        bool          `json:"fresh,omitempty"`
	Action       string        `json:"action"`
	PingSequence int           `json:"ping_sequence,omitempty"`
	Timeout      time.Duration `json:"timeout,omitempty"`
	routing.Request
}

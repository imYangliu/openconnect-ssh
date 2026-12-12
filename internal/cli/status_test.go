package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"github.com/imyangliu/openconnect-ssh/internal/config"
	"github.com/imyangliu/openconnect-ssh/internal/daemon"
	"github.com/imyangliu/openconnect-ssh/internal/vpn"
	"net"
	"strings"
	"testing"
	"time"
)

func TestStatusTextJSONAndWatch(t *testing.T) {
	_, path := cliPingConfig(t, func(context.Context, string, string) (net.Conn, error) {
		t.Fatal("status dialed a target")
		return nil, nil
	})
	for _, tc := range []struct {
		args     []string
		terminal bool
		count    int
	}{
		{nil, true, 0}, {nil, false, 1}, {[]string{"--text"}, false, 0}, {[]string{"--json"}, true, 1},
		{[]string{"--json", "--watch", "--interval", "250ms", "--count", "2"}, true, 2},
	} {
		var out bytes.Buffer
		args := append([]string{"--config", path}, tc.args...)
		if e := statusCommand(t.Context(), args, &out, tc.terminal); e != nil {
			t.Fatal(e)
		}
		if tc.count == 0 {
			if !strings.Contains(out.String(), "PROFILE") || !strings.Contains(out.String(), "campus") || !strings.Contains(out.String(), "idle") {
				t.Fatal(out.String())
			}
			continue
		}
		lines := strings.Split(strings.TrimSpace(out.String()), "\n")
		if len(lines) != tc.count {
			t.Fatal(lines)
		}
		for _, line := range lines {
			var r daemon.Reply
			if json.Unmarshal([]byte(line), &r) != nil || r.Profiles["campus"] != "idle" || r.Details["campus"].Protocol != "anyconnect" || r.Started.IsZero() {
				t.Fatal(line)
			}
		}
	}
}
func TestStatusRatesAndProfilePrivacy(t *testing.T) {
	now := time.Now()
	prev := daemon.Reply{Started: now, Details: map[string]vpn.SessionInfo{"one": {Traffic: vpn.Traffic{Up: 1}}}}
	cur := daemon.Reply{Started: now, Details: map[string]vpn.SessionInfo{"one": {State: "login_required", Traffic: vpn.Traffic{Up: 2049}}}}
	first := formatStatus(cur, prev, now, 2*time.Second, "fixture.yaml")
	if !strings.Contains(first, "1.0 KiB/s") || !strings.Contains(first, "login --config") {
		t.Fatal(first)
	}
	cur.Started = now.Add(time.Second)
	if strings.Contains(formatStatus(cur, prev, now, time.Second, "fixture.yaml"), "/s)") {
		t.Fatal("mixed two daemon lifetimes")
	}
	p := config.Profile{Server: "https://secret:secret@vpn.invalid/path?ticket=secret", Username: "secret", PasswordEnv: "secret", AuthStateFile: "secret"}
	data, _ := json.Marshal(summarizeProfiles(config.Config{Profiles: map[string]config.Profile{"one": p}}, daemon.Reply{}, ""))
	if bytes.Contains(data, []byte("secret")) {
		t.Fatal("profile leaked private fields")
	}
}

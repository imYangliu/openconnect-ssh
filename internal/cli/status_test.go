package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"github.com/imyangliu/openconnect-ssh/internal/config"
	"github.com/imyangliu/openconnect-ssh/internal/daemon"
	"github.com/imyangliu/openconnect-ssh/internal/vpn"
	"net"
	"os"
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

type snapshotWriter func([]byte) (int, error)

func (f snapshotWriter) Write(data []byte) (int, error) { return f(data) }

func TestStatusWatchAndDoctorTrackSavedSettings(t *testing.T) {
	c, path := cliPingConfig(t, func(context.Context, string, string) (net.Conn, error) { t.Error("unexpected dial"); return nil, nil })
	saved, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	changed := bytes.ReplaceAll(saved, []byte("vpn.invalid"), []byte("other.invalid"))
	count := 0
	out := snapshotWriter(func(data []byte) (int, error) {
		var r daemon.Reply
		if err := json.Unmarshal(data, &r); err != nil {
			t.Fatal(err)
		}
		if r.ConfigStale == nil || *r.ConfigStale != (count == 1) || r.VersionMismatch || bytes.Contains(data, []byte(c.RuntimeDigest())) || bytes.Contains(data, []byte("config_digest")) {
			t.Fatalf("snapshot %d: %s", count, data)
		}
		count++
		if count == 1 {
			return len(data), os.WriteFile(path, changed, 0600)
		}
		if count == 2 {
			var buf bytes.Buffer
			if err := runDoctor(t.Context(), path, &buf, doctorOptions{json: true, timeout: 3 * time.Second}); err != nil || !strings.Contains(buf.String(), "\"code\":\"config_stale\"") || !strings.Contains(buf.String(), "\"ok\":true") {
				t.Fatal(err, buf.String())
			}
			buf.Reset()
			if err := profileCommand(t.Context(), []string{"show", "campus", "--config", path}, &buf); err != nil || !strings.Contains(buf.String(), "config_stale") || !strings.Contains(buf.String(), "other.invalid") {
				t.Fatal(err, buf.String())
			}
			return len(data), os.WriteFile(path, saved, 0600)
		}
		return len(data), nil
	})
	if err := statusCommand(t.Context(), []string{"--json", "--watch", "--interval", "250ms", "--count", "3", "--config", path}, out, false); err != nil || count != 3 {
		t.Fatal(count, err)
	}
}

func TestStaleProfileUsesSavedListenerAndWarns(t *testing.T) {
	c := config.Config{Profiles: map[string]config.Profile{"one": {}}, Listeners: map[string]config.Listener{"mixed": {Via: "one", Listen: "127.0.0.1:0"}}}
	stale := true
	r := daemon.Reply{ConfigStale: &stale, Version: "old", CLIVersion: "new", VersionMismatch: true, Listeners: map[string]string{"mixed": "127.0.0.1:1234"}}
	row := summarizeProfiles(c, r, "one")[0]
	if !row.VersionMismatch || row.ConfigStale == nil || !*row.ConfigStale || row.Listeners[0] != "127.0.0.1:0" {
		t.Fatal(row)
	}
	s := formatStatus(r, daemon.Reply{}, time.Now(), 0, "c.yaml")
	if !strings.Contains(s, "version_mismatch") || !strings.Contains(s, "config_stale") {
		t.Fatal(s)
	}
}

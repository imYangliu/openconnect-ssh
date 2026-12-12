package desktop

import (
	"bytes"
	"image/png"
	"strings"
	"testing"

	"github.com/imyangliu/openconnect-ssh/internal/buildinfo"
	"github.com/imyangliu/openconnect-ssh/internal/daemon"
	"github.com/imyangliu/openconnect-ssh/internal/vpn"
)

func find(items []Item, action Action) bool {
	for _, i := range items {
		if i.Action == action || find(i.Children, action) {
			return true
		}
	}
	return false
}
func TestMenuKeepsProfilesAndStartupSeparate(t *testing.T) {
	demo := demoView()
	if demo.State != "login_required" {
		t.Fatal(demo.State)
	}
	for _, want := range []Action{{"login", "Lab"}, {"fresh", "Campus"}, {"disconnect", "Campus"}, {"copy", "127.0.0.1:10808"}, {"autostart", "on"}, {"quit", ""}} {
		if !find(demo.Items, want) {
			t.Fatal("missing menu operation", want)
		}
	}
	if find(demo.Items, Action{"disconnect", "Lab"}) || find(demo.Items, Action{"stop", ""}) {
		t.Fatal("action affects wrong session")
	}
	single := snapshot{running: true, configOK: true, reply: daemon.Reply{Version: buildinfo.Version}, profiles: map[string]vpn.SessionInfo{"abc": {State: "disconnected"}}}
	menu := render(single)
	if !find(menu.Items, Action{"connect", "abc"}) || menu.State != "disconnected" {
		t.Fatal(menu)
	}
	single.running = false
	if !find(render(single).Items, Action{"start", ""}) {
		t.Fatal("missing start")
	}
	if !find(render(snapshot{}).Items, Action{"setup", ""}) {
		t.Fatal("missing first run wizard")
	}
}
func TestLoginNotificationOncePerExpiry(t *testing.T) {
	n := notices{}
	s := snapshot{running: true, profiles: map[string]vpn.SessionInfo{"campus": {State: "login_required"}}}
	messages := n.changed(s)
	if len(messages) != 1 || !strings.Contains(messages[0], "campus") {
		t.Fatal(messages)
	}
	if len(n.changed(s)) != 0 {
		t.Fatal("duplicate notification")
	}
	s.running = false
	n.changed(s)
	s.running = true
	if len(n.changed(s)) != 0 {
		t.Fatal("daemon restart repeated notification")
	}
	s.profiles["campus"] = vpn.SessionInfo{State: "ready"}
	n.changed(s)
	s.profiles["campus"] = vpn.SessionInfo{State: "login_required"}
	if len(n.changed(s)) != 1 {
		t.Fatal("new expiry suppressed")
	}
}
func TestStateIcons(t *testing.T) {
	seen := map[string]bool{}
	for _, state := range []string{"ready", "offline", "failed", "idle"} {
		data := IconPNG(state, 32)
		icon, err := png.Decode(bytes.NewReader(data))
		if err != nil || icon.Bounds().Dx() != 32 || seen[string(data)] {
			t.Fatal(state, err)
		}
		seen[string(data)] = true
	}
}

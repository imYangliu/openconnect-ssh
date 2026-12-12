// Package desktop is a presentation layer over the same IPC and commands as
// the CLI. Closing it never tears down the daemon or a VPN session.
package desktop

import (
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/imyangliu/openconnect-ssh/internal/buildinfo"
	"github.com/imyangliu/openconnect-ssh/internal/daemon"
	"github.com/imyangliu/openconnect-ssh/internal/vpn"
)

type Action struct{ Kind, Value string }
type Item struct {
	Title    string
	Action   Action
	Children []Item
	Checked  bool
	Disabled bool
}
type View struct {
	State string
	Tip   string
	Items []Item
}
type snapshot struct {
	configOK, running, autostart bool
	startupErr                   bool
	reply                        daemon.Reply
	profiles                     map[string]vpn.SessionInfo
	busy                         string
}

func safe(s string) string {
	return strings.Map(func(ch rune) rune {
		if unicode.IsControl(ch) || unicode.In(ch, unicode.Bidi_Control) {
			return '�'
		}
		return ch
	}, s)
}
func names[T any](v map[string]T) []string {
	out := make([]string, 0, len(v))
	for n := range v {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}
func line(s string) Item                 { return Item{Title: s, Disabled: true} }
func command(text, op, name string) Item { return Item{Title: text, Action: Action{op, name}} }
func amount(n uint64) string {
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	v := float64(n)
	for _, unit := range []string{"KiB", "MiB", "GiB", "TiB", "PiB", "EiB"} {
		v /= 1024
		if v < 1024 {
			return fmt.Sprintf("%.1f %s", v, unit)
		}
	}
	return "—"
}
func localized(state string) string {
	if s, ok := map[string]string{
		"idle": "空闲", "connected": "已连接", "ready": "已连接", "disconnected": "已暂停", "logged_out": "已退出登录",
		"connecting": "连接中", "reconnecting": "重新连接中", "disconnecting": "断开中", "offline": "网络离线",
		"login_required": "需要登录", "failed": "连接异常", "stopped": "后台未启动", "unconfigured": "尚未配置", "unavailable": "后台不可用",
	}[state]; ok {
		return s
	}
	return "未知"
}
func severity(s string) int {
	switch s {
	case "login_required":
		return 5
	case "failed", "offline", "unavailable":
		return 4
	case "connecting", "reconnecting", "disconnecting":
		return 3
	case "ready":
		return 2
	case "disconnected", "logged_out":
		return 1
	default:
		return 0
	}
}
func profileMenu(name string, p vpn.SessionInfo, running bool) []Item {
	state := p.State
	busy := state == "connecting" || state == "disconnecting"
	active := running && (state == "ready" || state == "reconnecting" || state == "offline" || state == "connecting")
	t := p.Traffic
	items := []Item{
		line(fmt.Sprintf("%s    ·    %d 个连接", p.Protocol, t.Active())),
		line("↑ " + amount(t.Up) + "      ↓ " + amount(t.Down)),
	}
	if active {
		items = append(items, command("断开并暂停", "disconnect", name))
		if !busy {
			items = append(items, command("重新连接", "reconnect", name))
		}
	} else if !busy && state != "login_required" && state != "logged_out" {
		items = append(items, command("连接", "connect", name))
	}
	if !busy {
		if state == "ready" {
			items = append(items, command("重新认证…", "fresh", name))
		} else {
			items = append(items, command("登录认证…", "login", name))
		}
	}
	return items
}

func render(s snapshot) View {
	v := View{State: "idle"}
	add := func(items ...Item) { v.Items = append(v.Items, items...) }
	var active int
	for _, profile := range s.profiles {
		if profile.State == "ready" {
			active++
		}
		if severity(profile.State) > severity(v.State) {
			v.State = profile.State
		}
	}
	if !s.running {
		v.State = "stopped"
	}
	if !s.configOK {
		v.State = "unconfigured"
	}
	v.Tip = "OCH  ·  " + localized(v.State)
	if len(s.profiles) > 1 {
		v.Tip += fmt.Sprintf("  ·  %d/%d", active, len(s.profiles))
	}
	add(line("OCH    " + buildinfo.Version + "    ·    " + localized(v.State)))
	if s.busy != "" {
		add(line(s.busy))
	}
	if !s.configOK {
		add(command("运行配置向导…", "setup", ""))
	} else {
		if s.running && s.reply.Version != buildinfo.Version {
			add(line("后台版本不同，建议先重启后台"))
		}
		if !s.running {
			add(command("启动后台", "start", ""))
		}
		for _, name := range names(s.profiles) {
			p := s.profiles[name]
			label := safe(name) + "    ·    " + localized(p.State)
			actions := profileMenu(name, p, s.running)
			if len(s.profiles) == 1 {
				add(Item{}, line(label))
				add(actions...)
			} else {
				add(Item{Title: label, Children: actions})
			}
		}
		if len(s.reply.Listeners) > 0 {
			add(Item{})
			for _, key := range names(s.reply.Listeners) {
				address := s.reply.Listeners[key]
				add(command("复制代理地址    "+safe(key)+"    "+safe(address), "copy", address))
			}
		}
		add(Item{}, command("打开配置文件", "config", ""), command("打开事件日志", "log", ""))
	}
	if s.startupErr {
		add(line("无法查询登录启动设置"))
	} else {
		toggle := command("登录时启动托盘", "autostart", "")
		toggle.Checked = s.autostart
		if s.autostart {
			toggle.Action.Value = "off"
		} else {
			toggle.Action.Value = "on"
		}
		add(toggle)
	}
	add(Item{}, command("退出托盘（保留后台）", "quit", ""))
	return v
}

type notices map[string]bool

func (n notices) changed(s snapshot) []string {
	if !s.running {
		return nil
	}
	var messages []string
	for _, key := range names(s.profiles) {
		state := s.profiles[key].State
		if state == "login_required" && !n[key] {
			messages = append(messages, safe(key)+" 的认证已过期或缺失，请在菜单中重新登录。")
			n[key] = true
		} else if state == "ready" || state == "logged_out" || state == "disconnected" {
			delete(n, key)
		}
	}
	return messages
}

func demoView() View {
	return render(snapshot{configOK: true, running: true, reply: daemon.Reply{Version: buildinfo.Version, Listeners: map[string]string{"campus": "127.0.0.1:10808"}}, profiles: map[string]vpn.SessionInfo{
		"Campus": {Protocol: "atrust", State: "ready", Since: time.Now(), Traffic: vpn.Traffic{TCP: 3, Up: 32768, Down: 515000}},
		"Lab":    {Protocol: "anyconnect", State: "login_required"},
	}})
}

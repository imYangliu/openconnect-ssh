//go:build windows || darwin

package desktop

import (
	"context"
	"errors"
	"flag"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	"github.com/imyangliu/openconnect-ssh/internal/config"
	"github.com/imyangliu/openconnect-ssh/internal/daemon"
	"github.com/imyangliu/openconnect-ssh/internal/journal"
	"github.com/imyangliu/openconnect-ssh/internal/privatefs"
	"github.com/imyangliu/openconnect-ssh/internal/service"
	"github.com/imyangliu/openconnect-ssh/internal/vpn"
)

type app struct {
	path, cli, exe string
	ctx            context.Context
	mu             sync.RWMutex
	snapshot       snapshot
	messages       chan string
	refresh        chan struct{}
}

func Run(args []string) error {
	flags := flag.NewFlagSet("och-tray", flag.ContinueOnError)
	path := flags.String("config", config.DefaultPath(), "OCH YAML file")
	test := flags.Bool("self-test", false, "validate native icons and menus, then quit")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("unexpected arguments")
	}
	absolute, err := filepath.Abs(*path)
	if err != nil {
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	cli := "och"
	if runtime.GOOS == "windows" {
		cli += ".exe"
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a := &app{path: absolute, exe: exe, cli: filepath.Join(filepath.Dir(exe), cli), ctx: ctx, messages: make(chan string, 16), refresh: make(chan struct{}, 1)}
	if *test {
		return nativeRun(a, true)
	}
	dir := filepath.Join(filepath.Dir(config.DefaultPath()), "run")
	if err = privatefs.EnsureDir(dir); err != nil {
		return err
	}
	lock, err := privatefs.Lock(filepath.Join(dir, service.Label(absolute)+".tray.lock"))
	if errors.Is(err, privatefs.ErrBusy) {
		return nil
	}
	if err != nil {
		return err
	}
	defer lock.Close()
	go a.monitor()
	return nativeRun(a, false)
}

func (a *app) view() View {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return render(a.snapshot)
}

func (a *app) message(text string) {
	select {
	case a.messages <- text:
	default:
	}
}

func (a *app) monitor() {
	notices := make(notices)
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	var startup, unknown bool
	refreshStartup := true
	for {
		if refreshStartup {
			on, err := service.TrayInstalled(a.ctx, a.exe, a.path)
			startup, unknown = on, err != nil
			refreshStartup = false
		}
		s := snapshot{autostart: startup, startupErr: unknown, profiles: make(map[string]vpn.SessionInfo)}
		c, err := config.Load(a.path)
		if err == nil {
			s.configOK = true
			s.reply, err = daemon.Status(a.ctx, c)
			s.running = err == nil
			for name, p := range c.Profiles {
				info, ok := s.reply.Details[name]
				if !ok {
					info = vpn.SessionInfo{Protocol: p.Protocol, State: "stopped"}
				}
				s.profiles[name] = info
			}
		}
		a.mu.Lock()
		s.busy = a.snapshot.busy
		a.snapshot = s
		a.mu.Unlock()
		for _, msg := range notices.changed(s) {
			a.message(msg)
		}
		select {
		case <-a.ctx.Done():
			return
		case <-tick.C:
		case <-a.refresh:
			refreshStartup = true
		}
	}
}

func (a *app) dispatch(action Action) {
	if action.Kind == "" {
		return
	}
	a.mu.Lock()
	if a.snapshot.busy != "" {
		a.mu.Unlock()
		a.message("请等待上一个操作完成。")
		return
	}
	a.snapshot.busy = "操作进行中…"
	a.mu.Unlock()
	go func() {
		err := a.execute(action)
		a.mu.Lock()
		a.snapshot.busy = ""
		a.mu.Unlock()
		if err != nil {
			a.message("操作未完成，请运行 och doctor 检查配置和登录状态。")
		}
		select {
		case a.refresh <- struct{}{}:
		default:
		}
	}()
}

func (a *app) execute(cmd Action) error {
	ctx, cancel := context.WithTimeout(a.ctx, 65*time.Second)
	defer cancel()
	switch cmd.Kind {
	case "autostart":
		return service.SetTrayStartup(ctx, a.exe, a.path, cmd.Value == "on")
	case "config":
		return openText(a.path)
	case "setup":
		return runCLI(a.cli, []string{"setup", "--config", a.path}, true)
	}
	cfg, err := config.Load(a.path)
	if err != nil {
		return err
	}
	if cmd.Kind == "log" {
		return openText(journal.Path(cfg.Socket))
	}
	if cmd.Kind == "start" {
		return service.StartManaged(ctx, a.cli, a.path, cfg)
	}
	p, ok := cfg.Profiles[cmd.Value]
	if !ok {
		return errors.New("profile changed")
	}
	if cmd.Kind == "disconnect" {
		return daemon.Control(ctx, cfg, cmd.Kind, cmd.Value)
	}
	if !service.IsRunning(ctx, cfg) {
		if err = service.StartManaged(ctx, a.cli, a.path, cfg); err != nil {
			return err
		}
	}
	switch cmd.Kind {
	case "connect", "reconnect":
		err = daemon.Control(ctx, cfg, cmd.Kind, cmd.Value)
		if err != nil {
			state, e := daemon.Status(ctx, cfg)
			if e == nil && state.Profiles[cmd.Value] == "login_required" {
				return nil
			}
		}
		return err
	case "login", "fresh":
		args := []string{"login", "--config", a.path, "--via", cmd.Value}
		if cmd.Kind == "fresh" {
			args = append(args, "--fresh")
		}
		return runCLI(a.cli, args, p.AuthType != "auth/cas")
	}
	return errors.New("unknown menu item")
}

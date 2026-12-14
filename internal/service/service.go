// Package service starts the user's Tunless daemon without privileged network changes.
package service

import (
	"context"
	"crypto/sha256"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/imyangliu/tunless/internal/config"
	"github.com/imyangliu/tunless/internal/daemon"
	"github.com/imyangliu/tunless/internal/journal"
	"github.com/imyangliu/tunless/internal/privatefs"
)

func IsRunning(ctx context.Context, c config.Config) bool {
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	conn, _, err := daemon.RequestControl(ctx, c, daemon.Request{Action: "status"})
	if conn != nil {
		conn.Close()
	}
	return err == nil
}
func Start(ctx context.Context, executable, configPath string, c config.Config) error {
	if IsRunning(ctx, c) {
		return nil
	}
	dir := filepath.Dir(c.Socket)
	if err := privatefs.EnsureDir(dir); err != nil {
		return fmt.Errorf("daemon runtime directory: %w", err)
	}
	lock, err := privatefs.Lock(c.Socket + ".start.lock")
	if errors.Is(err, privatefs.ErrBusy) {
		return WaitReady(ctx, c, 10*time.Second)
	}
	if err != nil {
		return fmt.Errorf("cannot open daemon startup lock: %w", err)
	}
	defer lock.Close()
	if IsRunning(ctx, c) {
		return nil
	}
	path := filepath.Join(dir, "service.log")
	if err = journal.Rotate(path, journal.MaxSize); err != nil {
		return err
	}
	log, err := privatefs.Append(path)
	if err != nil {
		return err
	}
	defer log.Close()

	cmd := exec.Command(executable, "serve", "--config", configPath)
	cmd.Stdin = nil
	cmd.Stdout = log
	cmd.Stderr = log
	configureChild(cmd)
	if err = cmd.Start(); err != nil {
		return errors.New("could not start Tunless service")
	}
	// Reap while setup is running; a successful daemon outlives this command.
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	deadline := time.NewTimer(10 * time.Second)
	defer deadline.Stop()
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			terminate(cmd, done)
			return ctx.Err()
		case <-deadline.C:
			terminate(cmd, done)
			return errors.New("Tunless service did not become ready; inspect runtime service.log")
		case <-done:
			return errors.New("Tunless service exited before becoming ready; inspect runtime service.log")
		case <-tick.C:
			if IsRunning(ctx, c) {
				return nil
			}
		}
	}
}
func WaitReady(ctx context.Context, c config.Config, timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	for {
		if IsRunning(ctx, c) {
			return nil
		}
		select {
		case <-ctx.Done():
			return errors.New("another service start did not become ready")
		case <-tick.C:
		}
	}
}
func Label(configPath string) string {
	sum := sha256.Sum256([]byte(configPath))
	return fmt.Sprintf("dev.tunless.%x", sum[:6])
}
func Definition(goos, home, executable, configPath string) (string, []byte, error) {
	if !filepath.IsAbs(executable) || !filepath.IsAbs(configPath) || strings.ContainsAny(executable+configPath, "\x00\r\n") {
		return "", nil, errors.New("service requires absolute single-line paths")
	}
	label := Label(configPath)
	switch goos {
	case "darwin":
		esc := func(s string) string { var b strings.Builder; xml.EscapeText(&b, []byte(s)); return b.String() }
		logs := filepath.Join(home, ".config", "tunless", "logs")
		text := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>Label</key><string>%s</string>
<key>ProgramArguments</key><array><string>%s</string><string>serve</string><string>--config</string><string>%s</string></array>
<key>RunAtLoad</key><true/><key>KeepAlive</key><dict><key>SuccessfulExit</key><false/></dict>
<key>ThrottleInterval</key><integer>30</integer><key>Umask</key><integer>63</integer>
<key>EnvironmentVariables</key><dict><key>HOME</key><string>%s</string></dict>
<key>StandardOutPath</key><string>%s</string><key>StandardErrorPath</key><string>%s</string>
</dict></plist>
`, esc(label), esc(executable), esc(configPath), esc(home), esc(filepath.Join(logs, label+".log")), esc(filepath.Join(logs, label+".log")))
		return filepath.Join(home, "Library", "LaunchAgents", label+".plist"), []byte(text), nil
	case "linux":
		quote := func(s string) string {
			return strconv.Quote(strings.ReplaceAll(strings.ReplaceAll(s, "%", "%%"), "$", "$$"))
		}
		text := fmt.Sprintf("[Unit]\nDescription=Tunless native VPN service\nAfter=network-online.target\n\n[Service]\nExecStart=%s serve --config %s\nRestart=on-failure\nRestartSec=5\nUMask=0077\n\n[Install]\nWantedBy=default.target\n", quote(executable), quote(configPath))
		return filepath.Join(home, ".config", "systemd", "user", label+".service"), []byte(text), nil
	default:
		return "", nil, errors.New("automatic user service installation supports macOS and Linux")
	}
}

func Stop(ctx context.Context, c config.Config) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	running := IsRunning(ctx, c)
	if running {
		conn, _, err := daemon.RequestControl(ctx, c, daemon.Request{Action: "stop"})
		if err != nil {
			return err
		}
		conn.Close()
	}
	for {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("waiting for Tunless shutdown: %w", err)
		}
		if !running {
			released, err := servingLockReleased(c.Socket)
			if released || err != nil {
				return err
			}
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("waiting for Tunless shutdown: %w", ctx.Err())
		case <-time.After(50 * time.Millisecond):
			running = IsRunning(ctx, c)
		}
	}
}

// Unix listeners close before sessions finish draining. The lock stays held
// through cleanup even if another client already requested the shutdown.
func servingLockReleased(socket string) (bool, error) {
	if runtime.GOOS == "windows" { // The exclusive named pipe has no serving lock.
		return true, nil
	}
	path := socket + ".lock"
	if _, err := os.Lstat(path); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return true, nil
		}
		return false, err
	}
	lock, err := privatefs.Lock(path)
	if errors.Is(err, privatefs.ErrBusy) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("checking Tunless serving lock: %w", err)
	}
	return true, lock.Close()
}

func Restart(ctx context.Context, exe, path string, c config.Config) error {
	if err := Stop(ctx, c); err != nil {
		return err
	}
	return StartManaged(ctx, exe, path, c)
}

//go:build !windows

package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"syscall"
	"time"

	"github.com/imyangliu/openconnect-ssh/internal/config"
	"github.com/imyangliu/openconnect-ssh/internal/privatefs"
)

func configureChild(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} }

func Install(ctx context.Context, executable, configPath string) error {
	c, err := config.Load(configPath)
	if err != nil {
		return err
	}
	if IsRunning(ctx, c) {
		return errors.New("service already running; stop it before installing a user service")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	path, data, err := Definition(runtime.GOOS, home, executable, configPath)
	if err != nil {
		return err
	}
	if _, err = os.Lstat(path); err == nil {
		return errors.New("user service definition already exists; update it explicitly instead of overwriting")
	} else if !os.IsNotExist(err) {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	if runtime.GOOS == "darwin" {
		logs := filepath.Join(home, ".config", "och", "logs")
		if err = os.MkdirAll(logs, 0700); err != nil {
			return err
		}
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	if _, err = f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	var commands [][]string
	if runtime.GOOS == "darwin" {
		commands = [][]string{{"launchctl", "bootstrap", fmt.Sprintf("gui/%d", os.Getuid()), path}}
	} else {
		commands = [][]string{{"systemctl", "--user", "daemon-reload"}, {"systemctl", "--user", "enable", "--now", Label(configPath) + ".service"}}
	}
	for _, args := range commands {
		cmd := exec.CommandContext(ctx, args[0], args[1:]...)
		if _, err = cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("user service registration failed; definition remains at %s", path)
		}
	}
	return nil
}

func terminate(cmd *exec.Cmd, done <-chan error) {
	_ = cmd.Process.Signal(syscall.SIGTERM)
	select {
	case <-done:
		return
	case <-time.After(2 * time.Second):
	}
	_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	select {
	case <-done:
	case <-time.After(2 * time.Second):
	}
}

func registered(exe, path string) (string, bool, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", false, err
	}
	file, want, err := Definition(runtime.GOOS, home, exe, path)
	if err != nil {
		return "", false, err
	}
	f, err := privatefs.Read(file)
	if errors.Is(err, os.ErrNotExist) {
		return file, false, nil
	}
	if err != nil {
		return file, false, err
	}
	defer f.Close()
	got, err := io.ReadAll(io.LimitReader(f, int64(len(want))+1))
	if err != nil {
		return file, false, err
	}
	if !bytes.Equal(got, want) {
		return file, false, errors.New("user service definition differs from this OCH installation; leaving it untouched")
	}
	return file, true, nil
}

func Installed(ctx context.Context, exe, path string) (bool, error) {
	_, ok, err := registered(exe, path)
	return ok, err
}

func StartManaged(ctx context.Context, exe, path string, c config.Config) error {
	if IsRunning(ctx, c) {
		return nil
	}
	_, ok, err := registered(exe, path)
	if err != nil {
		return err
	}
	if !ok {
		return Start(ctx, exe, path, c)
	}
	cmd := exec.CommandContext(ctx, "systemctl", "--user", "start", Label(path)+".service")
	if runtime.GOOS == "darwin" {
		cmd = exec.CommandContext(ctx, "launchctl", "kickstart", fmt.Sprintf("gui/%d/%s", os.Getuid(), Label(path)))
	}
	if err = cmd.Run(); err != nil {
		return fmt.Errorf("cannot start registered user service: %w", err)
	}
	return WaitReady(ctx, c, 10*time.Second)
}

func Uninstall(ctx context.Context, exe, path string) error {
	file, ok, err := registered(exe, path)
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("no OCH user service for this configuration")
	}
	cmd := exec.CommandContext(ctx, "systemctl", "--user", "disable", "--now", Label(path)+".service")
	if runtime.GOOS == "darwin" {
		cmd = exec.CommandContext(ctx, "launchctl", "bootout", fmt.Sprintf("gui/%d", os.Getuid()), file)
	}
	if err = cmd.Run(); err != nil {
		return fmt.Errorf("cannot unregister user service; definition preserved: %w", err)
	}
	if _, ok, err = registered(exe, path); err != nil || !ok {
		return errors.New("user service changed during uninstall")
	}
	if err = os.Remove(file); err != nil {
		return err
	}
	if runtime.GOOS == "linux" {
		return exec.CommandContext(ctx, "systemctl", "--user", "daemon-reload").Run()
	}
	return nil
}

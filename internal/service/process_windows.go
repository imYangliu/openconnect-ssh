package service

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"syscall"
	"time"

	"github.com/imyangliu/openconnect-ssh/internal/config"
	"github.com/imyangliu/openconnect-ssh/internal/daemon"
	"golang.org/x/sys/windows"
)

func configureChild(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW | windows.CREATE_NEW_PROCESS_GROUP}
}

func terminate(cmd *exec.Cmd, done <-chan error) {
	_ = cmd.Process.Kill()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
	}
}

// Install registers only an explicit request. The logon trigger runs under the
// same user as setup, so it can open the user's named pipe and DPAPI state.
func Install(ctx context.Context, executable, configPath string) error {
	c, err := config.Load(configPath)
	if err != nil {
		return err
	}
	task, err := newTask(executable, configPath)
	if err != nil {
		return err
	}
	if err = task.apply(ctx, taskCreate); err != nil {
		return fmt.Errorf("cannot register OCH logon task: %w", err)
	}
	if err = Start(ctx, executable, configPath, c); err != nil {
		return fmt.Errorf("logon task installed but startup failed: %w", err)
	}
	return nil
}

func Uninstall(ctx context.Context, executable, path string) error {
	task, err := newTask(executable, path)
	if err != nil {
		return err
	}
	return task.apply(ctx, taskDelete)
}

func Installed(ctx context.Context, executable, path string) (bool, error) {
	task, err := newTask(executable, path)
	if err != nil {
		return false, err
	}
	err = task.apply(ctx, taskQuery)
	if errors.Is(err, errTaskMissing) {
		return false, nil
	}
	return err == nil, err
}

func Restart(ctx context.Context, executable, path string, c config.Config) error {
	if IsRunning(ctx, c) {
		stopCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		conn, _, err := daemon.RequestControl(stopCtx, c, daemon.Request{Action: "stop"})
		if err != nil {
			return err
		}
		conn.Close()
		for IsRunning(stopCtx, c) {
			select {
			case <-stopCtx.Done():
				return errors.New("OCH is still shutting down")
			case <-time.After(50 * time.Millisecond):
			}
		}
		if err = stopCtx.Err(); err != nil {
			return err
		}
	}
	return Start(ctx, executable, path, c)
}

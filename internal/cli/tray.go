package cli

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

func launchTray(path string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	dir := filepath.Dir(exe)
	var targets []string
	switch runtime.GOOS {
	case "windows":
		targets = []string{filepath.Join(dir, "tunless-tray.exe")}
	case "darwin":
		targets = []string{filepath.Join(dir, "tunless-tray"), filepath.Join(dir, "..", "Tunless.app", "Contents", "MacOS", "tunless-tray")}
	default:
		return errors.New("the optional desktop menu is available on Windows and macOS")
	}
	for _, file := range targets {
		if info, e := os.Stat(file); e == nil && info.Mode().IsRegular() {
			cmd := exec.Command(file, "--config", path)
			if err = cmd.Start(); err != nil {
				return err
			}
			return cmd.Process.Release()
		}
	}
	return errors.New("cannot find tunless-tray; keep the desktop companion alongside the Tunless installation")
}

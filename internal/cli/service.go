package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"

	"github.com/imyangliu/openconnect-ssh/internal/config"
	"github.com/imyangliu/openconnect-ssh/internal/service"
)

const serviceHelp = `  och service install --config FILE          Register a user login service
  och service uninstall --config FILE        Remove automatic startup
  och service start|stop|restart             Manage the background service
  och service status [--json]                Check automatic startup and service status
`

func runService(ctx context.Context, action, path string, asJSON bool) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	switch action {
	case "uninstall":
		if err = service.Uninstall(ctx, exe, path); err != nil {
			return err
		}
		fmt.Println("OCH automatic startup removed.")
		return nil
	case "install":
		if err = service.Install(ctx, exe, path); err != nil {
			return err
		}
		fmt.Println("OCH user service installed and started.")
		return nil
	case "start", "stop", "restart", "status":
	default:
		return errors.New("use och service install, uninstall, start, stop, restart or status")
	}
	c, err := config.Load(path)
	if err != nil {
		return err
	}
	switch action {
	case "status":
		installed, err := service.Installed(ctx, exe, path)
		if err != nil {
			return err
		}
		running := service.IsRunning(ctx, c)
		if asJSON {
			return json.NewEncoder(os.Stdout).Encode(map[string]bool{"installed": installed, "running": running})
		}
		fmt.Printf("logon_task_installed=%t running=%t\n", installed, running)
		return nil
	case "stop":
		return service.Stop(ctx, c)
	case "restart":
		err = service.Restart(ctx, exe, path, c)
	default:
		err = service.StartManaged(ctx, exe, path, c)
	}
	if err == nil {
		fmt.Println("OCH service ready.")
	}
	return err
}

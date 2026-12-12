package cli

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/imyangliu/openconnect-ssh/internal/config"
	"github.com/imyangliu/openconnect-ssh/internal/service"
)

const serviceHelp = `  och service install --config FILE          Register this user's logon task and start
  och service uninstall --config FILE        Remove the logon task, keep the running service
  och service start|restart --config FILE    Start in the background or restart
  och service status --config FILE           Check the task and running service
`

func runService(ctx context.Context, action, path string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	switch action {
	case "uninstall":
		if err = service.Uninstall(ctx, exe, path); err != nil {
			return err
		}
		fmt.Println("OCH logon task removed. Use och stop to stop the current service.")
		return nil
	case "install":
		if err = service.Install(ctx, exe, path); err != nil {
			return err
		}
		fmt.Println("OCH logon task installed and service started.")
		return nil
	case "start", "restart", "status":
	default:
		return errors.New("use och service install, uninstall, start, restart or status")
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
		fmt.Printf("logon_task_installed=%t running=%t\n", installed, service.IsRunning(ctx, c))
		return nil
	case "restart":
		err = service.Restart(ctx, exe, path, c)
	default:
		err = service.Start(ctx, exe, path, c)
	}
	if err == nil {
		fmt.Println("OCH service ready.")
	}
	return err
}

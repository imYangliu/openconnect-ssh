//go:build !windows

package cli

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/imyangliu/openconnect-ssh/internal/config"
	"github.com/imyangliu/openconnect-ssh/internal/service"
)

const serviceHelp = "  och service install --config FILE          Install a user login service\n"

func runService(ctx context.Context, action, path string) error {
	if action != "install" {
		return errors.New("use och service install --config FILE")
	}
	c, err := config.Load(path)
	if err != nil {
		return err
	}
	if service.IsRunning(ctx, c) {
		return errors.New("service already running; stop it before installing a user service")
	}
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	if err = service.Install(ctx, executable, path); err != nil {
		return err
	}
	fmt.Fprintln(os.Stdout, "User login service installed")
	return nil
}

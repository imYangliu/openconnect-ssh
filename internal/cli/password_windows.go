package cli

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/imyangliu/openconnect-ssh/internal/winconsole"
)

func readPassword(ctx context.Context) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if !winconsole.IsConsole(os.Stdin) {
		return "", errors.New("password input requires an interactive Windows console")
	}
	fmt.Fprint(os.Stderr, "VPN password: ")
	defer fmt.Fprintln(os.Stderr)
	value, err := winconsole.Read(ctx, os.Stdin, true, 12*1024)
	if err != nil {
		return "", err
	}
	if value == "" {
		return "", errors.New("VPN password is empty")
	}
	return value, nil
}

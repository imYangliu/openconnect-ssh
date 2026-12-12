//go:build !windows

package testutil

import (
	"os"
	"os/exec"
)

func PrepareInterrupt(cmd *exec.Cmd) {}
func Interrupt(cmd *exec.Cmd) error  { return cmd.Process.Signal(os.Interrupt) }

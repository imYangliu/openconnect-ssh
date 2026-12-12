//go:build windows || darwin

package main

import (
	"fmt"
	"os"
	"runtime"

	"github.com/imyangliu/openconnect-ssh/internal/desktop"
)

// AppKit must be initialized on the process main thread.
func init() { runtime.LockOSThread() }

func main() {
	if err := desktop.Run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "och-tray:", err)
		os.Exit(1)
	}
}

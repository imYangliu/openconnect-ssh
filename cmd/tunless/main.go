package main

import (
	"fmt"
	"os"

	"github.com/imyangliu/tunless/internal/cli"
)

func main() {
	if err := cli.Run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "tunless:", err)
		os.Exit(1)
	}
}

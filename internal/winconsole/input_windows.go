// Package winconsole reads one Unicode line using Windows console editing.
package winconsole

import (
	"context"
	"errors"
	"os"
	"strings"
	"time"

	"golang.org/x/sys/windows"
)

func IsConsole(file *os.File) bool {
	var mode uint32
	return windows.GetConsoleMode(windows.Handle(file.Fd()), &mode) == nil
}

// Read uses the console's line editor for Unicode and backspace. Only one
// caller can own the console input mode at a time (the foreground CLI).
func Read(ctx context.Context, file *os.File, secret bool, limit int) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	h := windows.Handle(file.Fd())
	var saved uint32
	if err := windows.GetConsoleMode(h, &saved); err != nil {
		return "", errors.New("console input unavailable")
	}
	mode := saved | windows.ENABLE_LINE_INPUT | windows.ENABLE_PROCESSED_INPUT
	if secret {
		mode &^= windows.ENABLE_ECHO_INPUT
	}
	if err := windows.SetConsoleMode(h, mode); err != nil {
		return "", errors.New("could not configure console input")
	}
	defer windows.SetConsoleMode(h, saved)

	done := make(chan struct{})
	canceled := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		defer close(canceled)
		// Cancellation can race with entering the synchronous console read.
		for {
			_ = windows.CancelIoEx(h, nil)
			select {
			case <-done:
				return
			case <-time.After(20 * time.Millisecond):
			}
		}
	})
	defer func() {
		close(done)
		if !stop() {
			<-canceled
		}
	}()
	buf := make([]uint16, limit+2)
	defer clear(buf)
	var n uint32
	err := windows.ReadConsole(h, &buf[0], uint32(len(buf)), &n, nil)
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if err != nil || n == 0 {
		return "", errors.New("console input ended")
	}
	if buf[n-1] != '\n' && buf[n-1] != '\r' {
		return "", errors.New("console line too long")
	}
	text := strings.TrimRight(windows.UTF16ToString(buf[:n]), "\r\n")
	if len(text) > limit {
		return "", errors.New("console line too long")
	}
	return text, nil
}

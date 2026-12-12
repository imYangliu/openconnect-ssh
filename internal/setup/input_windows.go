package setup

import (
	"context"
	"io"
	"os"
	"time"

	"github.com/imyangliu/openconnect-ssh/internal/winconsole"
)

func readLine(ctx context.Context, input io.Reader) (string, error) {
	if f, ok := input.(*os.File); ok {
		if winconsole.IsConsole(f) {
			return winconsole.Read(ctx, f, false, 8192)
		}
		// Redirected stdin is useful for scripted, non-secret setup answers.
		done := make(chan struct{})
		stop := context.AfterFunc(ctx, func() { _ = f.SetReadDeadline(time.Now()); close(done) })
		defer func() {
			if !stop() {
				<-done
				_ = f.SetReadDeadline(time.Time{})
			}
		}()
	}
	return readStream(ctx, input, nil)
}

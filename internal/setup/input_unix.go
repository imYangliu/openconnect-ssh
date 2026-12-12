//go:build !windows

package setup

import (
	"context"
	"errors"
	"io"
	"os"

	"golang.org/x/sys/unix"
)

func readLine(ctx context.Context, input io.Reader) (string, error) {
	return readStream(ctx, input, func() error {
		for {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if f, ok := input.(*os.File); ok {
				descriptors := []unix.PollFd{{Fd: int32(f.Fd()), Events: unix.POLLIN}}
				_, err := unix.Poll(descriptors, 100)
				if errors.Is(err, unix.EINTR) {
					continue
				}
				if err != nil {
					return err
				}
				if descriptors[0].Revents&unix.POLLIN == 0 {
					if descriptors[0].Revents&(unix.POLLERR|unix.POLLHUP|unix.POLLNVAL) != 0 {
						return io.EOF
					}
					continue
				}
			}

			return nil
		}
	})
}

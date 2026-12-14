// Package ipc implements the private per-user control transport.
package ipc

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net"
	"path/filepath"
	"strings"
	"time"

	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"
)

func pipeIdentity(path string) (string, *windows.SID, error) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return "", nil, err
	}
	sid := user.User.Sid
	key := sha256.Sum256([]byte(sid.String() + "\x00" + strings.ToLower(filepath.Clean(path))))
	return fmt.Sprintf("\\\\.\\pipe\\tunless-%x", key[:20]), sid, nil
}

func Listen(path string) (net.Listener, func(), error) {
	name, sid, err := pipeIdentity(path)
	if err != nil {
		return nil, nil, err
	}
	// Only the current user may open this local pipe. Message mode supports half-close.
	s := sid.String()
	l, err := winio.ListenPipe(name, &winio.PipeConfig{SecurityDescriptor: "O:" + s + "D:P(A;;GA;;;" + s + ")", MessageMode: true, InputBufferSize: 65536, OutputBufferSize: 65536})
	return l, func() {}, err
}

func Dial(ctx context.Context, path string) (net.Conn, error) {
	name, sid, err := pipeIdentity(path)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	c, err := winio.DialPipeContext(ctx, name)
	if err != nil {
		return nil, err
	}
	// Verify the connected server before sending requests or authentication data.
	f, ok := c.(interface{ Fd() uintptr })
	if !ok {
		c.Close()
		return nil, errors.New("cannot inspect Tunless pipe")
	}
	sd, err := windows.GetSecurityInfo(windows.Handle(f.Fd()), windows.SE_KERNEL_OBJECT, windows.OWNER_SECURITY_INFORMATION)
	if err != nil {
		c.Close()
		return nil, err
	}
	owner, _, err := sd.Owner()
	if err != nil || owner == nil || !owner.Equals(sid) {
		c.Close()
		return nil, errors.New("Tunless pipe owner mismatch")
	}
	return c, nil
}

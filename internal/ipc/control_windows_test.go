package ipc

import (
	"context"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestPipeIdentityAndExclusiveOwner(t *testing.T) {
	path := filepath.Join(t.TempDir(), "windows 用户", "Run", "tunless.sock")
	name, me, err := pipeIdentity(path)
	if err != nil {
		t.Fatal(err)
	}
	same, _, err := pipeIdentity(filepath.ToSlash(strings.ToUpper(path)))
	if err != nil || same != name {
		t.Fatal("equivalent Windows paths must share the same pipe")
	}
	other, _, err := pipeIdentity(path + ".other")
	if err != nil || other == name || strings.Contains(name, "用户") {
		t.Fatal("unexpected pipe name")
	}
	l, release, err := Listen(path)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	defer l.Close()
	if second, free, e := Listen(path); e == nil {
		second.Close()
		free()
		t.Fatal("another daemon took the same pipe")
	}
	ctx, stop := context.WithTimeout(context.Background(), 3*time.Second)
	defer stop()
	closed := make(chan struct{})
	defer close(closed)
	go func() {
		c, e := l.Accept()
		if e == nil {
			defer c.Close()
			<-closed
		}
	}()
	c, err := Dial(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	h := windows.Handle(c.(interface{ Fd() uintptr }).Fd())
	sd, err := windows.GetSecurityInfo(h, windows.SE_KERNEL_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	owner, _, err := sd.Owner()
	if err != nil || owner == nil || !owner.Equals(me) {
		t.Fatal("wrong pipe owner")
	}
	acl, _, err := sd.DACL()
	if err != nil || acl == nil || acl.AceCount != 1 {
		t.Fatal("unexpected pipe ACL")
	}
	// SDDL may abbreviate a well-known SID. Check the sole allow ACE
	// directly instead of depending on its string representation.
	defer runtime.KeepAlive(sd)
	var ace *windows.ACCESS_ALLOWED_ACE
	if err := windows.GetAce(acl, 0, &ace); err != nil {
		t.Fatal(err)
	}
	if ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE ||
		!(*windows.SID)(unsafe.Pointer(&ace.SidStart)).Equals(me) {
		t.Fatal("pipe is not restricted to the current user")
	}
}

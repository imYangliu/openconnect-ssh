package winconsole

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"syscall"
	"testing"
	"time"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The child receives its own invisible console. Refuse to inject even test
// keystrokes unless this process is the console's only attached process.
func TestPrivateConsole(t *testing.T) {
	if os.Getenv("TUNLESS_TEST_PRIVATE_CONSOLE") != "1" {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestPrivateConsole$", "-test.v")
		cmd.Env = append(os.Environ(), "TUNLESS_TEST_PRIVATE_CONSOLE=1")
		cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("isolated console: %v %s", err, out)
		}
		return
	}
	kernel := windows.NewLazySystemDLL("kernel32.dll")
	var pid uint32
	count, _, _ := kernel.NewProc("GetConsoleProcessList").Call(uintptr(unsafe.Pointer(&pid)), 1)
	if count != 1 || pid != uint32(os.Getpid()) {
		t.Fatal("expected a dedicated test console")
	}
	f, err := os.OpenFile("CONIN$", os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if !IsConsole(f) {
		t.Fatal("missing console input")
	}
	h := windows.Handle(f.Fd())
	mode := func() uint32 {
		var m uint32
		if err := windows.GetConsoleMode(h, &m); err != nil {
			t.Fatal(err)
		}
		return m
	}
	original := mode()
	type keyEvent struct {
		event, pad             uint16
		down                   int32
		count, key, scan, char uint16
		state                  uint32
	}
	for _, secret := range []bool{false, true} {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		type result struct {
			text string
			err  error
		}
		done := make(chan result, 1)
		go func() { s, e := Read(ctx, f, secret, 8192); done <- result{s, e} }()
		for secret && mode()&windows.ENABLE_ECHO_INPUT != 0 {
			if ctx.Err() != nil {
				t.Fatal("console echo was never disabled")
			}
			time.Sleep(time.Millisecond)
		}
		var input []keyEvent
		for _, ch := range utf16.Encode([]rune("测试-XYZ\r")) {
			evt := keyEvent{event: 1, down: 1, count: 1, char: ch}
			if ch == '\r' {
				evt.key = 13
			}
			input = append(input, evt)
		}
		var written uint32
		ok, _, e := kernel.NewProc("WriteConsoleInputW").Call(uintptr(h), uintptr(unsafe.Pointer(&input[0])), uintptr(len(input)), uintptr(unsafe.Pointer(&written)))
		if ok == 0 || int(written) != len(input) {
			t.Fatal("fixture input failed", e)
		}
		r := <-done
		if r.err != nil || r.text != "测试-XYZ" || mode() != original {
			t.Fatalf("Unicode or mode restoration failed, secret=%v err=%v", secret, r.err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if _, err = Read(ctx, f, true, 8192); !errors.Is(err, context.DeadlineExceeded) || mode() != original {
		t.Fatal("cancellation failed to restore console", err)
	}
}

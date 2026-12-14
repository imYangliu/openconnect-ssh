package smoke

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
	"unsafe"

	"github.com/imyangliu/tunless/internal/testutil"
	"golang.org/x/sys/windows"
)

// This test needs an interactive Explorer shell. It only sends WM_CLOSE to
// its own child, with a temporary Windows home and a unique pipe identity.
func TestWindowsTrayProcess(t *testing.T) {
	exe := os.Getenv("TUNLESS_TEST_EXE")
	if exe == "" || os.Getenv("TUNLESS_TEST_SHELL") != "1" {
		t.Skip("set TUNLESS_TEST_SHELL=1 with an interactive desktop")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	root := t.TempDir()
	testutil.Home(t, root)
	path := filepath.Join(root, "local.yaml")
	if err := os.WriteFile(path, []byte("profiles: {}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	tray := filepath.Join(filepath.Dir(exe), "tunless-tray.exe")
	proc := exec.CommandContext(ctx, tray, "--config", path)
	if err := proc.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if proc.ProcessState == nil {
			proc.Process.Kill()
			proc.Wait()
		}
	}()
	kernel := windows.NewLazySystemDLL("user32.dll")
	find := kernel.NewProc("FindWindowExW")
	owner := kernel.NewProc("GetWindowThreadProcessId")
	closeWindow := kernel.NewProc("PostMessageW")
	iconRect := windows.NewLazySystemDLL("shell32.dll").NewProc("Shell_NotifyIconGetRect")
	cls, _ := windows.UTF16PtrFromString("Tunless.StatusWindow")
	type identifier struct {
		Size uint32
		Hwnd uintptr
		ID   uint32
		GUID windows.GUID
	}
	var target uintptr
	for target == 0 && ctx.Err() == nil {
		var wnd uintptr
		for {
			wnd, _, _ = find.Call(0, wnd, uintptr(unsafe.Pointer(cls)), 0)
			if wnd == 0 {
				break
			}
			var pid uint32
			owner.Call(wnd, uintptr(unsafe.Pointer(&pid)))
			if pid != uint32(proc.Process.Pid) {
				continue
			}
			id := identifier{Hwnd: wnd, ID: 1}
			id.Size = uint32(unsafe.Sizeof(id))
			var rect [4]int32
			code, _, _ := iconRect.Call(uintptr(unsafe.Pointer(&id)), uintptr(unsafe.Pointer(&rect)))
			if int32(code) >= 0 {
				target = wnd
			}
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if target == 0 {
		t.Fatal("Explorer did not register the tray icon")
	}
	if err := exec.CommandContext(ctx, tray, "--config", path).Run(); err != nil {
		t.Fatal("duplicate tray instance", err)
	}
	ok, _, err := closeWindow.Call(target, 0x10, 0, 0)
	if ok == 0 {
		t.Fatal(err)
	}
	if err = proc.Wait(); err != nil {
		t.Fatal(err)
	}
}

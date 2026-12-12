package desktop

import (
	"runtime"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestNativeCheckmarkColumn(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	for _, checked := range []bool{false, true} {
		item := command("登录时启动托盘", "autostart", "on")
		item.Checked = checked
		var actions []Action
		menu, err := makeMenu([]Item{item}, &actions)
		if err != nil {
			t.Fatal(err)
		}
		defer user.NewProc("DestroyMenu").Call(menu)
		const byPosition = 0x400
		flags, _, _ := user.NewProc("GetMenuState").Call(menu, 0, byPosition)
		if int32(flags) == -1 || (flags&8 != 0) != checked {
			t.Fatalf("native check state: %x", flags)
		}
		var info struct {
			Size, Mask, Style, MaxHeight uint32
			Background                   uintptr
			HelpID                       uint32
			Data                         uintptr
		}
		info.Size = uint32(unsafe.Sizeof(info))
		info.Mask = 0x10
		if ok, _, _ := user.NewProc("GetMenuInfo").Call(menu, uintptr(unsafe.Pointer(&info))); ok == 0 || info.Style&0x80000000 != 0 {
			t.Fatal("left check column hidden")
		}
		var buf [80]uint16
		user.NewProc("GetMenuStringW").Call(menu, 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), byPosition)
		if windows.UTF16ToString(buf[:]) != item.Title {
			t.Fatal("menu label should not contain a second checkmark")
		}
	}
}

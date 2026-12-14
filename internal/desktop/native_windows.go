package desktop

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Native popup menus and a hidden message window keep the CLI free of
// desktop dependencies. The shell owns only a copy of each icon.
var (
	user       = windows.NewLazySystemDLL("user32.dll")
	kernel     = windows.NewLazySystemDLL("kernel32.dll")
	notifyIcon = windows.NewLazySystemDLL("shell32.dll").NewProc("Shell_NotifyIconW")
	defWindow  = user.NewProc("DefWindowProcW")
)

const (
	wmDestroy     = 0x0002
	wmClose       = 0x0010
	wmTimer       = 0x0113
	wmTray        = 0x8001
	wmContextMenu = 0x007b
	ninSelect     = 0x400
	ninKeySelect  = 0x401
	nimAdd        = 0
	nimModify     = 1
	nimDelete     = 2
	nimSetVersion = 4
	nifMessage    = 1
	nifIcon       = 2
	nifTip        = 4
	nifInfo       = 16
	nifShowTip    = 128
)

type point struct{ X, Y int32 }
type winMessage struct {
	Hwnd           uintptr
	Msg            uint32
	WParam, LParam uintptr
	Time           uint32
	Pos            point
	Private        uint32
}
type windowClass struct {
	Size, Style                        uint32
	Proc                               uintptr
	ClassExtra, WindowExtra            int32
	Instance, Icon, Cursor, Background uintptr
	Menu, Name                         *uint16
	SmallIcon                          uintptr
}
type iconData struct {
	Size               uint32
	Window             uintptr
	ID, Flags, Message uint32
	Icon               uintptr
	Tip                [128]uint16
	State, Mask        uint32
	Info               [256]uint16
	Version            uint32
	Title              [64]uint16
	InfoFlags          uint32
	GUID               windows.GUID
	Balloon            uintptr
}

func utfText(dst []uint16, s string) {
	clear(dst)
	units := utf16.Encode([]rune(s))
	n := copy(dst[:len(dst)-1], units)
	if n > 0 && utf16.IsSurrogate(rune(dst[n-1])) && dst[n-1] < 0xdc00 {
		dst[n-1] = 0
	}
}
func ptr(s string) *uint16 {
	p, _ := windows.UTF16PtrFromString(strings.ReplaceAll(s, "\x00", ""))
	return p
}
func shell(op uintptr, d *iconData) bool {
	d.Size = uint32(unsafe.Sizeof(*d))
	result, _, _ := notifyIcon.Call(op, uintptr(unsafe.Pointer(d)))
	return result != 0
}

type winTray struct {
	app           *app
	hwnd, taskbar uintptr
	icons         map[string]uintptr
	tip           string
	modern        bool
	popup         bool
	size          int
}

func (w *winTray) icon(state string) uintptr {
	size := iconSize(w.hwnd)
	if w.size != size {
		for key, h := range w.icons {
			user.NewProc("DestroyIcon").Call(h)
			delete(w.icons, key)
		}
		w.size = size
	}
	if h := w.icons[state]; h != 0 {
		return h
	}
	data := IconPNG(state, size)
	h, _, _ := user.NewProc("CreateIconFromResourceEx").Call(uintptr(unsafe.Pointer(&data[0])), uintptr(len(data)), 1, 0x30000, uintptr(size), uintptr(size), 0)
	if h != 0 {
		w.icons[state] = h
	}
	return h
}
func (w *winTray) update(v View, force bool) bool {
	if !force && w.tip == v.Tip {
		return true
	}
	d := iconData{Window: w.hwnd, ID: 1, Message: wmTray, Flags: nifIcon | nifTip | nifMessage | nifShowTip, Icon: w.icon(v.State)}
	if d.Icon == 0 {
		return false
	}
	utfText(d.Tip[:], v.Tip)
	if force || w.tip == "" {
		if !shell(nimAdd, &d) && !shell(nimModify, &d) {
			w.tip = ""
			return false
		}
		d.Version = 4
		w.modern = shell(nimSetVersion, &d)
	} else if !shell(nimModify, &d) {
		w.tip = ""
		return false
	}
	w.tip = v.Tip
	return true
}
func (w *winTray) balloon(text string) {
	d := iconData{Window: w.hwnd, ID: 1, Flags: nifInfo, InfoFlags: 1}
	utfText(d.Title[:], "Tunless")
	utfText(d.Info[:], text)
	shell(nimModify, &d)
}

func makeMenu(items []Item, actions *[]Action) (uintptr, error) {
	h, _, err := user.NewProc("CreatePopupMenu").Call()
	if h == 0 {
		return 0, err
	}
	for _, item := range items {
		var flags, id uintptr
		switch {
		case item.Title == "":
			flags = 0x800 // MF_SEPARATOR
		case len(item.Children) > 0:
			id, err = makeMenu(item.Children, actions)
			if err != nil {
				user.NewProc("DestroyMenu").Call(h)
				return 0, err
			}
			flags = 0x10 // MF_POPUP
		case item.Disabled:
			flags = 1
		default:
			*actions = append(*actions, item.Action)
			id = uintptr(len(*actions))
			if item.Checked {
				flags |= 8 // MF_CHECKED uses the native left check column.
			}
		}
		title := ptr(strings.ReplaceAll(item.Title, "&", "&&"))
		ok, _, e := user.NewProc("AppendMenuW").Call(h, flags, id, uintptr(unsafe.Pointer(title)))
		if ok == 0 {
			if flags == 0x10 {
				user.NewProc("DestroyMenu").Call(id)
			}
			user.NewProc("DestroyMenu").Call(h)
			return 0, e
		}
	}
	return h, nil
}

func (w *winTray) show() {
	if w.popup {
		return
	}
	w.popup = true
	defer func() { w.popup = false }()
	var pos point
	user.NewProc("GetCursorPos").Call(uintptr(unsafe.Pointer(&pos)))
	// Anchor the invisible owner to the monitor that hosts this popup.
	user.NewProc("SetWindowPos").Call(w.hwnd, 0, uintptr(pos.X), uintptr(pos.Y), 1, 1, 0x0014)
	var actions []Action
	menu, err := makeMenu(w.app.view().Items, &actions)
	if err != nil {
		return
	}
	defer user.NewProc("DestroyMenu").Call(menu)
	user.NewProc("SetForegroundWindow").Call(w.hwnd)
	id, _, _ := user.NewProc("TrackPopupMenuEx").Call(menu, 0x102, uintptr(pos.X), uintptr(pos.Y), w.hwnd, 0)
	user.NewProc("PostMessageW").Call(w.hwnd, 0, 0, 0)
	if id == 0 || id > uintptr(len(actions)) {
		return
	}
	action := actions[id-1]
	switch action.Kind {
	case "quit":
		user.NewProc("DestroyWindow").Call(w.hwnd)
	case "copy":
		if err := copyText(w.hwnd, action.Value); err != nil {
			w.balloon("无法复制代理地址，请重试。")
		} else {
			w.balloon("已复制 " + action.Value)
		}
	default:
		w.app.dispatch(action)
	}
}

func (w *winTray) windowProc(hwnd, msg, wp, lp uintptr) uintptr {
	switch msg {
	case w.taskbar:
		if w.taskbar != 0 {
			w.update(w.app.view(), true)
			return 0
		}
	case 0x02e0, 0x007e: // WM_DPICHANGED, WM_DISPLAYCHANGE
		if w.hwnd != 0 {
			w.update(w.app.view(), true)
		}
		return 0
	case wmTimer:
		w.update(w.app.view(), false)
		select {
		case text := <-w.app.messages:
			w.balloon(text)
		default:
		}
		return 0
	case wmTray:
		event := lp & 0xffff
		if (w.modern && (event == wmContextMenu || event == ninSelect || event == ninKeySelect)) || (!w.modern && (event == 0x202 || event == 0x205)) {
			w.show()
		}
		return 0
	case wmClose:
		user.NewProc("DestroyWindow").Call(hwnd)
		return 0
	case wmDestroy:
		user.NewProc("PostQuitMessage").Call(0)
		return 0
	}
	result, _, _ := defWindow.Call(hwnd, msg, wp, lp)
	return result
}

func nativeRun(a *app, test bool) error {
	enableMenuDPI()
	w := &winTray{app: a, icons: make(map[string]uintptr)}
	var module windows.Handle
	if err := windows.GetModuleHandleEx(windows.GET_MODULE_HANDLE_EX_FLAG_UNCHANGED_REFCOUNT, nil, &module); err != nil {
		return err
	}
	cls := windowClass{Instance: uintptr(module), Proc: windows.NewCallback(w.windowProc), Name: ptr("Tunless.StatusWindow")}
	cls.Size = uint32(unsafe.Sizeof(cls))
	atom, _, e := user.NewProc("RegisterClassExW").Call(uintptr(unsafe.Pointer(&cls)))
	if atom == 0 {
		return e
	}
	defer user.NewProc("UnregisterClassW").Call(atom, uintptr(module))
	w.taskbar, _, _ = user.NewProc("RegisterWindowMessageW").Call(uintptr(unsafe.Pointer(ptr("TaskbarCreated"))))
	w.hwnd, _, e = user.NewProc("CreateWindowExW").Call(0, atom, uintptr(unsafe.Pointer(ptr("Tunless"))), 0, 0, 0, 0, 0, 0, 0, uintptr(module), 0)
	if w.hwnd == 0 {
		return e
	}
	defer func() {
		shell(nimDelete, &iconData{Window: w.hwnd, ID: 1})
		user.NewProc("DestroyWindow").Call(w.hwnd)
		for _, h := range w.icons {
			user.NewProc("DestroyIcon").Call(h)
		}
		runtime.KeepAlive(w)
	}()
	if test {
		for _, state := range []string{"idle", "ready", "reconnecting", "login_required"} {
			if w.icon(state) == 0 {
				return errors.New("cannot create tray icon")
			}
		}
		var actions []Action
		menu, err := makeMenu(demoView().Items, &actions)
		if err != nil {
			return err
		}
		user.NewProc("DestroyMenu").Call(menu)
		if os.Getenv("TUNLESS_TEST_SHELL") == "1" {
			v := demoView()
			if !w.update(v, true) {
				return errors.New("cannot register with the Windows notification area")
			}
			v.State = "ready"
			v.Tip = "Tunless test"
			if !w.update(v, false) {
				return errors.New("cannot update notification icon")
			}
		}
		if len(actions) < 5 {
			return errors.New("incomplete desktop menu")
		}
		return nil
	}
	w.update(a.view(), true)
	timer, _, err := user.NewProc("SetTimer").Call(w.hwnd, 1, 1000, 0)
	if timer == 0 {
		return err
	}
	var m winMessage
	for {
		result, _, e := user.NewProc("GetMessageW").Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(result) == -1 {
			return e
		}
		if result == 0 {
			return nil
		}
		user.NewProc("TranslateMessage").Call(uintptr(unsafe.Pointer(&m)))
		user.NewProc("DispatchMessageW").Call(uintptr(unsafe.Pointer(&m)))
	}
}

func copyText(hwnd uintptr, s string) error {
	data, err := windows.UTF16FromString(s)
	if err != nil {
		return err
	}
	ok, _, err := user.NewProc("OpenClipboard").Call(hwnd)
	if ok == 0 {
		return err
	}
	defer user.NewProc("CloseClipboard").Call()
	size := uintptr(len(data) * 2)
	h, _, err := kernel.NewProc("GlobalAlloc").Call(2, size)
	if h == 0 {
		return err
	}
	mem, _, err := kernel.NewProc("GlobalLock").Call(h)
	if mem == 0 {
		kernel.NewProc("GlobalFree").Call(h)
		return err
	}
	kernel.NewProc("RtlMoveMemory").Call(mem, uintptr(unsafe.Pointer(&data[0])), size)
	kernel.NewProc("GlobalUnlock").Call(h)
	user.NewProc("EmptyClipboard").Call()
	if result, _, e := user.NewProc("SetClipboardData").Call(13, h); result == 0 {
		kernel.NewProc("GlobalFree").Call(h)
		return e
	}
	return nil
}

func openText(path string) error {
	system, err := windows.GetSystemDirectory()
	if err != nil {
		return err
	}
	cmd := exec.Command(filepath.Join(system, "notepad.exe"), path)
	if err = cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

func runCLI(exe string, args []string, interactive bool) error {
	if !interactive {
		cmd := exec.Command(exe, args...)
		cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
		return cmd.Run()
	}
	// os/exec gives a GUI parent's child NUL standard handles by default.
	// Let Windows attach real stdin/stdout to the child's fresh console.
	path, err := windows.UTF16PtrFromString(exe)
	if err != nil {
		return err
	}
	command, err := windows.UTF16PtrFromString(windows.ComposeCommandLine(append([]string{exe}, args...)))
	if err != nil {
		return err
	}
	var si windows.StartupInfo
	si.Cb = uint32(unsafe.Sizeof(si))
	var pi windows.ProcessInformation
	if err = windows.CreateProcess(path, command, nil, nil, false, windows.CREATE_NEW_CONSOLE, nil, nil, &si, &pi); err != nil {
		return err
	}
	windows.CloseHandle(pi.Thread)
	defer windows.CloseHandle(pi.Process)
	if _, err = windows.WaitForSingleObject(pi.Process, windows.INFINITE); err != nil {
		return err
	}
	var code uint32
	if err = windows.GetExitCodeProcess(pi.Process, &code); err != nil {
		return err
	}
	if code != 0 {
		return errors.New("Tunless command failed")
	}
	return nil
}

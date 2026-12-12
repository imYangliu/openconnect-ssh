package desktop

const perMonitorV2 = ^uintptr(3) // DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2

// The tray runs its message pump on the locked process main thread. Set the
// context before registering its first window, including on a mixed-DPI desktop.
func enableMenuDPI() {
	set := user.NewProc("SetProcessDpiAwarenessContext")
	if set.Find() == nil {
		if ok, _, _ := set.Call(perMonitorV2); ok != 0 {
			return
		}
	}
	thread := user.NewProc("SetThreadDpiAwarenessContext")
	if thread.Find() == nil {
		if previous, _, _ := thread.Call(perMonitorV2); previous != 0 {
			return
		}
	}
	user.NewProc("SetProcessDPIAware").Call()
}

func menuDPI(hwnd uintptr) uintptr {
	get := user.NewProc("GetDpiForWindow")
	if get.Find() == nil {
		if dpi, _, _ := get.Call(hwnd); dpi != 0 {
			return dpi
		}
	}
	return 96
}

func iconSize(hwnd uintptr) int {
	dpi := menuDPI(hwnd)
	get := user.NewProc("GetSystemMetricsForDpi")
	if get.Find() == nil {
		if size, _, _ := get.Call(49, dpi); size > 0 && size <= 128 {
			return int(size)
		}
	}
	return int((dpi*16 + 48) / 96)
}

package main

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	desktopUser = windows.NewLazySystemDLL("user32.dll")
	postWindow  = desktopUser.NewProc("PostMessageW")
	trayNotify  = windows.NewLazySystemDLL("shell32.dll").NewProc("Shell_NotifyIconW")
	controls    = windows.NewLazySystemDLL("comctl32.dll")
	defaultSub  = controls.NewProc("DefSubclassProc")
	showWindow  = desktopUser.NewProc("ShowWindow")
	cursorPos   = desktopUser.NewProc("GetCursorPos")
	windowPos   = desktopUser.NewProc("SetWindowPos")
)

const (
	trayMessage = 0x8001
	showMessage = 0x8002
	quitMessage = 0x8003
	dragMessage = 0x8004
)

type trayIcon struct {
	Size             uint32
	Window           uintptr
	ID               uint32
	Flags            uint32
	Message          uint32
	Icon             uintptr
	Tip              [128]uint16
	State, StateMask uint32
	Info             [256]uint16
	Version          uint32
	InfoTitle        [64]uint16
	InfoFlags        uint32
	GUID             windows.GUID
	BalloonIcon      uintptr
}

type desktopWindow struct {
	hwnd        uintptr
	icon        trayIcon
	open        func()
	customFrame bool
	dragOffset  *windowPoint
}

type windowRect struct{ Left, Top, Right, Bottom int32 }
type windowPoint struct{ X, Y int32 }

func newDesktop(hwnd uintptr, open func()) (*desktopWindow, error) {
	if hwnd == 0 {
		class, _ := windows.UTF16PtrFromString("STATIC")
		window, _, err := desktopUser.NewProc("CreateWindowExW").Call(0, uintptr(unsafe.Pointer(class)), 0, 0, 0, 0, 0, 0, 0, 0, 0, 0)
		if window == 0 {
			return nil, err
		}
		hwnd = window
	}
	if open == nil {
		open = func() {
			showWindow.Call(hwnd, 9)
			desktopUser.NewProc("SetForegroundWindow").Call(hwnd)
		}
	}
	desktop := &desktopWindow{hwnd: hwnd, open: open}
	var module windows.Handle
	_ = windows.GetModuleHandleEx(2, nil, &module)
	icon, _, _ := desktopUser.NewProc("LoadIconW").Call(uintptr(module), 1)
	if icon == 0 {
		icon, _, _ = desktopUser.NewProc("LoadIconW").Call(0, 32512)
	}
	taskbarName, _ := windows.UTF16PtrFromString("TaskbarCreated")
	taskbarMessage, _, _ := desktopUser.NewProc("RegisterWindowMessageW").Call(uintptr(unsafe.Pointer(taskbarName)))
	desktop.icon = trayIcon{Window: hwnd, ID: 1, Flags: 7, Message: trayMessage, Icon: icon}
	desktop.icon.Size = uint32(unsafe.Sizeof(desktop.icon))
	copy(desktop.icon.Tip[:], windows.StringToUTF16(appTitle))
	callback := windows.NewCallback(func(window, message, wp, lp, id, ref uintptr) uintptr {
		switch message {
		case 0x0083:
			if desktop.customFrame && wp != 0 && lp != 0 {
				client := *(**windowRect)(unsafe.Pointer(&lp))
				top := client.Top
				result, _, _ := defaultSub.Call(window, message, wp, lp)
				if maximized, _, _ := desktopUser.NewProc("IsZoomed").Call(window); maximized != 0 {
					top = maximizedClientTop(window, top, client.Top)
				}
				client.Top = top
				return result
			}
		case 0x0010:
			desktop.endDrag()
			showWindow.Call(window, 0)
			return 0
		case trayMessage:
			switch lp {
			case 0x0202:
				desktop.open()
			case 0x0205, 0x007b:
				desktop.menu()
			}
			return 0
		case showMessage:
			desktop.open()
			return 0
		case dragMessage:
			desktop.beginDrag()
			return 0
		case 0x0200:
			if desktop.dragOffset != nil {
				if wp&1 == 0 {
					desktop.endDrag()
				} else {
					var point windowPoint
					if ok, _, _ := cursorPos.Call(uintptr(unsafe.Pointer(&point))); ok != 0 {
						desktop.moveTo(point.X-desktop.dragOffset.X, point.Y-desktop.dragOffset.Y)
					}
				}
				return 0
			}
		case 0x0202, 0x001f:
			desktop.endDrag()
		case 0x0215:
			desktop.dragOffset = nil
		case quitMessage, 0x0016:
			if message == quitMessage || wp != 0 {
				desktopUser.NewProc("PostQuitMessage").Call(0)
			}
			return 0
		default:
			if taskbarMessage != 0 && message == taskbarMessage {
				desktop.notify(0)
			}
		}
		result, _, _ := defaultSub.Call(window, message, wp, lp)
		return result
	})
	ok, _, err := controls.NewProc("SetWindowSubclass").Call(hwnd, callback, 1, 0)
	if ok == 0 {
		return nil, err
	}
	desktop.notify(0)
	return desktop, nil
}

func (desktop *desktopWindow) customizeFrame() {
	desktop.customFrame = true
	style := desktopUser.NewProc("GetWindowLongW")
	value, _, _ := style.Call(desktop.hwnd, ^uintptr(15))
	desktopUser.NewProc("SetWindowLongW").Call(desktop.hwnd, ^uintptr(15), value&^0x00c00000)
	dwm := windows.NewLazySystemDLL("dwmapi.dll").NewProc("DwmSetWindowAttribute")
	square := uint32(1)
	dwm.Call(desktop.hwnd, 33, uintptr(unsafe.Pointer(&square)), 4)
	noBorder := uint32(0xfffffffe)
	dwm.Call(desktop.hwnd, 34, uintptr(unsafe.Pointer(&noBorder)), 4)
	windowPos.Call(desktop.hwnd, 0, 0, 0, 0, 0, 0x37)
}

func (desktop *desktopWindow) beginDrag() {
	button := uintptr(1)
	if swapped, _, _ := desktopUser.NewProc("GetSystemMetrics").Call(23); swapped != 0 {
		button = 2
	}
	if pressed, _, _ := desktopUser.NewProc("GetAsyncKeyState").Call(button); pressed&0x8000 == 0 {
		return
	}
	var point windowPoint
	var rect windowRect
	if ok, _, _ := cursorPos.Call(uintptr(unsafe.Pointer(&point))); ok == 0 {
		return
	}
	getRect := desktopUser.NewProc("GetWindowRect")
	if ok, _, _ := getRect.Call(desktop.hwnd, uintptr(unsafe.Pointer(&rect))); ok == 0 {
		return
	}
	offset := windowPoint{X: point.X - rect.Left, Y: point.Y - rect.Top}
	if maximized, _, _ := desktopUser.NewProc("IsZoomed").Call(desktop.hwnd); maximized != 0 {
		fraction := float64(offset.X) / float64(max(1, rect.Right-rect.Left))
		showWindow.Call(desktop.hwnd, 9)
		if ok, _, _ := getRect.Call(desktop.hwnd, uintptr(unsafe.Pointer(&rect))); ok == 0 {
			return
		}
		offset.X = int32(float64(rect.Right-rect.Left) * fraction)
		desktop.moveTo(point.X-offset.X, point.Y-offset.Y)
	}
	desktopUser.NewProc("SetCapture").Call(desktop.hwnd)
	if captured, _, _ := desktopUser.NewProc("GetCapture").Call(); captured == desktop.hwnd {
		desktop.dragOffset = &offset
	}
}

func (desktop *desktopWindow) moveTo(x, y int32) {
	windowPos.Call(desktop.hwnd, 0, uintptr(x), uintptr(y), 0, 0, 0x15)
}

func (desktop *desktopWindow) endDrag() {
	if desktop.dragOffset != nil {
		desktop.dragOffset = nil
		desktopUser.NewProc("ReleaseCapture").Call()
	}
}

func maximizedClientTop(window uintptr, outerTop, defaultTop int32) int32 {
	var bounds struct {
		Size    uint32
		Monitor windowRect
		Work    windowRect
		Flags   uint32
	}
	bounds.Size = uint32(unsafe.Sizeof(bounds))
	monitor, _, _ := desktopUser.NewProc("MonitorFromWindow").Call(window, 2)
	ok, _, _ := desktopUser.NewProc("GetMonitorInfoW").Call(monitor, uintptr(unsafe.Pointer(&bounds)))
	if ok == 0 {
		return defaultTop
	}
	return max(outerTop, bounds.Work.Top)
}

func (desktop *desktopWindow) frameAction(action string) {
	switch action {
	case "drag":
		postWindow.Call(desktop.hwnd, dragMessage, 0, 0)
	case "minimize":
		postWindow.Call(desktop.hwnd, 0x0112, 0xf020, 0)
	case "maximize":
		maximized, _, _ := desktopUser.NewProc("IsZoomed").Call(desktop.hwnd)
		command := uintptr(0xf030)
		if maximized != 0 {
			command = 0xf120
		}
		postWindow.Call(desktop.hwnd, 0x0112, command, 0)
	case "close":
		postWindow.Call(desktop.hwnd, 0x0010, 0, 0)
	}
}

func (desktop *desktopWindow) notify(action uintptr) bool {
	result, _, _ := trayNotify.Call(action, uintptr(unsafe.Pointer(&desktop.icon)))
	return result != 0
}

func (desktop *desktopWindow) balloon(title, message string) {
	desktop.icon.Flags = 0x10 | 0x4
	copy(desktop.icon.InfoTitle[:], windows.StringToUTF16(title))
	copy(desktop.icon.Info[:], windows.StringToUTF16(message))
	desktop.icon.InfoFlags = 1
	desktop.notify(1)
}

func (desktop *desktopWindow) menu() {
	menu, _, _ := desktopUser.NewProc("CreatePopupMenu").Call()
	if menu == 0 {
		return
	}
	defer desktopUser.NewProc("DestroyMenu").Call(menu)
	for index, label := range []string{"Open Raptor", "Quit Raptor"} {
		name, _ := windows.UTF16PtrFromString(label)
		desktopUser.NewProc("AppendMenuW").Call(menu, 0, uintptr(index+1), uintptr(unsafe.Pointer(name)))
	}
	var point struct{ X, Y int32 }
	desktopUser.NewProc("GetCursorPos").Call(uintptr(unsafe.Pointer(&point)))
	desktopUser.NewProc("SetForegroundWindow").Call(desktop.hwnd)
	item, _, _ := desktopUser.NewProc("TrackPopupMenu").Call(menu, 0x102, uintptr(point.X), uintptr(point.Y), 0, desktop.hwnd, 0)
	postWindow.Call(desktop.hwnd, 0, 0, 0)
	if item == 1 {
		desktop.open()
	} else if item == 2 {
		desktop.quit()
	}
}

func (desktop *desktopWindow) quit() { postWindow.Call(desktop.hwnd, quitMessage, 0, 0) }

func (desktop *desktopWindow) watch(event windows.Handle) func() {
	done := make(chan struct{})
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		for {
			status, err := windows.WaitForSingleObject(event, windows.INFINITE)
			if err != nil || status != windows.WAIT_OBJECT_0 {
				return
			}
			select {
			case <-done:
				return
			default:
				postWindow.Call(desktop.hwnd, showMessage, 0, 0)
			}
		}
	}()
	return func() { close(done); _ = windows.SetEvent(event); <-finished; desktop.notify(2) }
}

func runDesktop() {
	var message struct {
		Window         uintptr
		Message        uint32
		WParam, LParam uintptr
		Time           uint32
		X, Y           int32
		Private        uint32
	}
	get := desktopUser.NewProc("GetMessageW")
	dispatch := desktopUser.NewProc("DispatchMessageW")
	for {
		result, _, _ := get.Call(uintptr(unsafe.Pointer(&message)), 0, 0, 0)
		if int32(result) <= 0 {
			return
		}
		dispatch.Call(uintptr(unsafe.Pointer(&message)))
	}
}

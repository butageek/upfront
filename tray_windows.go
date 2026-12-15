package main

import (
	"fmt"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/butageek/upfront/internal/icon"
)

// The tray icon's notifications go to a hidden top-level window on the hook
// thread, the thread that already pumps messages. Not a message-only window:
// those get no broadcast messages, and TaskbarCreated is how the icon
// survives a restart of explorer.

const (
	trayWindowClass = "UpfrontTray"
	trayID          = 1

	wmNull        = 0x0000
	wmClose       = 0x0010
	wmDestroy     = 0x0002
	wmContextMenu = 0x007B
	wmTimer       = 0x0113
	wmLButtonUp   = 0x0202
	wmRButtonUp   = 0x0205
	wmTray        = 0x8001 // the message Shell_NotifyIcon posts to the window

	menuPause  = 1
	menuExit   = 2
	retryTimer = 1

	nimAdd    = 0
	nimModify = 1
	nimDelete = 2

	nifMessage = 0x0001
	nifIcon    = 0x0002
	nifTip     = 0x0004

	mfString       = 0x0000
	tpmRightButton = 0x0002
	tpmNonotify    = 0x0080
	tpmReturnCmd   = 0x0100

	smCxSmIcon = 49
)

var (
	procRegisterClassExW       = user32.NewProc("RegisterClassExW")
	procFindWindowW            = user32.NewProc("FindWindowW")
	procCreateWindowExW        = user32.NewProc("CreateWindowExW")
	procDefWindowProcW         = user32.NewProc("DefWindowProcW")
	procDestroyWindow          = user32.NewProc("DestroyWindow")
	procPostMessageW           = user32.NewProc("PostMessageW")
	procPostQuitMessage        = user32.NewProc("PostQuitMessage")
	procGetSystemMetrics       = user32.NewProc("GetSystemMetrics")
	procSetProcessDPIAware     = user32.NewProc("SetProcessDPIAware")
	procDispatchMessageW       = user32.NewProc("DispatchMessageW")
	procGetCursorPos           = user32.NewProc("GetCursorPos")
	procCreatePopupMenu        = user32.NewProc("CreatePopupMenu")
	procAppendMenuW            = user32.NewProc("AppendMenuW")
	procTrackPopupMenuEx       = user32.NewProc("TrackPopupMenuEx")
	procDestroyMenu            = user32.NewProc("DestroyMenu")
	procSetTimer               = user32.NewProc("SetTimer")
	procKillTimer              = user32.NewProc("KillTimer")
	procCreateIconIndirect     = user32.NewProc("CreateIconIndirect")
	procDestroyIcon            = user32.NewProc("DestroyIcon")
	procRegisterWindowMessageW = user32.NewProc("RegisterWindowMessageW")

	gdi32                = windows.NewLazySystemDLL("gdi32.dll")
	procCreateDIBSection = gdi32.NewProc("CreateDIBSection")
	procDeleteObject     = gdi32.NewProc("DeleteObject")

	procShellNotifyIconW = windows.NewLazySystemDLL("shell32.dll").NewProc("Shell_NotifyIconW")
	procGetModuleHandleW = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetModuleHandleW")
)

type wndClassEx struct {
	size, style        uint32
	wndProc            uintptr
	clsExtra, wndExtra int32
	instance           uintptr
	icon, cursor       uintptr
	background         uintptr
	menuName           *uint16
	className          *uint16
	smallIcon          uintptr
}

type bitmapInfoHeader struct {
	size                         uint32
	width, height                int32
	planes, bitCount             uint16
	compression, imageSize       uint32
	xPelsPerMeter, yPelsPerMeter int32
	colorsUsed, colorsImportant  uint32
}

type bitmapInfo struct {
	header bitmapInfoHeader
	colors uint32 // the RGBQUAD slot CreateDIBSection expects after the header
}

type iconInfo struct {
	isIcon             int32
	hotspotX, hotspotY uint32
	mask, color        uintptr
}

type point struct{ x, y int32 }

// notifyIconData is shell32's NOTIFYICONDATAW.
type notifyIconData struct {
	size        uint32
	hwnd        windows.HWND
	id          uint32
	flags       uint32
	callback    uint32
	icon        uintptr
	tip         [128]uint16
	state       uint32
	stateMask   uint32
	info        [256]uint16
	version     uint32
	infoTitle   [64]uint16
	infoFlags   uint32
	guid        windows.GUID
	balloonIcon uintptr
}

type tray struct {
	w              *watcher
	hwnd           windows.HWND
	icons          map[bool]uintptr // the HICON per paused state
	taskbarCreated uint32
}

// currentTray is how the window procedure, a plain function pointer, finds
// its tray; there is one per process.
var currentTray *tray

// newTray creates the notification window and its icon, drawn at the size
// GetSystemMetrics reports for small icons, which is the tray's own size
// once the process is DPI-aware. It must run on the thread that pumps
// messages.
func newTray(w *watcher) (*tray, error) {
	t := &tray{w: w, icons: make(map[bool]uintptr)}
	currentTray = t

	className, _ := windows.UTF16PtrFromString(trayWindowClass)
	title, _ := windows.UTF16PtrFromString("Upfront")
	instance, _, _ := procGetModuleHandleW.Call(0)
	wc := wndClassEx{wndProc: syscall.NewCallback(trayWndProc), instance: instance, className: className}
	wc.size = uint32(unsafe.Sizeof(wc))
	if r, _, err := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc))); r == 0 {
		return nil, fmt.Errorf("RegisterClassEx: %w", err)
	}
	hwnd, _, err := procCreateWindowExW.Call(0, uintptr(unsafe.Pointer(className)), uintptr(unsafe.Pointer(title)),
		0 /*style*/, 0, 0, 0, 0 /*x, y, width, height*/, 0 /*parent*/, 0 /*menu*/, instance, 0)
	if hwnd == 0 {
		return nil, fmt.Errorf("CreateWindowEx: %w", err)
	}
	t.hwnd = windows.HWND(hwnd)

	size, _, _ := procGetSystemMetrics.Call(smCxSmIcon)
	if size == 0 {
		size = 16
	}
	for _, paused := range []bool{false, true} {
		h, err := makeIcon(int(size), paused)
		if err != nil {
			return nil, err
		}
		t.icons[paused] = h
	}

	name, _ := windows.UTF16PtrFromString("TaskbarCreated")
	id, _, _ := procRegisterWindowMessageW.Call(uintptr(unsafe.Pointer(name)))
	t.taskbarCreated = uint32(id)

	if t.add() {
		w.log.Print("tray icon added")
	} else {
		// At logon the taskbar may not be up yet. It announces itself with
		// TaskbarCreated; the timer covers the case where it does not.
		procSetTimer.Call(uintptr(t.hwnd), retryTimer, 2000, 0)
		w.log.Print("tray icon not added yet, retrying")
	}
	return t, nil
}

func (t *tray) nid() notifyIconData {
	paused := t.w.paused.Load()
	n := notifyIconData{
		hwnd:     t.hwnd,
		id:       trayID,
		flags:    nifMessage | nifIcon | nifTip,
		callback: wmTray,
		icon:     t.icons[paused],
	}
	n.size = uint32(unsafe.Sizeof(n))
	tip := "Upfront"
	if paused {
		tip = "Upfront (paused)"
	}
	copy(n.tip[:], windows.StringToUTF16(tip))
	return n
}

func (t *tray) add() bool {
	n := t.nid()
	r, _, _ := procShellNotifyIconW.Call(nimAdd, uintptr(unsafe.Pointer(&n)))
	return r != 0
}

func (t *tray) update() {
	n := t.nid()
	procShellNotifyIconW.Call(nimModify, uintptr(unsafe.Pointer(&n)))
}

func (t *tray) setPaused(paused bool) {
	if t.w.paused.Swap(paused) == paused {
		return
	}
	t.update()
	if paused {
		t.w.log.Print("paused")
	} else {
		t.w.log.Print("enabled")
	}
}

// showMenu is the right-click menu: Pause or Enable, and Exit.
func (t *tray) showMenu() {
	menu, _, _ := procCreatePopupMenu.Call()
	defer procDestroyMenu.Call(menu)

	pause, _ := windows.UTF16PtrFromString("Pause")
	if t.w.paused.Load() {
		pause, _ = windows.UTF16PtrFromString("Enable")
	}
	exit, _ := windows.UTF16PtrFromString("Exit")
	procAppendMenuW.Call(menu, mfString, menuPause, uintptr(unsafe.Pointer(pause)))
	procAppendMenuW.Call(menu, mfString, menuExit, uintptr(unsafe.Pointer(exit)))

	// Without the foreground call the menu would stay open when the user
	// clicks elsewhere; the WM_NULL after it is the documented companion.
	procSetForegroundWindow.Call(uintptr(t.hwnd))
	var pt point
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	cmd, _, _ := procTrackPopupMenuEx.Call(menu, tpmRightButton|tpmNonotify|tpmReturnCmd,
		uintptr(uint32(pt.x)), uintptr(uint32(pt.y)), uintptr(t.hwnd), 0)
	procPostMessageW.Call(uintptr(t.hwnd), wmNull, 0, 0)

	switch cmd {
	case menuPause:
		t.setPaused(!t.w.paused.Load())
	case menuExit:
		procDestroyWindow.Call(uintptr(t.hwnd))
	}
}

func trayWndProc(hwnd windows.HWND, msg uint32, wParam, lParam uintptr) uintptr {
	t := currentTray
	switch msg {
	case wmTray:
		switch uint32(lParam) {
		case wmLButtonUp:
			t.setPaused(!t.w.paused.Load())
		case wmRButtonUp, wmContextMenu:
			t.showMenu()
		}
		return 0
	case wmTimer:
		if wParam == retryTimer && t.add() {
			procKillTimer.Call(uintptr(t.hwnd), retryTimer)
			t.w.log.Print("tray icon added")
		}
		return 0
	case t.taskbarCreated:
		t.add()
		return 0
	case wmDestroy:
		n := t.nid()
		procShellNotifyIconW.Call(nimDelete, uintptr(unsafe.Pointer(&n)))
		for _, h := range t.icons {
			procDestroyIcon.Call(h)
		}
		procPostQuitMessage.Call(0)
		return 0
	}
	r, _, _ := procDefWindowProcW.Call(uintptr(hwnd), uintptr(msg), wParam, lParam)
	return r
}

// quitRunning asks the running instance to exit, for installers and scripts:
// WM_CLOSE to its tray window is the tray's Exit, icon included. Not running
// is fine.
func quitRunning() {
	class, _ := windows.UTF16PtrFromString(trayWindowClass)
	hwnd, _, _ := procFindWindowW.Call(uintptr(unsafe.Pointer(class)), 0)
	if hwnd == 0 {
		return
	}
	procPostMessageW.Call(hwnd, wmClose, 0, 0)
}

// makeIcon turns a rendered icon into an HICON: a 32-bit top-down DIB for the
// color, and an all-zero 1-bit mask so the alpha channel decides. A 1-bpp
// row is padded to 32-bit words.
func makeIcon(size int, paused bool) (uintptr, error) {
	color, err := createDIB(size, 32)
	if err != nil {
		return 0, err
	}
	defer procDeleteObject.Call(color.handle)
	copy(unsafe.Slice((*byte)(color.bits), size*size*4), icon.Render(size, paused))

	mask, err := createDIB(size, 1)
	if err != nil {
		return 0, err
	}
	defer procDeleteObject.Call(mask.handle)
	clear(unsafe.Slice((*byte)(mask.bits), ((size+31)/32)*4*size))

	ii := iconInfo{isIcon: 1, mask: mask.handle, color: color.handle}
	h, _, err := procCreateIconIndirect.Call(uintptr(unsafe.Pointer(&ii)))
	if h == 0 {
		return 0, fmt.Errorf("CreateIconIndirect: %w", err)
	}
	return h, nil
}

type dib struct {
	handle uintptr
	bits   unsafe.Pointer
}

func createDIB(size, bitCount int) (dib, error) {
	var bi bitmapInfo
	bi.header.size = uint32(unsafe.Sizeof(bi.header))
	bi.header.width, bi.header.height = int32(size), -int32(size) // negative: rows from the top
	bi.header.planes, bi.header.bitCount = 1, uint16(bitCount)
	var d dib
	h, _, err := procCreateDIBSection.Call(0, uintptr(unsafe.Pointer(&bi)), 0 /* DIB_RGB_COLORS */, uintptr(unsafe.Pointer(&d.bits)), 0, 0)
	if h == 0 {
		return d, fmt.Errorf("CreateDIBSection: %w", err)
	}
	d.handle = h
	return d, nil
}

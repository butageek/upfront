package main

import (
	"path/filepath"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/butageek/upfront/internal/policy"
)

// Constants golang.org/x/sys/windows leaves out.
const (
	gaRoot       = 2  // GetAncestor: the top-level window
	gaRootOwner  = 3  // GetAncestor: the root of the owner chain
	gwOwner      = 4  // GetWindow
	dwmwaCloaked = 14 // DwmGetWindowAttribute: whether DWM hides the window
)

// GetWindowLongPtrW indexes are negative, which a uintptr constant cannot
// hold, so this is a variable to convert at run time.
var gwlExStyle = -20

// user32 functions golang.org/x/sys/windows does not wrap.
var (
	user32 = windows.NewLazySystemDLL("user32.dll")

	procGetAncestor         = user32.NewProc("GetAncestor")
	procGetWindow           = user32.NewProc("GetWindow")
	procGetWindowLongPtrW   = user32.NewProc("GetWindowLongPtrW")
	procGetWindowTextW      = user32.NewProc("GetWindowTextW")
	procIsIconic            = user32.NewProc("IsIconic")
	procSetForegroundWindow = user32.NewProc("SetForegroundWindow")
	procBringWindowToTop    = user32.NewProc("BringWindowToTop")
	procAttachThreadInput   = user32.NewProc("AttachThreadInput")
	procSwitchToThisWindow  = user32.NewProc("SwitchToThisWindow")
	procPeekMessageW        = user32.NewProc("PeekMessageW")
	procSetWinEventHook     = user32.NewProc("SetWinEventHook")
	procUnhookWinEvent      = user32.NewProc("UnhookWinEvent")
	procGetMessageW         = user32.NewProc("GetMessageW")
)

func isRoot(hwnd windows.HWND) bool {
	r, _, _ := procGetAncestor.Call(uintptr(hwnd), gaRoot)
	return windows.HWND(r) == hwnd
}

func inspect(hwnd windows.HWND) policy.Window {
	w := policy.Window{
		Visible: windows.IsWindowVisible(hwnd),
		Root:    isRoot(hwnd),
		Class:   className(hwnd),
	}
	if !w.Root {
		return w
	}
	owner, _, _ := procGetWindow.Call(uintptr(hwnd), gwOwner)
	w.Owned = owner != 0
	style, _, _ := procGetWindowLongPtrW.Call(uintptr(hwnd), uintptr(gwlExStyle))
	w.ExStyle = uint32(style)
	minimized, _, _ := procIsIconic.Call(uintptr(hwnd))
	w.Minimized = minimized != 0
	w.Cloaked = isCloaked(hwnd)
	w.Title = windowText(hwnd)
	windows.GetWindowThreadProcessId(hwnd, &w.PID)
	w.Process = imageName(w.PID)
	return w
}

func className(hwnd windows.HWND) string {
	var buf [256]uint16
	n, _ := windows.GetClassName(hwnd, &buf[0], int32(len(buf)))
	return windows.UTF16ToString(buf[:n])
}

// windowText reads the title. For another process's window this is the
// cached caption, so it cannot block on an unresponsive window.
func windowText(hwnd windows.HWND) string {
	var buf [512]uint16
	n, _, _ := procGetWindowTextW.Call(uintptr(hwnd), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	return windows.UTF16ToString(buf[:n])
}

func isCloaked(hwnd windows.HWND) bool {
	var cloaked uint32
	err := windows.DwmGetWindowAttribute(hwnd, dwmwaCloaked, unsafe.Pointer(&cloaked), uint32(unsafe.Sizeof(cloaked)))
	return err == nil && cloaked != 0
}

// imageName is the process's image file name, or "" when the process cannot
// be opened (system processes, for instance).
func imageName(pid uint32) string {
	if pid == 0 {
		return ""
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return ""
	}
	defer windows.CloseHandle(h)
	var buf [windows.MAX_PATH]uint16
	size := uint32(len(buf))
	if err := windows.QueryFullProcessImageName(h, 0, &buf[0], &size); err != nil {
		return ""
	}
	return filepath.Base(windows.UTF16ToString(buf[:size]))
}

// inFront reports whether hwnd is the foreground window or owns it, as an
// application window owns the dialog that is in front of it.
func inFront(hwnd windows.HWND) bool {
	fg := windows.GetForegroundWindow()
	if fg == hwnd {
		return true
	}
	root, _, _ := procGetAncestor.Call(uintptr(fg), gaRootOwner)
	return windows.HWND(root) == hwnd
}

// bringToFront activates hwnd and reports which call did it: "already" when
// nothing was needed. A background process has no foreground rights, so plain
// SetForegroundWindow is normally refused. The fallbacks that still work on
// Windows 10 and 11 are sharing the foreground thread's input state, then
// the Alt-Tab switch. No SetFocus: SetForegroundWindow focuses the window,
// and while attached SetFocus can block on an unresponsive foreground
// thread.
func bringToFront(hwnd windows.HWND) (string, bool) {
	if inFront(hwnd) {
		return "already", true
	}
	procSetForegroundWindow.Call(uintptr(hwnd))
	if inFront(hwnd) {
		return "set", true
	}
	if fg := windows.GetForegroundWindow(); fg != 0 {
		me := windows.GetCurrentThreadId()
		fgThread, _ := windows.GetWindowThreadProcessId(fg, nil)
		procAttachThreadInput.Call(uintptr(me), uintptr(fgThread), 1)
		procBringWindowToTop.Call(uintptr(hwnd))
		procSetForegroundWindow.Call(uintptr(hwnd))
		procAttachThreadInput.Call(uintptr(me), uintptr(fgThread), 0)
		if inFront(hwnd) {
			return "attach", true
		}
	}
	procSwitchToThisWindow.Call(uintptr(hwnd), 1)
	if inFront(hwnd) {
		return "switch", true
	}
	return "", false
}

// lockInputThread pins the calling goroutine to one OS thread and gives that
// thread a message queue: AttachThreadInput pairs must run on the same
// thread, and it fails on a thread without a queue.
func lockInputThread() {
	runtime.LockOSThread()
	var msg winMsg
	procPeekMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0, 0) // PM_NOREMOVE
}

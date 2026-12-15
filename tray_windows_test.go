package main

import (
	"log"
	"os"
	"runtime"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/butageek/upfront/internal/policy"
)

// These tests need a desktop: they put an icon in the tray for a moment.
// Build the test binary for Windows and run it there:
//
//	GOOS=windows GOARCH=amd64 go test -c -o upfront.test.exe .

var (
	procShellNotifyIconGetRect = windows.NewLazySystemDLL("shell32.dll").NewProc("Shell_NotifyIconGetRect")
	procCreateCompatibleDC     = gdi32.NewProc("CreateCompatibleDC")
	procSelectObject           = gdi32.NewProc("SelectObject")
	procDeleteDC               = gdi32.NewProc("DeleteDC")
	procGdiFlush               = gdi32.NewProc("GdiFlush")
	procDrawIconEx             = user32.NewProc("DrawIconEx")
)

type notifyIconIdentifier struct {
	size uint32
	hwnd windows.HWND
	id   uint32
	guid windows.GUID
}

func iconOnTray(tr *tray) bool {
	n := notifyIconIdentifier{hwnd: tr.hwnd, id: trayID}
	n.size = uint32(unsafe.Sizeof(n))
	var r windows.Rect
	hr, _, _ := procShellNotifyIconGetRect.Call(uintptr(unsafe.Pointer(&n)), uintptr(unsafe.Pointer(&r)))
	return int32(hr) == 0
}

// eventually waits for cond, as the tray adds and removes asynchronously.
func eventually(cond func() bool) bool {
	for range 50 {
		if cond() {
			return true
		}
		time.Sleep(50 * time.Millisecond)
	}
	return false
}

// pump dispatches the messages queued for this thread once.
func pump() {
	var msg winMsg
	for {
		r, _, _ := procPeekMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0, 1 /* PM_REMOVE */)
		if r == 0 {
			return
		}
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&msg)))
	}
}

// dispatchUntilQuit is watch's loop: GetMessage hands every posted message to
// DispatchMessage, and WM_QUIT (a zero return) is the end. Unlike pump, it
// must not swallow WM_QUIT.
func dispatchUntilQuit() bool {
	for {
		var msg winMsg
		r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if r == 0 {
			return true
		}
		if int32(r) == -1 {
			return false
		}
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&msg)))
	}
}

func TestTray(t *testing.T) {
	runtime.LockOSThread()
	w := newWatcher(policy.Default(), log.New(os.Stderr, "tray test: ", 0), false)
	tr, err := newTray(w)
	if err != nil {
		t.Fatal(err)
	}
	if !eventually(func() bool { return iconOnTray(tr) }) {
		t.Fatal("the icon is not on the tray")
	}

	click := func() {
		procPostMessageW.Call(uintptr(tr.hwnd), wmTray, trayID, wmLButtonUp)
		pump()
	}
	click()
	if !w.paused.Load() {
		t.Fatal("a left click did not pause")
	}
	click()
	if w.paused.Load() {
		t.Fatal("a second left click did not enable")
	}

	// Closing the window is Exit: the icon goes and WM_QUIT ends the loop.
	// That is what `upfront.exe --quit` does, so go through it, and run the
	// same loop watch does.
	quitRunning()
	if !dispatchUntilQuit() {
		t.Fatal("the loop did not end with WM_QUIT after --quit")
	}
	if !eventually(func() bool { return !iconOnTray(tr) }) {
		t.Fatal("the icon is still on the tray after the window was destroyed")
	}
}

// TestMakeIcon draws the icon over magenta: what shows through tells the
// alpha is honored, and where the glyph and the background land tells the
// channel order is right.
func TestMakeIcon(t *testing.T) {
	const size = 32
	for _, tc := range []struct {
		paused bool
		bg     [3]byte // B, G, R
	}{
		{false, [3]byte{0xEB, 0x63, 0x25}},
		{true, [3]byte{0x8B, 0x74, 0x64}},
	} {
		h, err := makeIcon(size, tc.paused)
		if err != nil {
			t.Fatal(err)
		}
		defer procDestroyIcon.Call(h)

		dib, err := createDIB(size, 32)
		if err != nil {
			t.Fatal(err)
		}
		defer procDeleteObject.Call(dib.handle)
		px := unsafe.Slice((*byte)(dib.bits), size*size*4)
		for i := range size * size {
			px[i*4], px[i*4+1], px[i*4+2] = 255, 0, 255 // magenta
			px[i*4+3] = 255
		}
		hdc, _, _ := procCreateCompatibleDC.Call(0)
		old, _, _ := procSelectObject.Call(hdc, dib.handle)
		procDrawIconEx.Call(hdc, 0, 0, h, size, size, 0, 0, 3 /* DI_NORMAL */)
		procSelectObject.Call(hdc, old)
		procDeleteDC.Call(hdc)
		procGdiFlush.Call()

		at := func(x, y int) [3]byte {
			i := (y*size + x) * 4
			return [3]byte{px[i], px[i+1], px[i+2]}
		}
		eq := func(name string, got, want [3]byte) {
			t.Helper()
			if got != want {
				t.Errorf("paused=%v: %s pixel is %#x, want %#x", tc.paused, name, got, want)
			}
		}
		eq("transparent corner", at(0, 0), [3]byte{255, 0, 255})
		eq("background", at(16, 1), tc.bg)
		if tc.paused {
			eq("pause bar", at(11, 16), [3]byte{255, 255, 255})
		} else {
			eq("arrow shaft", at(16, 19), [3]byte{255, 255, 255})
		}
	}
}

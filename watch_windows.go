package main

import (
	"fmt"
	"log"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/butageek/upfront/internal/policy"
)

const (
	eventObjectShow        = 0x8002
	objidWindow            = 0
	childidSelf            = 0
	wineventOutOfContext   = 0x0
	wineventSkipOwnProcess = 0x2
)

// winMsg is user32's MSG: what GetMessageW fills and DispatchMessageW hands
// to the tray window's procedure.
type winMsg struct {
	hwnd    windows.HWND
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	pt      [2]int32
	private uint32
}

type watcher struct {
	cfg       policy.Config
	log       *log.Logger
	verbose   bool
	paused    atomic.Bool // set from the tray: new windows are left alone
	events    chan windows.HWND
	pending   map[windows.HWND]*time.Timer
	lastFront windows.HWND // the window Upfront raised last, to tell its own moves from the user's
	focus     sync.Mutex   // one bring-to-front at a time
	mu        sync.Mutex
}

func newWatcher(cfg policy.Config, logger *log.Logger, verbose bool) *watcher {
	return &watcher{
		cfg:     cfg,
		log:     logger,
		verbose: verbose,
		events:  make(chan windows.HWND, 1024),
		pending: make(map[windows.HWND]*time.Timer),
	}
}

// watch installs the tray icon and the WinEvent hook and pumps messages on this
// goroutine's OS thread: out-of-context events are delivered to the thread
// that set the hook while it waits for messages, and the tray's window gets
// its messages there too. It returns on failure, or when the tray's Exit
// posts WM_QUIT.
func (w *watcher) watch() error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	// Without the tray Upfront still works, so a tray failure is not fatal.
	if _, err := newTray(w); err != nil {
		w.log.Printf("tray icon unavailable: %v", err)
	}

	callback := syscall.NewCallback(func(_ uintptr, _ uint32, hwnd windows.HWND, idObject, idChild int32, _, _ uint32) uintptr {
		if idObject == objidWindow && idChild == childidSelf {
			select {
			case w.events <- hwnd:
			default: // a full queue drops the event rather than stall the hook thread
			}
		}
		return 0
	})
	hook, _, err := procSetWinEventHook.Call(eventObjectShow, eventObjectShow, 0, callback, 0, 0, wineventOutOfContext|wineventSkipOwnProcess)
	if hook == 0 {
		return fmt.Errorf("SetWinEventHook: %w", err)
	}
	defer procUnhookWinEvent.Call(hook)
	w.log.Printf("watching for shown windows (debounce %s)", w.cfg.Debounce())

	var msg winMsg
	for {
		r, _, err := procGetMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(r) == -1 {
			return fmt.Errorf("GetMessage: %w", err)
		}
		if r == 0 { // WM_QUIT
			return nil
		}
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&msg)))
	}
}

// consume schedules each newly shown top-level window for handling once its
// debounce has passed. Nothing is scheduled while paused.
func (w *watcher) consume() {
	for hwnd := range w.events {
		if w.paused.Load() {
			continue
		}
		if hwnd == 0 || !isRoot(hwnd) {
			continue
		}
		w.mu.Lock()
		if _, ok := w.pending[hwnd]; ok {
			w.mu.Unlock()
			continue
		}
		// The foreground window at show time: if it changes before the
		// debounce is over, the user (or Windows) went elsewhere and the
		// window must not be pulled over whatever is in front now.
		fg := windows.GetForegroundWindow()
		w.pending[hwnd] = time.AfterFunc(w.cfg.Debounce(), func() { w.handle(hwnd, fg) })
		w.mu.Unlock()
	}
}

// handle runs on its own goroutine once a window's debounce is over: it
// re-checks the window, since it may have changed or gone in the meantime.
func (w *watcher) handle(hwnd windows.HWND, fgAtShow windows.HWND) {
	w.mu.Lock()
	delete(w.pending, hwnd)
	w.mu.Unlock()
	if !windows.IsWindow(hwnd) {
		return
	}
	if w.paused.Load() {
		return
	}

	info := inspect(hwnd)
	desc := fmt.Sprintf("hwnd=%#x pid=%d %s %q", uintptr(hwnd), info.PID, info.Process, info.Title)
	if reason := w.cfg.Decide(info); reason != "" {
		w.skipf("%s: %s", desc, reason)
		return
	}
	if inFront(hwnd) {
		w.skipf("%s: already in front", desc)
		return
	}
	// If the foreground window moved on since the show, the user (or Windows)
	// went elsewhere and the window must not be pulled over whatever is in
	// front now. A window Upfront raised itself does not count: a second
	// window shown in the meantime still deserves its turn.
	w.mu.Lock()
	ours := w.lastFront
	w.mu.Unlock()
	if fg := windows.GetForegroundWindow(); fg != fgAtShow && fg != ours {
		w.skipf("%s: the foreground window changed during the debounce", desc)
		return
	}

	// Serialized: two attempts at once race each other for the foreground,
	// and each reports the other's window as a failure.
	w.focus.Lock()
	lockInputThread()
	method, ok := bringToFront(hwnd)
	w.focus.Unlock()
	switch {
	case !ok:
		w.log.Printf("FAILED to bring to front %s", desc)
	case method == "already":
		w.skipf("%s: already in front", desc)
	default:
		w.mu.Lock()
		w.lastFront = hwnd
		w.mu.Unlock()
		w.log.Printf("brought to front %s via %s", desc, method)
	}
}

func (w *watcher) skipf(format string, args ...any) {
	if w.verbose {
		w.log.Printf("skip "+format, args...)
	}
}

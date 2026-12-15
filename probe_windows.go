package main

import (
	"fmt"
	"io"
	"strings"
	"syscall"
	"text/tabwriter"

	"golang.org/x/sys/windows"

	"github.com/butageek/upfront/internal/policy"
)

// writeProbe lists every top-level window with Upfront's verdict for it, to
// see what it would do with the windows on the desktop and to tune the lists.
func writeProbe(cfg policy.Config, out io.Writer) error {
	tw := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "HWND\tVERDICT\tCLASS\tPROCESS\tTITLE\tFLAGS")
	// FLAGS: V visible, R root (top-level), O owned, T tool window,
	// N no-activate, C cloaked, M minimized.
	enumWindows(func(hwnd windows.HWND) {
		w := inspect(hwnd)
		verdict := "front"
		if reason := cfg.Decide(w); reason != "" {
			verdict = "skip:" + reason
		}
		fmt.Fprintf(tw, "%#x\t%s\t%s\t%s\t%s\t%s\n", uintptr(hwnd), verdict, w.Class, w.Process, printable(w.Title), flags(w))
	})
	return tw.Flush()
}

// flags spell out what Decide looked at: visible, root (top-level), owned,
// tool window, no-activate, cloaked, minimized.
func flags(w policy.Window) string {
	var b strings.Builder
	mark := func(on bool, c byte) {
		if !on {
			c = '-'
		}
		b.WriteByte(c)
	}
	mark(w.Visible, 'V')
	mark(w.Root, 'R')
	mark(w.Owned, 'O')
	mark(w.ExStyle&policy.WS_EX_TOOLWINDOW != 0, 'T')
	mark(w.ExStyle&policy.WS_EX_NOACTIVATE != 0, 'N')
	mark(w.Cloaked, 'C')
	mark(w.Minimized, 'M')
	return b.String()
}

// printable keeps a title on one line of the table.
func printable(s string) string {
	return strings.NewReplacer("\t", " ", "\n", " ", "\r", " ").Replace(s)
}

func enumWindows(visit func(windows.HWND)) {
	callback := syscall.NewCallback(func(hwnd windows.HWND, _ uintptr) uintptr {
		visit(hwnd)
		return 1
	})
	windows.EnumWindows(callback, nil)
}

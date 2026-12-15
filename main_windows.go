// Upfront is a background helper that brings newly shown application windows
// to the front. Windows starts a new window behind the active one when its
// process has no foreground rights (anything launched by a script, a
// background app, or a hotkey tool), which leaves it flashing in the taskbar.
package main

import (
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"

	"github.com/butageek/upfront/internal/policy"
)

// exitAlreadyRunning is what a second launch exits with.
const exitAlreadyRunning = 2

// Local\ keeps the mutex in this logon session: another session has its own
// desktop and runs its own Upfront.
const instanceMutex = `Local\Upfront.SingleInstance`

func main() {
	os.Exit(run())
}

func run() int {
	dir, err := os.UserConfigDir()
	if err != nil {
		return fatalf("%v", err)
	}
	dir = filepath.Join(dir, "Upfront")

	// One-shot commands print to stdout. Upfront is a GUI-subsystem program
	// (no console flashes at logon), so a terminal only shows this output
	// when it is redirected: `upfront --probe | Out-String`.
	fs := flag.NewFlagSet("upfront", flag.ContinueOnError)
	fs.SetOutput(os.Stdout)
	probe := fs.Bool("probe", false, "list every top-level window with Upfront's verdict for it, then exit")
	quit := fs.Bool("quit", false, "ask the running Upfront to exit (the tray's Exit), then exit")
	install := fs.Bool("install", false, "register Upfront to start at logon, then exit")
	uninstall := fs.Bool("uninstall", false, "remove the logon registration, then exit")
	config := fs.String("config", filepath.Join(dir, "config.json"), "config file (missing means defaults)")
	logPath := fs.String("log", filepath.Join(dir, "upfront.log"), "log file, truncated at start; - for stderr")
	verbose := fs.Bool("v", false, "also log the windows that are skipped, with the reason")
	if err := fs.Parse(os.Args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() > 0 {
		return fatalf("unexpected argument %q", fs.Arg(0))
	}
	modes := 0
	for _, on := range []bool{*probe, *quit, *install, *uninstall} {
		if on {
			modes++
		}
	}
	if modes > 1 {
		return fatalf("-probe, -quit, -install and -uninstall exclude each other")
	}

	cfg, err := policy.Load(*config)
	if err != nil {
		return fatalf("%v", err)
	}
	switch {
	case *probe:
		if err := writeProbe(cfg, os.Stdout); err != nil {
			return fatalf("%v", err)
		}
		return 0
	case *quit:
		quitRunning()
		return 0
	case *install:
		return setAutostart(true)
	case *uninstall:
		return setAutostart(false)
	}
	return runDaemon(cfg, *config, *logPath, *verbose)
}

func runDaemon(cfg policy.Config, configPath, logPath string, verbose bool) int {
	// Before the log is opened: it is truncated, and a second launch must not
	// wipe the log of the instance that is running.
	if err := acquireSingleInstance(); err != nil {
		if errors.Is(err, errAlreadyRunning) {
			fmt.Fprintln(os.Stderr, "upfront: another instance is already running")
			return exitAlreadyRunning
		}
		return fatalf("%v", err)
	}
	logger := newLogger(logPath)
	exe, _ := os.Executable()
	logger.Printf("started pid=%d exe=%q config=%q", os.Getpid(), exe, configPath)

	// So the tray icon is drawn at the taskbar's real size, not scaled.
	// Must precede the tray's window, hence here.
	procSetProcessDPIAware.Call()

	w := newWatcher(cfg, logger, verbose)
	go w.consume()
	if err := w.watch(); err != nil {
		logger.Printf("fatal: %v", err)
		return 1
	}
	logger.Print("exited")
	return 0
}

var errAlreadyRunning = errors.New("another instance is already running")

// acquireSingleInstance takes the mutex this session's Upfront holds for as
// long as it runs.
func acquireSingleInstance() error {
	name, err := windows.UTF16PtrFromString(instanceMutex)
	if err != nil {
		return err
	}
	h, err := windows.CreateMutex(nil, false, name)
	if h == 0 {
		return err
	}
	if errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		windows.CloseHandle(h)
		return errAlreadyRunning
	}
	return nil
}

const logFlags = log.Ldate | log.Ltime | log.Lmicroseconds

func newLogger(path string) *log.Logger {
	if path == "-" {
		return log.New(os.Stderr, "", logFlags)
	}
	f, err := createLog(path)
	if err != nil {
		fmt.Fprintf(os.Stderr, "upfront: %v; logging to stderr\n", err)
		return log.New(os.Stderr, "", logFlags)
	}
	return log.New(f, "", logFlags)
}

func createLog(path string) (*os.File, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	return os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
}

// fatalf reports a setup error on stderr, where a redirected terminal shows
// it, and returns the exit code.
func fatalf(format string, args ...any) int {
	fmt.Fprintf(os.Stderr, "upfront: "+format+"\n", args...)
	return 1
}

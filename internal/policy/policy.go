// Package policy holds Upfront's rules: the config file and the decision
// whether a window is an application window to bring to the front. It is pure
// Go so the rules are testable off Windows.
package policy

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
	"time"
)

// Config is the JSON file at %APPDATA%\Upfront\config.json. Every field is
// optional; a missing file means the defaults.
type Config struct {
	// DebounceMS is how long a window is left alone after it is shown, so it
	// can finish initializing (title, position) before it is handled.
	DebounceMS int `json:"debounce_ms"`
	// Allowlist, when not empty, limits Upfront to these process images.
	Allowlist []string `json:"allowlist"`
	// Denylist excludes process images; it wins over Allowlist.
	Denylist []string `json:"denylist"`
}

const DefaultDebounceMS = 150

func Default() Config {
	return Config{DebounceMS: DefaultDebounceMS}
}

// Load reads the config at path. A missing file is the default config, not an
// error; a file with a typo in a key is, so the mistake is noticed.
func Load(path string) (Config, error) {
	cfg := Default()
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return cfg, nil
	}
	if err != nil {
		return cfg, err
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&cfg); err != nil {
		return cfg, fmt.Errorf("%s: %w", path, err)
	}
	if cfg.DebounceMS < 0 {
		return cfg, fmt.Errorf("%s: debounce_ms must not be negative", path)
	}
	return cfg, nil
}

func (c Config) Debounce() time.Duration {
	return time.Duration(c.DebounceMS) * time.Millisecond
}

// Window is what Upfront knows about a window when deciding.
type Window struct {
	Class     string
	Title     string
	Process   string // image file name such as "notepad.exe"; empty when unknown
	PID       uint32
	ExStyle   uint32
	Visible   bool
	Root      bool // the window is top-level, not a child
	Owned     bool // an owner brings its dialogs and palettes forward itself
	Minimized bool
	Cloaked   bool // drawn as hidden by DWM, the state of suspended UWP apps
}

// Extended-window styles that mark a window as not an application window.
const (
	WS_EX_TOOLWINDOW = 0x00000080
	WS_EX_NOACTIVATE = 0x08000000
)

// shellClasses are the surfaces of the Windows shell itself (taskbar,
// desktop, Start, flyouts, Alt-Tab, the UAC prompt) rather than applications.
var shellClasses = map[string]bool{
	"Shell_TrayWnd":                true,
	"Shell_SecondaryTrayWnd":       true,
	"Shell_ChangeWindowMessageBus": true,
	"Shell_Flyout":                 true,
	"Progman":                      true,
	"WorkerW":                      true,
	"Windows.UI.Core.CoreWindow":   true,
	"Xaml_WindowedPopupClass":      true,
	"Xaml_ExplorerIslandWindow":    true,
	"MultitaskingViewFrame":        true,
	"Credential Dialog Xaml Host":  true,
}

// Decide returns "" when the window is an application window to bring to the
// front, otherwise the reason it is skipped.
func (c Config) Decide(w Window) string {
	switch {
	case !w.Visible:
		return "not-visible"
	case !w.Root:
		return "child"
	case w.Owned:
		return "owned"
	case w.ExStyle&WS_EX_TOOLWINDOW != 0:
		return "toolwindow"
	case w.ExStyle&WS_EX_NOACTIVATE != 0:
		return "noactivate"
	case w.Cloaked:
		return "cloaked"
	case w.Minimized:
		return "minimized"
	case strings.TrimSpace(w.Title) == "":
		return "untitled"
	case shellClasses[w.Class]:
		return "shell"
	case matches(c.Denylist, w.Process):
		return "denied"
	case len(c.Allowlist) > 0 && !matches(c.Allowlist, w.Process):
		return "not-allowed"
	}
	return ""
}

func matches(list []string, image string) bool {
	if image == "" {
		return false
	}
	for _, entry := range list {
		if sameImage(entry, image) {
			return true
		}
	}
	return false
}

// sameImage compares process image names the way people write them: a file
// name, case-insensitively, with or without the .exe suffix.
func sameImage(entry, image string) bool {
	entry, image = strings.ToLower(entry), strings.ToLower(image)
	return strings.TrimSuffix(entry, ".exe") == strings.TrimSuffix(image, ".exe")
}

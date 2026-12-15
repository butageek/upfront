package policy

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestLoadMissingFileIsDefault(t *testing.T) {
	cfg, err := Load(filepath.Join(t.TempDir(), "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(cfg, Default()) {
		t.Fatalf("got %+v, want %+v", cfg, Default())
	}
}

func TestLoad(t *testing.T) {
	tests := []struct {
		name    string
		json    string
		want    Config
		wantErr bool
	}{
		{"empty object keeps defaults", `{}`, Default(), false},
		{
			"lists and debounce",
			`{"debounce_ms": 300, "allowlist": ["chrome.exe"], "denylist": ["Slack.exe", "teams"]}`,
			Config{DebounceMS: 300, Allowlist: []string{"chrome.exe"}, Denylist: []string{"Slack.exe", "teams"}},
			false,
		},
		{"zero debounce", `{"debounce_ms": 0}`, Config{}, false},
		{"negative debounce", `{"debounce_ms": -1}`, Config{}, true},
		{"unknown key", `{"blocklist": []}`, Config{}, true},
		{"not json", `allowlist = []`, Config{}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.json")
			if err := os.WriteFile(path, []byte(tt.json), 0o644); err != nil {
				t.Fatal(err)
			}
			got, err := Load(path)
			if (err != nil) != tt.wantErr {
				t.Fatalf("Load err = %v, wantErr %v", err, tt.wantErr)
			}
			if err == nil && !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("Load = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestDebounce(t *testing.T) {
	if got := Default().Debounce(); got != 150*time.Millisecond {
		t.Fatalf("Debounce = %s", got)
	}
}

func TestDecide(t *testing.T) {
	app := Window{
		Class: "Notepad", Title: "Untitled - Notepad", Process: "notepad.exe", PID: 42,
		Visible: true, Root: true,
	}
	tests := []struct {
		name   string
		cfg    Config
		mutate func(*Window)
		want   string
	}{
		{"application window", Default(), func(*Window) {}, ""},
		{"hidden", Default(), func(w *Window) { w.Visible = false }, "not-visible"},
		{"child", Default(), func(w *Window) { w.Root = false }, "child"},
		{"owned dialog", Default(), func(w *Window) { w.Owned = true }, "owned"},
		{"tool window", Default(), func(w *Window) { w.ExStyle = WS_EX_TOOLWINDOW }, "toolwindow"},
		{"no-activate", Default(), func(w *Window) { w.ExStyle = WS_EX_NOACTIVATE | 0x100 }, "noactivate"},
		{"cloaked", Default(), func(w *Window) { w.Cloaked = true }, "cloaked"},
		{"minimized", Default(), func(w *Window) { w.Minimized = true }, "minimized"},
		{"untitled", Default(), func(w *Window) { w.Title = "" }, "untitled"},
		{"blank title", Default(), func(w *Window) { w.Title = " \t" }, "untitled"},
		{"taskbar", Default(), func(w *Window) { w.Class = "Shell_TrayWnd"; w.Process = "explorer.exe" }, "shell"},
		{"file explorer is an app", Default(), func(w *Window) { w.Class = "CabinetWClass"; w.Process = "explorer.exe" }, ""},
		{"uwp frame is an app", Default(), func(w *Window) { w.Class = "ApplicationFrameWindow"; w.Process = "ApplicationFrameHost.exe" }, ""},
		{
			"denied, case-insensitive, with or without .exe",
			Config{Denylist: []string{"NotePad", "slack.EXE"}},
			func(*Window) {},
			"denied",
		},
		{
			"denylist wins over allowlist",
			Config{Allowlist: []string{"notepad.exe"}, Denylist: []string{"notepad"}},
			func(*Window) {},
			"denied",
		},
		{
			"allowlist lets it through",
			Config{Allowlist: []string{"Notepad.exe"}},
			func(*Window) {},
			"",
		},
		{
			"allowlist excludes it",
			Config{Allowlist: []string{"chrome.exe"}},
			func(*Window) {},
			"not-allowed",
		},
		{
			"allowlist excludes an unknown process",
			Config{Allowlist: []string{"notepad.exe"}},
			func(w *Window) { w.Process = "" },
			"not-allowed",
		},
		{
			"unknown process without lists",
			Default(),
			func(w *Window) { w.Process = "" },
			"",
		},
		{
			"unknown process never matches the denylist",
			Config{Denylist: []string{""}},
			func(w *Window) { w.Process = "" },
			"",
		},
		{
			"no lists means everything",
			Config{},
			func(*Window) {},
			"",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := app
			tt.mutate(&w)
			if got := tt.cfg.Decide(w); got != tt.want {
				t.Fatalf("Decide = %q, want %q", got, tt.want)
			}
		})
	}
}

// The order of the checks decides which reason is reported when several apply.
func TestDecideReportsTheFirstReason(t *testing.T) {
	w := Window{Visible: true, Root: true, Owned: true, ExStyle: WS_EX_TOOLWINDOW, Title: ""}
	if got := Default().Decide(w); got != "owned" {
		t.Fatalf("Decide = %q, want owned", got)
	}
	w.Owned = false
	if got := Default().Decide(w); got != "toolwindow" {
		t.Fatalf("Decide = %q, want toolwindow", got)
	}
}

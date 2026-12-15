package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"

	"golang.org/x/sys/windows/registry"
)

const (
	runKey   = `Software\Microsoft\Windows\CurrentVersion\Run`
	runValue = "Upfront"
)

// setAutostart adds or removes the per-user Run entry that starts Upfront at
// logon. It records the exe where it is, so put it in place first.
func setAutostart(enable bool) int {
	k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.SET_VALUE)
	if err != nil {
		return fatalf("open HKCU\\%s: %v", runKey, err)
	}
	defer k.Close()

	if !enable {
		err := k.DeleteValue(runValue)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fatalf("delete %s: %v", runValue, err)
		}
		fmt.Println("Upfront will not start at logon")
		return 0
	}
	exe, err := os.Executable()
	if err != nil {
		return fatalf("%v", err)
	}
	if err := k.SetStringValue(runValue, `"`+exe+`"`); err != nil {
		return fatalf("set %s: %v%s", runValue, err, blockedHint(err))
	}
	fmt.Printf("Upfront will start at logon: %s\n", exe)
	return 0
}

// An autorun entry written by an unsigned background program is a shape
// security software blocks; FortiEDR did during development. The Windows
// Application event log names the blocker.
func blockedHint(err error) string {
	if errors.Is(err, os.ErrPermission) {
		return "\nSecurity software may have blocked it; the Windows Application event log says which.\n" +
			"A shortcut in the Startup folder (shell:startup) starts Upfront at logon too."
	}
	return ""
}

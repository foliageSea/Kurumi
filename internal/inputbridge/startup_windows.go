//go:build windows

package inputbridge

import (
	"errors"
	"fmt"
	"os"

	"golang.org/x/sys/windows/registry"
)

const (
	runRegPath   = `Software\Microsoft\Windows\CurrentVersion\Run`
	runValueName = "KurumiInputAgent"
)

// IsAutoStartEnabled reports whether the child-session input agent auto-launch entry is registered.
func IsAutoStartEnabled() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, runRegPath, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	val, _, err := k.GetStringValue(runValueName)
	return err == nil && val != ""
}

// SetAutoStartEnabled registers or removes the current-user Run entry for the child-session input agent.
// Because the agent runs with --only-child-session, it exits immediately on the primary desktop
// and stays active only when a Windows Child Session logs in.
func SetAutoStartEnabled(enable bool) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, runRegPath, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()

	if !enable {
		err := k.DeleteValue(runValueName)
		if errors.Is(err, registry.ErrNotExist) {
			return nil
		}
		return err
	}

	exe, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := fmt.Sprintf(`"%s" --input-agent --only-child-session`, exe)
	return k.SetStringValue(runValueName, cmd)
}

// ManualLaunchCommand returns a command string the user can paste into Win+R inside
// an already-running child session to attach the input agent immediately.
func ManualLaunchCommand() string {
	exe, err := os.Executable()
	if err != nil || exe == "" {
		return "Kurumi.exe --input-agent"
	}
	return fmt.Sprintf(`"%s" --input-agent`, exe)
}

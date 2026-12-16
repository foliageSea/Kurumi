package inputbridge

import (
	"context"
	_ "embed"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
	"kurumi/internal/childsession"
)

//go:embed launch.ps1
var launchScript string

// Local namespace: one combined input/control agent per interactive session.
func AcquireAgent() (func(), error) {
	name, err := windows.UTF16PtrFromString(`Local\Kurumi.InputControlAgent`)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateMutex(nil, false, name)
	if err != nil {
		if h != 0 {
			windows.CloseHandle(h)
		}
		if err == windows.ERROR_ALREADY_EXISTS {
			return nil, nil
		}
		return nil, err
	}
	return func() { windows.CloseHandle(h) }, nil
}

// LaunchChildAgent uses the current user’s interactive token, never a stored password.
func LaunchChildAgent() error {
	sid, active, err := childsession.GetChildSessionID()
	if err != nil {
		return err
	}
	current, err := childsession.GetCurrentSessionID()
	if err != nil {
		return err
	}
	if !active || sid == current {
		return fmt.Errorf("尚未检测到独立子会话")
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	procs, err := childsession.ListSessionProcesses(sid)
	if err != nil {
		return err
	}
	for _, p := range procs {
		if strings.EqualFold(p.ExePath, exe) {
			return fmt.Errorf("子会话已有 Kurumi 进程，等待代理连接")
		}
	}
	system, err := windows.GetSystemDirectory()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, filepath.Join(system, "WindowsPowerShell", "v1.0", "powershell.exe"), "-NoProfile", "-NonInteractive", "-Command", launchScript)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	cmd.Env = append(os.Environ(), fmt.Sprintf("KURUMI_CHILD_ID=%d", sid), "KURUMI_AGENT_EXE="+exe)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("启动代理失败: %w %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

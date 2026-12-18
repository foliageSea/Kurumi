//go:build windows

package childsession

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const (
	rdpClientRegPath           = `Software\Microsoft\Terminal Server Client`
	suppressWhenMinimizedValue = "RemoteDesktop_SuppressWhenMinimized"
	suppressModeKeepRendering  = 2
)

// EnvReport summarizes system readiness for running Windows Child Sessions.
type EnvReport struct {
	OSProductName          string
	EditionID              string
	BuildNumber            string
	EditionSupported       bool
	IsElevated             bool
	ChildSessionsEnabled   bool
	ChildSessionCheckErr   string
	SuppressMinimizedOK    bool
	SuppressMinimizedValue uint32
	RDPFrameLimit          RDPFrameLimit
	RDPFrameLimitErr       string
	MstscaxPresent         bool
	AtlPresent             bool
	CurrentSessionID       uint32
	ChildSessionID         uint32
	HasActiveChildSession  bool
	ChildSessionState      SessionConnectState
}

// Ready returns true when the machine meets all prerequisites for launching a child session.
func (r EnvReport) Ready() bool {
	return r.EditionSupported && r.ChildSessionsEnabled && r.MstscaxPresent && r.AtlPresent
}

// CheckEnvironment inspects OS SKU, privileges, WTS child session status, registry keep-alive flag, and DLLs.
func CheckEnvironment() EnvReport {
	rep := EnvReport{
		ChildSessionState: StateUnknown,
	}

	// Read Windows product/edition info.
	if k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\Windows NT\CurrentVersion`, registry.QUERY_VALUE); err == nil {
		defer k.Close()
		if v, _, err := k.GetStringValue("ProductName"); err == nil {
			rep.OSProductName = v
		}
		if v, _, err := k.GetStringValue("EditionID"); err == nil {
			rep.EditionID = v
		}
		if v, _, err := k.GetStringValue("CurrentBuildNumber"); err == nil {
			rep.BuildNumber = v
			// Windows 11 reports ProductName="Windows 10 ..." in registry; normalize display for build >= 22000.
			if strings.HasPrefix(rep.OSProductName, "Windows 10") && len(v) >= 5 && v >= "22000" {
				rep.OSProductName = strings.Replace(rep.OSProductName, "Windows 10", "Windows 11", 1)
			}
		}
	}

	edLower := strings.ToLower(rep.EditionID)
	// Windows Home / Core SKUs do not support RDS Child Sessions.
	rep.EditionSupported = edLower != "" && !strings.Contains(edLower, "core") && !strings.Contains(edLower, "home")

	// Check elevation.
	rep.IsElevated = windows.GetCurrentProcessToken().IsElevated()

	// Check WTS child session enablement.
	enabled, err := IsChildSessionsEnabled()
	if err != nil {
		rep.ChildSessionCheckErr = err.Error()
	} else {
		rep.ChildSessionsEnabled = enabled
	}

	// Check RemoteDesktop_SuppressWhenMinimized registry key (HKCU first, fallback HKLM).
	if v, ok := readSuppressValue(registry.CURRENT_USER); ok {
		rep.SuppressMinimizedValue = v
		rep.SuppressMinimizedOK = (v == suppressModeKeepRendering)
	} else if v, ok := readSuppressValue(registry.LOCAL_MACHINE); ok {
		rep.SuppressMinimizedValue = v
		rep.SuppressMinimizedOK = (v == suppressModeKeepRendering)
	}

	if limit, err := ReadRDPFrameLimit(); err != nil {
		rep.RDPFrameLimitErr = err.Error()
	} else {
		rep.RDPFrameLimit = limit
	}

	// Check required system DLLs.
	sysDir, _ := windows.GetSystemDirectory()
	if sysDir != "" {
		_, err1 := os.Stat(filepath.Join(sysDir, "mstscax.dll"))
		rep.MstscaxPresent = err1 == nil
		_, err2 := os.Stat(filepath.Join(sysDir, "atl.dll"))
		rep.AtlPresent = err2 == nil
	}

	// Query current & child session IDs.
	if sid, err := GetCurrentSessionID(); err == nil {
		rep.CurrentSessionID = sid
	}
	if cid, active, err := GetChildSessionID(); err == nil && active {
		rep.ChildSessionID = cid
		rep.HasActiveChildSession = true
		if st, err := QuerySessionState(cid); err == nil {
			rep.ChildSessionState = st
		}
	}

	return rep
}

func readSuppressValue(root registry.Key) (uint32, bool) {
	k, err := registry.OpenKey(root, rdpClientRegPath, registry.QUERY_VALUE)
	if err != nil {
		return 0, false
	}
	defer k.Close()
	v, _, err := k.GetIntegerValue(suppressWhenMinimizedValue)
	if err != nil {
		return 0, false
	}
	return uint32(v), true
}

// EnsureSuppressWhenMinimized writes RemoteDesktop_SuppressWhenMinimized = 2
// to HKCU (and HKLM when elevated) so RDP continues rendering when minimized or hidden.
func EnsureSuppressWhenMinimized() error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, rdpClientRegPath, registry.SET_VALUE)
	if err != nil {
		return fmt.Errorf("写入 HKCU 防最小化注册表失败: %w", err)
	}
	defer k.Close()
	if err := k.SetDWordValue(suppressWhenMinimizedValue, suppressModeKeepRendering); err != nil {
		return fmt.Errorf("设置 RemoteDesktop_SuppressWhenMinimized 失败: %w", err)
	}

	// Best-effort also write HKLM if currently elevated.
	if windows.GetCurrentProcessToken().IsElevated() {
		if lk, _, err := registry.CreateKey(registry.LOCAL_MACHINE, rdpClientRegPath, registry.SET_VALUE); err == nil {
			_ = lk.SetDWordValue(suppressWhenMinimizedValue, suppressModeKeepRendering)
			_ = lk.Close()
		}
	}
	return nil
}

// EnsureChildSessionReady applies the registry fix and enables Windows Child Sessions.
// Returns ErrElevationRequired if WTSEnableChildSessions requires UAC elevation.
func EnsureChildSessionReady() error {
	if err := EnsureSuppressWhenMinimized(); err != nil {
		return err
	}
	enabled, err := IsChildSessionsEnabled()
	if err != nil {
		return err
	}
	if !enabled {
		if err := EnableChildSessions(true); err != nil {
			return err
		}
	}
	return nil
}

var (
	modShell32          = windows.NewLazySystemDLL("shell32.dll")
	procShellExecuteExW = modShell32.NewProc("ShellExecuteExW")
)

type shellExecuteInfoW struct {
	cbSize         uint32
	fMask          uint32
	hwnd           uintptr
	lpVerb         *uint16
	lpFile         *uint16
	lpParameters   *uint16
	lpDirectory    *uint16
	nShow          int32
	hInstApp       uintptr
	lpIDList       uintptr
	lpClass        *uint16
	hkeyClass      uintptr
	dwHotKey       uint32
	hIconOrMonitor uintptr
	hProcess       windows.Handle
}

const (
	seeMaskNoCloseProcess = 0x00000040
	swHide                = 0
)

// ElevateEnableChildSessions re-launches the current executable with UAC ("runas")
// and the "--enable-child-session" flag to enable child sessions and registry keep-alive,
// then waits for completion and verifies the result.
func ElevateEnableChildSessions() error {
	if err := runElevatedHelper("--enable-child-session"); err != nil {
		return fmt.Errorf("提权启用子会话失败: %w", err)
	}
	// The elevated token may belong to another admin account.
	_ = EnsureSuppressWhenMinimized()
	return nil
}

func runElevatedHelper(arg string) error {
	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("无法获取程序路径: %w", err)
	}
	verb, err := windows.UTF16PtrFromString("runas")
	if err != nil {
		return err
	}
	file, err := windows.UTF16PtrFromString(exe)
	if err != nil {
		return err
	}
	params, err := windows.UTF16PtrFromString(arg)
	if err != nil {
		return err
	}

	sei := shellExecuteInfoW{
		cbSize:       uint32(unsafe.Sizeof(shellExecuteInfoW{})),
		fMask:        seeMaskNoCloseProcess,
		lpVerb:       verb,
		lpFile:       file,
		lpParameters: params,
		nShow:        swHide,
	}

	r1, _, lastErr := procShellExecuteExW.Call(uintptr(unsafe.Pointer(&sei)))
	if r1 == 0 {
		if errors.Is(lastErr, windows.ERROR_CANCELLED) {
			return errors.New("已取消管理员权限授权（UAC）")
		}
		return fmt.Errorf("请求管理员提权失败: %w", lastErr)
	}
	if sei.hProcess == 0 {
		return errors.New("无法获取管理员辅助进程句柄")
	}
	defer windows.CloseHandle(sei.hProcess)
	status, err := windows.WaitForSingleObject(sei.hProcess, 15_000)
	if err != nil {
		return fmt.Errorf("等待管理员辅助进程失败: %w", err)
	}
	if status != windows.WAIT_OBJECT_0 {
		return fmt.Errorf("未能确认管理员辅助进程已完成（等待状态 %d）", status)
	}
	var exitCode uint32
	if err := windows.GetExitCodeProcess(sei.hProcess, &exitCode); err != nil {
		return fmt.Errorf("读取管理员辅助进程退出码失败: %w", err)
	}
	if exitCode != 0 {
		return fmt.Errorf("管理员辅助进程失败（退出码 %d）", exitCode)
	}
	return nil
}

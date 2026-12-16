//go:build windows

package agentctrl

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	cfUnicodeText = 13
	gmemMoveable  = 0x0002
	swRestore     = 9
)

var (
	modUser32Desk             = windows.NewLazySystemDLL("user32.dll")
	procWindowOwner           = modUser32Desk.NewProc("GetWindow")
	procStyle                 = modUser32Desk.NewProc("GetWindowLongW")
	procEnumWindows           = modUser32Desk.NewProc("EnumWindows")
	procIsWindow              = modUser32Desk.NewProc("IsWindow")
	procIsWindowVisible       = modUser32Desk.NewProc("IsWindowVisible")
	procIsIconic              = modUser32Desk.NewProc("IsIconic")
	procGetWindowTextLengthW  = modUser32Desk.NewProc("GetWindowTextLengthW")
	procGetWindowTextW        = modUser32Desk.NewProc("GetWindowTextW")
	procGetClassNameW         = modUser32Desk.NewProc("GetClassNameW")
	procGetWindowRect         = modUser32Desk.NewProc("GetWindowRect")
	procGetWindowThreadProcID = modUser32Desk.NewProc("GetWindowThreadProcessId")
	procGetForegroundWindow   = modUser32Desk.NewProc("GetForegroundWindow")
	procShowWindow            = modUser32Desk.NewProc("ShowWindow")
	procSetForegroundWindow   = modUser32Desk.NewProc("SetForegroundWindow")
	procOpenClipboard         = modUser32Desk.NewProc("OpenClipboard")
	procCloseClipboard        = modUser32Desk.NewProc("CloseClipboard")
	procEmptyClipboard        = modUser32Desk.NewProc("EmptyClipboard")
	procGetClipboardData      = modUser32Desk.NewProc("GetClipboardData")
	procSetClipboardData      = modUser32Desk.NewProc("SetClipboardData")

	modKernel32Desk  = windows.NewLazySystemDLL("kernel32.dll")
	procGlobalAlloc  = modKernel32Desk.NewProc("GlobalAlloc")
	procGlobalFree   = modKernel32Desk.NewProc("GlobalFree")
	procGlobalLock   = modKernel32Desk.NewProc("GlobalLock")
	procGlobalUnlock = modKernel32Desk.NewProc("GlobalUnlock")
)

type winRect struct {
	Left, Top, Right, Bottom int32
}

// Windows callbacks are never freed by Go. Reuse one for all synchronous enumerations.
var enumMu sync.Mutex
var enumList []WindowInfo
var enumFG uintptr
var enumCallback = syscall.NewCallback(func(hwnd uintptr, _ uintptr) uintptr {
	vis, _, _ := procIsWindowVisible.Call(hwnd)
	if vis == 0 {
		return 1
	}
	titleLen, _, _ := procGetWindowTextLengthW.Call(hwnd)
	if titleLen == 0 {
		return 1
	}
	titleBuf := make([]uint16, titleLen+1)
	procGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&titleBuf[0])), uintptr(len(titleBuf)))
	title := strings.TrimSpace(windows.UTF16ToString(titleBuf))
	if title == "" {
		return 1
	}

	classBuf := make([]uint16, 256)
	procGetClassNameW.Call(hwnd, uintptr(unsafe.Pointer(&classBuf[0])), uintptr(len(classBuf)))
	className := windows.UTF16ToString(classBuf)

	var r winRect
	procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&r)))
	w := int(r.Right - r.Left)
	h := int(r.Bottom - r.Top)
	if w <= 0 && h <= 0 {
		return 1
	}

	var pid uint32
	procGetWindowThreadProcID.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	iconic, _, _ := procIsIconic.Call(hwnd)

	owner, _, _ := procWindowOwner.Call(hwnd, 4)      // GW_OWNER
	style, _, _ := procStyle.Call(hwnd, ^uintptr(15)) // GWL_STYLE (-16)
	ex, _, _ := procStyle.Call(hwnd, ^uintptr(19))    // GWL_EXSTYLE (-20)
	enumList = append(enumList, WindowInfo{
		OwnerHWND: uint64(owner), ToolWindow: ex&0x80 != 0, // WS_EX_TOOLWINDOW
		Popup:     style&0x80000000 != 0 && style&0x00c00000 == 0, // WS_POPUP without caption
		Exe:       processExe(pid),
		HWND:      uint64(hwnd),
		Title:     title,
		ClassName: className,
		PID:       pid,
		X:         int(r.Left),
		Y:         int(r.Top),
		Width:     w,
		Height:    h,
		Minimized: iconic != 0,
		Focused:   hwnd == enumFG,
	})
	return 1
})

func handleWindowList() (*WindowListResult, error) {
	enumMu.Lock()
	defer enumMu.Unlock()
	enumFG, _, _ = procGetForegroundWindow.Call()
	procEnumWindows.Call(enumCallback, 0)
	list := enumList
	enumList = nil
	return &WindowListResult{Windows: list}, nil
}

func processExe(pid uint32) string {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return ""
	}
	defer windows.CloseHandle(h)
	var buf [1024]uint16
	n := uint32(len(buf))
	if windows.QueryFullProcessImageName(h, 0, &buf[0], &n) != nil {
		return ""
	}
	return filepath.Base(windows.UTF16ToString(buf[:n]))
}

func handleWindowFocus(p WindowFocusParams) error {
	if p.HWND == 0 {
		return fmt.Errorf("hwnd 无效")
	}
	hwnd := uintptr(p.HWND)
	ok, _, _ := procIsWindow.Call(hwnd)
	if ok == 0 {
		return fmt.Errorf("窗口句柄 0x%X 不存在或已关闭", p.HWND)
	}
	if iconic, _, _ := procIsIconic.Call(hwnd); iconic != 0 {
		procShowWindow.Call(hwnd, swRestore)
	}
	procSetForegroundWindow.Call(hwnd)
	for i := 0; i < 20; i++ {
		if foreground() == p.HWND {
			return nil
		}
		time.Sleep(20 * time.Millisecond)
	}
	return fmt.Errorf("FOCUS_NOT_ACQUIRED: 请求窗口 %d，实际前台 %d", p.HWND, foreground())
}

func handleClipboardGet() (*ClipboardResult, error) {
	ok, _, err := procOpenClipboard.Call(0)
	if ok == 0 {
		return nil, fmt.Errorf("OpenClipboard 失败: %w", err)
	}
	defer procCloseClipboard.Call()

	hMem, _, _ := procGetClipboardData.Call(cfUnicodeText)
	if hMem == 0 {
		return &ClipboardResult{Text: ""}, nil
	}
	ptr, _, _ := procGlobalLock.Call(hMem)
	if ptr == 0 {
		return &ClipboardResult{Text: ""}, nil
	}
	defer procGlobalUnlock.Call(hMem)

	text := windows.UTF16PtrToString((*uint16)(unsafe.Pointer(ptr)))
	return &ClipboardResult{Text: text}, nil
}

func handleClipboardSet(p ClipboardSetParams) error {
	ok, _, err := procOpenClipboard.Call(0)
	if ok == 0 {
		return fmt.Errorf("OpenClipboard 失败: %w", err)
	}
	defer procCloseClipboard.Call()

	procEmptyClipboard.Call()

	u16 := utf16.Encode([]rune(p.Text))
	u16 = append(u16, 0)
	byteLen := uintptr(len(u16) * 2)

	hMem, _, allocErr := procGlobalAlloc.Call(gmemMoveable, byteLen)
	if hMem == 0 {
		return fmt.Errorf("GlobalAlloc 失败: %w", allocErr)
	}

	ptr, _, lockErr := procGlobalLock.Call(hMem)
	if ptr == 0 {
		procGlobalFree.Call(hMem)
		return fmt.Errorf("GlobalLock 失败: %w", lockErr)
	}
	dst := unsafe.Slice((*uint16)(unsafe.Pointer(ptr)), len(u16))
	copy(dst, u16)
	procGlobalUnlock.Call(hMem)

	r, _, setErr := procSetClipboardData.Call(cfUnicodeText, hMem)
	if r == 0 {
		procGlobalFree.Call(hMem)
		return fmt.Errorf("SetClipboardData 失败: %w", setErr)
	}
	return nil
}

func handleAppLaunch(p AppLaunchParams) (*AppLaunchResult, error) {
	path := strings.TrimSpace(p.Path)
	if path == "" {
		return nil, fmt.Errorf("path 不能为空")
	}
	cmd := exec.Command(path, p.Args...)
	if dir := strings.TrimSpace(p.WorkDir); dir != "" {
		cmd.Dir = dir
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("启动应用失败: %w", err)
	}
	pid := 0
	if cmd.Process != nil {
		pid = cmd.Process.Pid
		go func() {
			_ = cmd.Wait()
		}()
	}
	return &AppLaunchResult{PID: pid}, nil
}

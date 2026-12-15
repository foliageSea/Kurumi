//go:build windows

package childsession

import (
	"errors"
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	wtsCurrentServerHandle uintptr = 0
	wtsConnectStateClass   uint32  = 8
	invalidSessionID       uint32  = 0xFFFFFFFF
)

// SessionConnectState mirrors WTS_CONNECTSTATE_CLASS.
type SessionConnectState uint32

const (
	StateActive       SessionConnectState = 0
	StateConnected    SessionConnectState = 1
	StateConnectQuery SessionConnectState = 2
	StateShadow       SessionConnectState = 3
	StateDisconnected SessionConnectState = 4
	StateIdle         SessionConnectState = 5
	StateListen       SessionConnectState = 6
	StateReset        SessionConnectState = 7
	StateDown         SessionConnectState = 8
	StateInit         SessionConnectState = 9
	StateUnknown      SessionConnectState = 0xFFFFFFFF
)

// String returns a Chinese human-readable label for the WTS session state.
func (s SessionConnectState) String() string {
	switch s {
	case StateActive:
		return "活跃运行中"
	case StateConnected:
		return "已连接"
	case StateConnectQuery:
		return "正在建立连接"
	case StateShadow:
		return "影子模式"
	case StateDisconnected:
		return "已断开（后台残留）"
	case StateIdle:
		return "空闲"
	case StateListen:
		return "监听中"
	case StateReset:
		return "重置中"
	case StateDown:
		return "已停止"
	case StateInit:
		return "初始化中"
	default:
		return "未创建"
	}
}

var (
	modWtsapi32                 = windows.NewLazySystemDLL("wtsapi32.dll")
	procWTSEnableChildSessions  = modWtsapi32.NewProc("WTSEnableChildSessions")
	procWTSIsChildSessions      = modWtsapi32.NewProc("WTSIsChildSessionsEnabled")
	procWTSGetChildSessionId    = modWtsapi32.NewProc("WTSGetChildSessionId")
	procWTSDisconnectSession    = modWtsapi32.NewProc("WTSDisconnectSession")
	procWTSLogoffSession        = modWtsapi32.NewProc("WTSLogoffSession")
	procWTSQuerySessionInfoW    = modWtsapi32.NewProc("WTSQuerySessionInformationW")
	procWTSFreeMemory           = modWtsapi32.NewProc("WTSFreeMemory")
	modKernel32                 = windows.NewLazySystemDLL("kernel32.dll")
	procProcessIdToSessionId    = modKernel32.NewProc("ProcessIdToSessionId")
	procK32GetProcessMemoryInfo = modKernel32.NewProc("K32GetProcessMemoryInfo")
)

// ErrElevationRequired indicates an administrative privilege is required (e.g., enabling child sessions).
var ErrElevationRequired = errors.New("需要管理员权限才能修改系统子会话设置")

// IsChildSessionsEnabled queries whether Windows RDS Child Sessions are enabled.
func IsChildSessionsEnabled() (bool, error) {
	if err := procWTSIsChildSessions.Find(); err != nil {
		return false, fmt.Errorf("系统不支持 WTSIsChildSessionsEnabled: %w", err)
	}
	var enabled uint32
	r1, _, lastErr := procWTSIsChildSessions.Call(uintptr(unsafe.Pointer(&enabled)))
	if r1 == 0 {
		return false, fmt.Errorf("WTSIsChildSessionsEnabled 失败: %w", lastErr)
	}
	return enabled != 0, nil
}

// EnableChildSessions enables or disables Windows RDS Child Sessions.
// Typically requires elevation (Administrator privileges).
func EnableChildSessions(enable bool) error {
	if err := procWTSEnableChildSessions.Find(); err != nil {
		return fmt.Errorf("系统不支持 WTSEnableChildSessions: %w", err)
	}
	var flag uintptr
	if enable {
		flag = 1
	}
	r1, _, lastErr := procWTSEnableChildSessions.Call(flag)
	if r1 == 0 {
		if errors.Is(lastErr, windows.ERROR_ACCESS_DENIED) {
			return ErrElevationRequired
		}
		return fmt.Errorf("WTSEnableChildSessions 失败: %w", lastErr)
	}
	return nil
}

// GetChildSessionID returns the active child session ID associated with the current session.
// If no child session currently exists, active is false and err is nil.
func GetChildSessionID() (sessionID uint32, active bool, err error) {
	if err := procWTSGetChildSessionId.Find(); err != nil {
		return 0, false, fmt.Errorf("系统不支持 WTSGetChildSessionId: %w", err)
	}
	sessionID = invalidSessionID
	r1, _, lastErr := procWTSGetChildSessionId.Call(uintptr(unsafe.Pointer(&sessionID)))
	if r1 == 0 {
		// ERROR_NOT_FOUND / ERROR_INVALID_PARAMETER often occurs when no child session exists.
		if errors.Is(lastErr, windows.ERROR_NOT_FOUND) || errors.Is(lastErr, windows.ERROR_NO_SUCH_LOGON_SESSION) {
			return 0, false, nil
		}
		return 0, false, fmt.Errorf("WTSGetChildSessionId 失败: %w", lastErr)
	}
	if sessionID == invalidSessionID || sessionID == 0 {
		return 0, false, nil
	}
	return sessionID, true, nil
}

// GetCurrentSessionID returns the WTS session ID of the current process.
func GetCurrentSessionID() (uint32, error) {
	pid := windows.GetCurrentProcessId()
	return ProcessSessionID(pid)
}

// ProcessSessionID returns the WTS session ID for any PID.
func ProcessSessionID(pid uint32) (uint32, error) {
	var sid uint32
	r1, _, lastErr := procProcessIdToSessionId.Call(uintptr(pid), uintptr(unsafe.Pointer(&sid)))
	if r1 == 0 {
		return 0, lastErr
	}
	return sid, nil
}

// QuerySessionState returns the WTS connect state of the specified session.
func QuerySessionState(sessionID uint32) (SessionConnectState, error) {
	if sessionID == 0 || sessionID == invalidSessionID {
		return StateUnknown, nil
	}
	var buf unsafe.Pointer
	var bytesReturned uint32
	r1, _, lastErr := procWTSQuerySessionInfoW.Call(
		wtsCurrentServerHandle,
		uintptr(sessionID),
		uintptr(wtsConnectStateClass),
		uintptr(unsafe.Pointer(&buf)),
		uintptr(unsafe.Pointer(&bytesReturned)),
	)
	if r1 == 0 {
		return StateUnknown, lastErr
	}
	defer procWTSFreeMemory.Call(uintptr(buf))
	if buf == nil || bytesReturned < 4 {
		return StateUnknown, nil
	}
	state := *(*uint32)(buf)
	return SessionConnectState(state), nil
}

// DisconnectSession disconnects the specified WTS session without logging it off.
func DisconnectSession(sessionID uint32) error {
	if sessionID == 0 || sessionID == invalidSessionID {
		return nil
	}
	r1, _, lastErr := procWTSDisconnectSession.Call(wtsCurrentServerHandle, uintptr(sessionID), 0)
	if r1 == 0 {
		return fmt.Errorf("WTSDisconnectSession 失败: %w", lastErr)
	}
	return nil
}

// ChildSessionExists checks the actual WTS session list, not the cached child ID.
// A failed enumeration is not evidence that the session has disappeared.
func ChildSessionExists(id uint32) (bool, error) {
	// The child association can outlive the session list entry, or vice versa.
	if child, active, err := GetChildSessionID(); err != nil || (active && child == id) {
		return active && child == id, err
	}
	var sessions *windows.WTS_SESSION_INFO
	var count uint32
	if err := windows.WTSEnumerateSessions(0, 0, 1, &sessions, &count); err != nil {
		return false, fmt.Errorf("无法确认会话是否已释放: %w", err)
	}
	defer windows.WTSFreeMemory(uintptr(unsafe.Pointer(sessions)))
	for _, session := range unsafe.Slice(sessions, count) {
		if session.SessionID == id {
			return true, nil
		}
	}
	return false, nil
}

// LogoffSession logs off the specified WTS session, terminating all processes inside it.
func LogoffSession(sessionID uint32) error {
	if sessionID == 0 || sessionID == invalidSessionID {
		return nil
	}
	r1, _, lastErr := procWTSLogoffSession.Call(wtsCurrentServerHandle, uintptr(sessionID), 0)
	if r1 == 0 {
		return fmt.Errorf("WTSLogoffSession 失败: %w", lastErr)
	}
	return nil
}

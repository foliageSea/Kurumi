//go:build windows

package rdphost

import "kurumi/internal/config"

// State represents the lifecycle state of the child session RDP host window.
type State int

const (
	StateStopped State = iota
	StateStarting
	StateConnecting
	StateConnected
	StateDisconnecting
	StateError
)

// String returns a Chinese human-readable description of State.
func (s State) String() string {
	switch s {
	case StateStopped:
		return "未启动"
	case StateStarting:
		return "正在初始化窗口"
	case StateConnecting:
		return "正在连接子会话"
	case StateConnected:
		return "已连接运行中"
	case StateDisconnecting:
		return "正在断开"
	case StateError:
		return "连接异常"
	default:
		return "未知"
	}
}

// Options configures a newly started child session host window.
type Options struct {
	Title              string
	DesktopWidth       int
	DesktopHeight      int
	ColorDepth         int
	SmartSizing        bool
	AudioMode          config.AudioMode
	EnableHardwareMode bool
	RedirectClipboard  bool
	DisableWallpaper   bool
	AlwaysOnTop        bool
	StartHidden        bool
	HideMode           config.HideMode
	RDPRelativeMouse   bool
	MouseSensitivity   float64
	MouseLockShortcut  string
}

// Snapshot summarizes the live state of the RDP host window.
type Snapshot struct {
	State          State
	Visible        bool
	AlwaysOnTop    bool
	HideMode       config.HideMode
	Width          int
	Height         int
	ScalePct       int
	MouseLocked    bool
	RawMouseActive bool
	LastError      string
}

// Callbacks receives thread-safe notifications from the RDP host STA thread.
// Implementations must not block the host message pump.
type Callbacks struct {
	OnStateChange func(snap Snapshot)
	OnHiddenByX   func()
	OnLog         func(level, msg string)
}

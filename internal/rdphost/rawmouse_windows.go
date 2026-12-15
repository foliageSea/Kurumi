//go:build windows

package rdphost

import (
	"math"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"

	"kurumi/internal/inputbridge"
)

const (
	wmInput    = 0x00FF
	wmActivate = 0x0006

	ridInput          = 0x10000003
	rimTypeMouse      = 0
	ridevInputSink    = 0x00000100
	ridevRemove       = 0x00000001
	hidUsagePageGen   = 0x01
	hidUsageGenMouse  = 0x02
	mouseMoveAbsolute = 0x0001

	// Raw input mouse button flags.
	riMouseLeftButtonDown   = 0x0001
	riMouseLeftButtonUp     = 0x0002
	riMouseRightButtonDown  = 0x0004
	riMouseRightButtonUp    = 0x0008
	riMouseMiddleButtonDown = 0x0010
	riMouseMiddleButtonUp   = 0x0020
	riMouseButton4Down      = 0x0040
	riMouseButton4Up        = 0x0080
	riMouseButton5Down      = 0x0100
	riMouseButton5Up        = 0x0200
	riMouseWheel            = 0x0400
	riMouseHWheel           = 0x0800

	// SendInput mouse button flags.
	meLeftDown   = 0x0002
	meLeftUp     = 0x0004
	meRightDown  = 0x0008
	meRightUp    = 0x0010
	meMiddleDown = 0x0020
	meMiddleUp   = 0x0040
	meXDown      = 0x0080
	meXUp        = 0x0100
	xButton1     = 0x0001
	xButton2     = 0x0002

	whMouseLL = 14
	gaRoot    = 2

	// Low-level mouse hook messages to swallow while Raw Input forwarding is active.
	wmMouseMove   = 0x0200
	wmLButtonDown = 0x0201
	wmLButtonUp   = 0x0202
	wmRButtonDown = 0x0204
	wmRButtonUp   = 0x0205
	wmMButtonDown = 0x0207
	wmMButtonUp   = 0x0208
	wmMouseWheel  = 0x020A
	wmXButtonDown = 0x020B
	wmXButtonUp   = 0x020C
	wmMouseHWheel = 0x020E
)

var (
	procRegisterRawInputDevices = modUser32.NewProc("RegisterRawInputDevices")
	procGetRawInputData         = modUser32.NewProc("GetRawInputData")
	procClipCursor              = modUser32.NewProc("ClipCursor")
	procShowCursor              = modUser32.NewProc("ShowCursor")
	procClientToScreen          = modUser32.NewProc("ClientToScreen")
	procSetWindowsHookExW       = modUser32.NewProc("SetWindowsHookExW")
	procUnhookWindowsHookEx     = modUser32.NewProc("UnhookWindowsHookEx")
	procCallNextHookEx          = modUser32.NewProc("CallNextHookEx")
	procGetForegroundWindow     = modUser32.NewProc("GetForegroundWindow")
	procGetAncestor             = modUser32.NewProc("GetAncestor")
	procSetWindowTextW          = modUser32.NewProc("SetWindowTextW")

	mouseHookMu       sync.RWMutex
	mouseHookHost     *Host
	mouseHookCallback = syscall.NewCallback(lowLevelMouseProc)
)

type rawInputDevice struct {
	UsagePage uint16
	Usage     uint16
	Flags     uint32
	Target    uintptr
}

type rawInputHeader struct {
	Type   uint32
	Size   uint32
	Device uintptr
	WParam uintptr
}

type rawMouse struct {
	Flags            uint16
	_pad             uint16
	ButtonFlags      uint16
	ButtonData       uint16
	RawButtons       uint32
	LastX            int32
	LastY            int32
	ExtraInformation uint32
}

type rawInputMouse struct {
	Header rawInputHeader
	Mouse  rawMouse
}

// mouseLockState is owned exclusively by the host's STA thread.
type mouseLockState struct {
	locked        bool
	rawForwarding bool // True when agent is connected and Raw Input + LL hook are active.
	cursorHidden  bool
	rawRegistered bool
	llHook        uintptr
	accX          float64
	accY          float64
}

func (h *Host) lockMouseOnThread(hwnd uintptr) {
	if h.mouseLock.locked {
		return
	}

	// Ensure top-level window is visible and focused before locking cursor.
	h.mu.RLock()
	vis := h.snap.Visible
	shortcut := h.opts.MouseLockShortcut
	baseTitle := h.opts.Title
	bridge := h.bridge
	embedded := h.embedded
	topHwnd := h.topWindowHwndLocked()
	h.mu.RUnlock()

	if !vis && topHwnd != 0 {
		h.applyShowOnThread(topHwnd)
	}
	if topHwnd != 0 {
		procSetForegroundWindow.Call(topHwnd)
	}

	// Clip physical cursor inside the RDP viewport container (excludes custom title bar!).
	h.clipCursorToClient(hwnd)

	useRaw := bridge != nil && bridge.IsConnected()
	if useRaw {
		if err := registerRawMouse(hwnd, true); err == nil {
			h.mouseLock.rawRegistered = true
			h.mouseLock.rawForwarding = true
			h.mouseLock.accX = 0
			h.mouseLock.accY = 0
			h.installMouseHook(hwnd)
			h.setCursorHidden(true)
		} else {
			useRaw = false
		}
	}

	h.mouseLock.locked = true

	if shortcut == "" {
		shortcut = "Alt+G"
	}
	title := baseTitle
	if useRaw {
		title = baseTitle + " — [3D 相对视角已锁定 · 按 " + shortcut + " 释放]"
		h.log("INFO", "已进入 3D 相对视角锁定模式（Raw Input 转发）")
	} else {
		title = baseTitle + " — [窗口光标已锁定 · 按 " + shortcut + " 释放]"
		h.log("INFO", "已锁定窗口光标（未检测到子会话输入代理，使用基础模式）")
	}
	if !embedded && topHwnd != 0 {
		setWindowTitle(topHwnd, title)
	}

	h.mu.Lock()
	h.snap.MouseLocked = true
	h.snap.RawMouseActive = useRaw
	h.mu.Unlock()
	h.emitState()
}

func (h *Host) unlockMouseOnThread(hwnd uintptr) {
	if !h.mouseLock.locked && !h.mouseLock.rawRegistered && h.mouseLock.llHook == 0 && !h.mouseLock.cursorHidden {
		return
	}

	h.uninstallMouseHook()
	if h.mouseLock.rawRegistered {
		_ = registerRawMouse(hwnd, false)
		h.mouseLock.rawRegistered = false
	}
	h.setCursorHidden(false)
	procClipCursor.Call(0)

	h.mouseLock.locked = false
	h.mouseLock.rawForwarding = false
	h.mouseLock.accX = 0
	h.mouseLock.accY = 0

	h.mu.Lock()
	baseTitle := h.opts.Title
	embedded := h.embedded
	topHwnd := h.topWindowHwndLocked()
	h.snap.MouseLocked = false
	h.snap.RawMouseActive = false
	h.mu.Unlock()

	if !embedded && topHwnd != 0 {
		setWindowTitle(topHwnd, baseTitle)
	}
	h.emitState()
}

func (h *Host) clipCursorToClient(hwnd uintptr) {
	var cr rect
	if r1, _, _ := procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&cr))); r1 == 0 {
		return
	}
	tl := point{cr.left, cr.top}
	br := point{cr.right, cr.bottom}
	procClientToScreen.Call(hwnd, uintptr(unsafe.Pointer(&tl)))
	procClientToScreen.Call(hwnd, uintptr(unsafe.Pointer(&br)))
	// Shrink slightly inward so edges do not accidentally hit window resize borders.
	if br.x-tl.x > 16 && br.y-tl.y > 16 {
		tl.x += 4
		tl.y += 4
		br.x -= 4
		br.y -= 4
	}
	clipR := rect{tl.x, tl.y, br.x, br.y}
	procClipCursor.Call(uintptr(unsafe.Pointer(&clipR)))
}

func (h *Host) setCursorHidden(hide bool) {
	if hide && !h.mouseLock.cursorHidden {
		for i := 0; i < 8; i++ {
			cnt, _, _ := procShowCursor.Call(0)
			if int32(cnt) < 0 {
				break
			}
		}
		h.mouseLock.cursorHidden = true
	} else if !hide && h.mouseLock.cursorHidden {
		for i := 0; i < 8; i++ {
			cnt, _, _ := procShowCursor.Call(1)
			if int32(cnt) >= 0 {
				break
			}
		}
		h.mouseLock.cursorHidden = false
	}
}

func (h *Host) installMouseHook(hwnd uintptr) {
	if h.mouseLock.llHook != 0 {
		return
	}
	mouseHookMu.Lock()
	mouseHookHost = h
	mouseHookMu.Unlock()

	hInst, _, _ := procGetModuleHandleW.Call(0)
	hhk, _, _ := procSetWindowsHookExW.Call(whMouseLL, mouseHookCallback, hInst, 0)
	h.mouseLock.llHook = hhk
}

func (h *Host) uninstallMouseHook() {
	if h.mouseLock.llHook != 0 {
		procUnhookWindowsHookEx.Call(h.mouseLock.llHook)
		h.mouseLock.llHook = 0
	}
	mouseHookMu.Lock()
	if mouseHookHost == h {
		mouseHookHost = nil
	}
	mouseHookMu.Unlock()
}

func lowLevelMouseProc(nCode int32, wParam, lParam uintptr) uintptr {
	if nCode >= 0 {
		mouseHookMu.RLock()
		h := mouseHookHost
		mouseHookMu.RUnlock()

		if h != nil && h.mouseLock.locked && h.mouseLock.rawForwarding {
			h.mu.RLock()
			hwnd := h.hwnd
			topHwnd := h.topWindowHwndLocked()
			bridge := h.bridge
			h.mu.RUnlock()

			// Safety guard: if host window is no longer foreground or bridge dropped,
			// immediately pass through and schedule unlock so user is never trapped.
			if hwnd == 0 || topHwnd == 0 || bridge == nil || !bridge.IsConnected() || !isHostForeground(topHwnd) {
				if hwnd != 0 {
					procPostMessageW.Call(hwnd, wmCmdMouseLock, 0, 0)
				}
			} else {
				switch wParam {
				case wmMouseMove,
					wmLButtonDown, wmLButtonUp,
					wmRButtonDown, wmRButtonUp,
					wmMButtonDown, wmMButtonUp,
					wmXButtonDown, wmXButtonUp,
					wmMouseWheel, wmMouseHWheel:
					// Swallow local desktop mouse events; WM_INPUT forwards them cleanly to child session.
					return 1
				}
			}
		}
	}
	ret, _, _ := procCallNextHookEx.Call(0, uintptr(nCode), wParam, lParam)
	return ret
}

func isHostForeground(hostHwnd uintptr) bool {
	fg, _, _ := procGetForegroundWindow.Call()
	if fg == 0 {
		return false
	}
	if fg == hostHwnd {
		return true
	}
	root, _, _ := procGetAncestor.Call(fg, gaRoot)
	return root == hostHwnd
}

func registerRawMouse(hwnd uintptr, enable bool) error {
	var flags uint32 = ridevInputSink
	target := hwnd
	if !enable {
		flags = ridevRemove
		target = 0
	}
	dev := rawInputDevice{
		UsagePage: hidUsagePageGen,
		Usage:     hidUsageGenMouse,
		Flags:     flags,
		Target:    target,
	}
	r1, _, err := procRegisterRawInputDevices.Call(
		uintptr(unsafe.Pointer(&dev)),
		1,
		unsafe.Sizeof(dev),
	)
	if r1 == 0 {
		return err
	}
	return nil
}

func (h *Host) handleRawInputOnThread(hwnd, lParam uintptr) {
	if !h.mouseLock.locked || !h.mouseLock.rawForwarding {
		return
	}

	h.mu.RLock()
	bridge := h.bridge
	sens := h.opts.MouseSensitivity
	h.mu.RUnlock()

	if bridge == nil || !bridge.IsConnected() {
		h.unlockMouseOnThread(hwnd)
		h.log("WARN", "子会话输入代理已断开，自动释放 3D 相对视角锁定")
		return
	}
	if sens <= 0 {
		sens = 1.0
	}

	var raw rawInputMouse
	size := uint32(unsafe.Sizeof(raw))
	r1, _, _ := procGetRawInputData.Call(
		lParam,
		ridInput,
		uintptr(unsafe.Pointer(&raw)),
		uintptr(unsafe.Pointer(&size)),
		unsafe.Sizeof(rawInputHeader{}),
	)
	if int32(r1) <= 0 || raw.Header.Type != rimTypeMouse {
		return
	}

	m := raw.Mouse

	// 1. Relative movement with sensitivity scaling & sub-pixel accumulation.
	if (m.Flags&mouseMoveAbsolute) == 0 && (m.LastX != 0 || m.LastY != 0) {
		h.mouseLock.accX += float64(m.LastX) * sens
		h.mouseLock.accY += float64(m.LastY) * sens
		dx := int32(math.Trunc(h.mouseLock.accX))
		dy := int32(math.Trunc(h.mouseLock.accY))
		if dx != 0 || dy != 0 {
			h.mouseLock.accX -= float64(dx)
			h.mouseLock.accY -= float64(dy)
			bridge.Send(inputbridge.Packet{
				Type: inputbridge.PacketMove,
				DX:   dx,
				DY:   dy,
			})
		}
	}

	// 2. Mouse buttons (left, right, middle, XButton1, XButton2).
	bf := m.ButtonFlags
	if bf != 0 {
		if bf&riMouseLeftButtonDown != 0 {
			bridge.Send(inputbridge.Packet{Type: inputbridge.PacketButton, Flags: meLeftDown})
		}
		if bf&riMouseLeftButtonUp != 0 {
			bridge.Send(inputbridge.Packet{Type: inputbridge.PacketButton, Flags: meLeftUp})
		}
		if bf&riMouseRightButtonDown != 0 {
			bridge.Send(inputbridge.Packet{Type: inputbridge.PacketButton, Flags: meRightDown})
		}
		if bf&riMouseRightButtonUp != 0 {
			bridge.Send(inputbridge.Packet{Type: inputbridge.PacketButton, Flags: meRightUp})
		}
		if bf&riMouseMiddleButtonDown != 0 {
			bridge.Send(inputbridge.Packet{Type: inputbridge.PacketButton, Flags: meMiddleDown})
		}
		if bf&riMouseMiddleButtonUp != 0 {
			bridge.Send(inputbridge.Packet{Type: inputbridge.PacketButton, Flags: meMiddleUp})
		}
		if bf&riMouseButton4Down != 0 {
			bridge.Send(inputbridge.Packet{Type: inputbridge.PacketButton, Flags: meXDown, Data: xButton1})
		}
		if bf&riMouseButton4Up != 0 {
			bridge.Send(inputbridge.Packet{Type: inputbridge.PacketButton, Flags: meXUp, Data: xButton1})
		}
		if bf&riMouseButton5Down != 0 {
			bridge.Send(inputbridge.Packet{Type: inputbridge.PacketButton, Flags: meXDown, Data: xButton2})
		}
		if bf&riMouseButton5Up != 0 {
			bridge.Send(inputbridge.Packet{Type: inputbridge.PacketButton, Flags: meXUp, Data: xButton2})
		}
		if bf&riMouseWheel != 0 {
			delta := int32(int16(m.ButtonData))
			if delta != 0 {
				bridge.Send(inputbridge.Packet{Type: inputbridge.PacketWheel, Data: delta})
			}
		}
		if bf&riMouseHWheel != 0 {
			delta := int32(int16(m.ButtonData))
			if delta != 0 {
				bridge.Send(inputbridge.Packet{Type: inputbridge.PacketHWheel, Data: delta})
			}
		}
	}
}

func setWindowTitle(hwnd uintptr, title string) {
	if ptr, err := windows.UTF16PtrFromString(title); err == nil {
		procSetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(ptr)))
	}
}

//go:build windows

package rdphost

import (
	"fmt"
	"runtime"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"kurumi/internal/config"
	"kurumi/internal/inputbridge"
)

const (
	wsOverlappedWindow = 0x00CF0000
	wsVisible          = 0x10000000
	wsChild            = 0x40000000
	wsClipSiblings     = 0x04000000
	wsClipChildren     = 0x02000000

	wsExToolWindow = 0x00000080
	wsExAppWindow  = 0x00040000
	wsExNoActivate = 0x08000000
	wsExTopMost    = 0x00000008

	swHide           = 0
	swShow           = 5
	swRestore        = 9
	swShowNoActivate = 4

	gwlExStyle = ^uintptr(19) // GWL_EXSTYLE (-20)

	hwndTopMost   = ^uintptr(0)     // -1
	hwndNoTopMost = ^uintptr(0) - 1 // -2

	swpNoSize       = 0x0001
	swpNoMove       = 0x0002
	swpNoZOrder     = 0x0004
	swpNoActivate   = 0x0010
	swpFrameChanged = 0x0020
	swpShowWindow   = 0x0040

	wmDestroy = 0x0002
	wmSize    = 0x0005
	wmClose   = 0x0010
	wmTimer   = 0x0113

	wmApp           = 0x8000
	wmCmdShow       = wmApp + 1
	wmCmdHide       = wmApp + 2
	wmCmdSetTopMost = wmApp + 3
	wmCmdSetMode    = wmApp + 4
	wmCmdDisconnect = wmApp + 5
	wmCmdMouseLock  = wmApp + 6

	timerPollStateID = 1
	offscreenCoord   = -32000

	csHRedraw    = 0x0002
	csVRedraw    = 0x0001
	idcArrow     = 32512
	colorWnd     = 5
	stageBgColor = 0x00140D0B // #0B0D14 in Win32 COLORREF (0x00BBGGRR)
)

var (
	modUser32                = windows.NewLazySystemDLL("user32.dll")
	procRegisterClassExW     = modUser32.NewProc("RegisterClassExW")
	procCreateWindowExW      = modUser32.NewProc("CreateWindowExW")
	procDefWindowProcW       = modUser32.NewProc("DefWindowProcW")
	procDestroyWindow        = modUser32.NewProc("DestroyWindow")
	procShowWindow           = modUser32.NewProc("ShowWindow")
	procUpdateWindow         = modUser32.NewProc("UpdateWindow")
	procMoveWindow           = modUser32.NewProc("MoveWindow")
	procGetMessageW          = modUser32.NewProc("GetMessageW")
	procPeekMessageW         = modUser32.NewProc("PeekMessageW")
	procTranslateMessage     = modUser32.NewProc("TranslateMessage")
	procDispatchMessageW     = modUser32.NewProc("DispatchMessageW")
	procPostMessageW         = modUser32.NewProc("PostMessageW")
	procPostQuitMessage      = modUser32.NewProc("PostQuitMessage")
	procSetWindowPos         = modUser32.NewProc("SetWindowPos")
	procGetWindowRect        = modUser32.NewProc("GetWindowRect")
	procGetClientRect        = modUser32.NewProc("GetClientRect")
	procAdjustWindowRectEx   = modUser32.NewProc("AdjustWindowRectEx")
	procSetForegroundWindow  = modUser32.NewProc("SetForegroundWindow")
	procGetWindowLongPtrW    = modUser32.NewProc("GetWindowLongPtrW")
	procSetWindowLongPtrW    = modUser32.NewProc("SetWindowLongPtrW")
	procSetTimer             = modUser32.NewProc("SetTimer")
	procKillTimer            = modUser32.NewProc("KillTimer")
	procLoadCursorW          = modUser32.NewProc("LoadCursorW")
	procGetSystemMetrics     = modUser32.NewProc("GetSystemMetrics")
	procIsIconic             = modUser32.NewProc("IsIconic")
	procInvalidateRect       = modUser32.NewProc("InvalidateRect")
	modGdi32                 = windows.NewLazySystemDLL("gdi32.dll")
	procCreateSolidBrush     = modGdi32.NewProc("CreateSolidBrush")
	modKernel32Host          = windows.NewLazySystemDLL("kernel32.dll")
	procGetModuleHandleW     = modKernel32Host.NewProc("GetModuleHandleW")
	hostClassOnce            sync.Once
	hostClassErr             error
	hostClassName            = "KurumiChildSessionHost"
	activeHostsMu            sync.RWMutex
	activeHosts              = map[uintptr]*Host{}
	hostWndProcCallback      = syscall.NewCallback(hostWndProc)
)

type wndClassExW struct {
	cbSize        uint32
	style         uint32
	lpfnWndProc   uintptr
	cbClsExtra    int32
	cbWndExtra    int32
	hInstance     uintptr
	hIcon         uintptr
	hCursor       uintptr
	hbrBackground uintptr
	lpszMenuName  *uint16
	lpszClassName *uint16
	hIconSm       uintptr
}

type rect struct {
	left, top, right, bottom int32
}

type point struct {
	x, y int32
}

type msg struct {
	hwnd    uintptr
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	pt      point
}

// Host manages a standalone Win32 window hosting the Windows Child Session RDP ActiveX control.
// All Win32 & COM calls execute safely on a dedicated STA OS thread.
type Host struct {
	mu            sync.RWMutex
	hwnd          uintptr
	parentHwnd    uintptr
	embedded      bool
	topInsetDIP   int
	oleEmbedded   bool
	ctrl          *rdpControl
	bridge        *inputbridge.Server
	opts          Options
	cb            Callbacks
	snap          Snapshot
	savedRect     rect
	hasSaved      bool
	offscreen     bool
	closing       bool
	sawConnect    bool
	zeroPollCount int
	mouseLock     mouseLockState
	doneCh        chan struct{}
}

func (h *Host) topWindowHwndLocked() uintptr {
	if h.embedded && h.parentHwnd != 0 {
		return h.parentHwnd
	}
	return h.hwnd
}

// New creates a new inactive Host instance.
func New(cb Callbacks) *Host {
	return &Host{
		cb: cb,
		snap: Snapshot{
			State:    StateStopped,
			HideMode: config.HideModeOffscreen,
		},
	}
}

// SetInputBridge attaches the cross-session Raw Input named-pipe server.
func (h *Host) SetInputBridge(srv *inputbridge.Server) {
	h.mu.Lock()
	h.bridge = srv
	h.mu.Unlock()
}

// SetMouseConfig updates live sensitivity and lock shortcut text without reconnecting.
func (h *Host) SetMouseConfig(sensitivity float64, shortcut string) {
	h.mu.Lock()
	if sensitivity > 0 {
		h.opts.MouseSensitivity = sensitivity
	}
	if shortcut != "" {
		h.opts.MouseLockShortcut = shortcut
	}
	h.mu.Unlock()
}

// SetMouseLocked locks or unlocks 3D relative mouse capture on the active child session window.
func (h *Host) SetMouseLocked(locked bool) {
	h.mu.RLock()
	hwnd := h.hwnd
	h.mu.RUnlock()
	if hwnd != 0 {
		var flag uintptr
		if locked {
			flag = 1
		}
		procPostMessageW.Call(hwnd, wmCmdMouseLock, flag, 0)
	}
}

// ToggleMouseLock switches 3D relative mouse lock on or off.
func (h *Host) ToggleMouseLock() bool {
	snap := h.Snapshot()
	next := !snap.MouseLocked
	h.SetMouseLocked(next)
	return next
}

// Snapshot returns a thread-safe copy of the host's current state.
func (h *Host) Snapshot() Snapshot {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.snap
}

// IsRunning returns true if the host window thread is currently active.
func (h *Host) IsRunning() bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.hwnd != 0 && h.snap.State != StateStopped && h.snap.State != StateError
}

// Start launches the standalone child session window on a dedicated STA thread and connects.
func (h *Host) Start(opts Options) error {
	h.mu.Lock()
	if h.hwnd != 0 {
		h.mu.Unlock()
		return fmt.Errorf("子会话窗口已在运行中")
	}
	if opts.Title == "" {
		opts.Title = "Kurumi — Windows 子会话"
	}
	if opts.DesktopWidth <= 0 {
		opts.DesktopWidth = 1280
	}
	if opts.DesktopHeight <= 0 {
		opts.DesktopHeight = 720
	}
	if opts.HideMode == "" {
		opts.HideMode = config.HideModeOffscreen
	}
	h.opts = opts
	h.closing = false
	h.sawConnect = false
	h.zeroPollCount = 0
	h.offscreen = false
	h.hasSaved = false
	h.doneCh = make(chan struct{})
	h.snap = Snapshot{
		State:       StateStarting,
		Visible:     !opts.StartHidden,
		AlwaysOnTop: opts.AlwaysOnTop,
		HideMode:    opts.HideMode,
		Width:       opts.DesktopWidth,
		Height:      opts.DesktopHeight,
	}
	h.mu.Unlock()
	h.emitState()

	initErrCh := make(chan error, 1)
	go h.runLoop(opts, initErrCh)

	return <-initErrCh
}

// Show brings the child session window back to the visible desktop and focuses it.
func (h *Host) Show() {
	h.mu.RLock()
	hwnd := h.hwnd
	h.mu.RUnlock()
	if hwnd != 0 {
		procPostMessageW.Call(hwnd, wmCmdShow, 0, 0)
	}
}

// Hide sends the child session window to the background using the configured HideMode.
func (h *Host) Hide() {
	h.mu.RLock()
	hwnd := h.hwnd
	h.mu.RUnlock()
	if hwnd != 0 {
		procPostMessageW.Call(hwnd, wmCmdHide, 0, 0)
	}
}

// ToggleVisibility switches between visible and background hidden states.
func (h *Host) ToggleVisibility() bool {
	snap := h.Snapshot()
	if snap.Visible {
		h.Hide()
		return false
	}
	h.Show()
	return true
}

// SetAlwaysOnTop updates whether the child session window stays on top of other windows.
func (h *Host) SetAlwaysOnTop(topMost bool) {
	h.mu.Lock()
	h.opts.AlwaysOnTop = topMost
	h.snap.AlwaysOnTop = topMost
	hwnd := h.hwnd
	h.mu.Unlock()

	if hwnd != 0 {
		var flag uintptr
		if topMost {
			flag = 1
		}
		procPostMessageW.Call(hwnd, wmCmdSetTopMost, flag, 0)
	}
	h.emitState()
}

// SetHideMode changes how Hide() conceals the window (offscreen keep-alive vs standard hide).
func (h *Host) SetHideMode(mode config.HideMode) {
	h.mu.Lock()
	h.opts.HideMode = mode
	h.snap.HideMode = mode
	hwnd := h.hwnd
	h.mu.Unlock()

	var m uintptr
	if mode == config.HideModeStandard {
		m = 1
	}
	if hwnd != 0 {
		procPostMessageW.Call(hwnd, wmCmdSetMode, m, 0)
	}
	h.emitState()
}

// Stop disconnects the RDP client, destroys the host window, and waits for its thread to exit.
func (h *Host) Stop() {
	h.mu.Lock()
	hwnd := h.hwnd
	embedded := h.embedded
	done := h.doneCh
	if hwnd == 0 {
		h.mu.Unlock()
		return
	}
	h.closing = true
	h.snap.State = StateDisconnecting
	h.mu.Unlock()
	h.emitState()

	procPostMessageW.Call(hwnd, wmCmdDisconnect, 0, 0)
	if !embedded && done != nil {
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			h.log("WARN", "等待子会话宿主窗口关闭超时，已强制继续")
		}
	}
}

func registerHostClass() error {
	hostClassOnce.Do(func() {
		hInst, _, _ := procGetModuleHandleW.Call(0)
		clsPtr, _ := windows.UTF16PtrFromString(hostClassName)
		cursor, _, _ := procLoadCursorW.Call(0, idcArrow)
		bgBrush, _, _ := procCreateSolidBrush.Call(stageBgColor)
		if bgBrush == 0 {
			bgBrush = colorWnd + 1
		}

		wc := wndClassExW{
			cbSize:        uint32(unsafe.Sizeof(wndClassExW{})),
			style:         csHRedraw | csVRedraw,
			lpfnWndProc:   hostWndProcCallback,
			hInstance:     hInst,
			hCursor:       cursor,
			hbrBackground: bgBrush,
			lpszClassName: clsPtr,
		}
		atom, _, err := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
		if atom == 0 {
			hostClassErr = fmt.Errorf("RegisterClassExW 失败: %w", err)
		}
	})
	return hostClassErr
}

func (h *Host) runLoop(opts Options, initErrCh chan<- error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	initSent := false
	sendInit := func(err error) {
		if !initSent {
			initSent = true
			initErrCh <- err
		}
	}

	defer func() {
		if r := recover(); r != nil {
			err := fmt.Errorf("子会话宿主线程异常: %v", r)
			h.setError(err)
			sendInit(err)
		}
		h.mu.Lock()
		done := h.doneCh
		h.hwnd = 0
		h.ctrl = nil
		h.doneCh = nil
		if h.snap.State != StateError {
			h.snap.State = StateStopped
		}
		h.snap.Visible = false
		h.mu.Unlock()
		h.emitState()
		if done != nil {
			close(done)
		}
	}()

	if err := oleInitSTA(); err != nil {
		h.setError(err)
		sendInit(err)
		return
	}
	defer oleUninitSTA()

	if err := registerHostClass(); err != nil {
		h.setError(err)
		sendInit(err)
		return
	}

	// Calculate outer window dimensions so client area fits nicely on screen.
	screenW, _, _ := procGetSystemMetrics.Call(0) // SM_CXSCREEN
	screenH, _, _ := procGetSystemMetrics.Call(1) // SM_CYSCREEN
	clientW := opts.DesktopWidth
	clientH := opts.DesktopHeight
	maxW := int(screenW) - 120
	maxH := int(screenH) - 140
	if maxW > 640 && clientW > maxW {
		clientH = clientH * maxW / clientW
		clientW = maxW
	}
	if maxH > 480 && clientH > maxH {
		clientW = clientW * maxH / clientH
		clientH = maxH
	}

	rc := rect{0, 0, int32(clientW), int32(clientH)}
	exStyle := uintptr(wsExAppWindow)
	if opts.AlwaysOnTop {
		exStyle |= wsExTopMost
	}
	procAdjustWindowRectEx.Call(uintptr(unsafe.Pointer(&rc)), wsOverlappedWindow, 0, exStyle)
	winW := int(rc.right - rc.left)
	winH := int(rc.bottom - rc.top)
	posX := max(40, (int(screenW)-winW)/2)
	posY := max(30, (int(screenH)-winH)/2)

	hInst, _, _ := procGetModuleHandleW.Call(0)
	clsPtr, _ := windows.UTF16PtrFromString(hostClassName)
	titlePtr, _ := windows.UTF16PtrFromString(opts.Title)

	hwnd, _, createErr := procCreateWindowExW.Call(
		exStyle,
		uintptr(unsafe.Pointer(clsPtr)),
		uintptr(unsafe.Pointer(titlePtr)),
		wsOverlappedWindow|wsClipChildren,
		uintptr(posX), uintptr(posY),
		uintptr(winW), uintptr(winH),
		0, 0, hInst, 0,
	)
	if hwnd == 0 {
		err := fmt.Errorf("创建子会话宿主窗口失败: %w", createErr)
		h.setError(err)
		sendInit(err)
		return
	}

	activeHostsMu.Lock()
	activeHosts[hwnd] = h
	activeHostsMu.Unlock()

	defer func() {
		activeHostsMu.Lock()
		delete(activeHosts, hwnd)
		activeHostsMu.Unlock()
	}()

	h.mu.Lock()
	h.hwnd = hwnd
	h.savedRect = rect{int32(posX), int32(posY), int32(posX + winW), int32(posY + winH)}
	h.hasSaved = true
	h.mu.Unlock()

	var cr rect
	procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&cr)))
	ctrl, err := createRDPControl(hwnd, int(cr.right-cr.left), int(cr.bottom-cr.top), opts, h.cb.OnLog)
	if err != nil {
		procDestroyWindow.Call(hwnd)
		h.setError(err)
		sendInit(err)
		return
	}

	h.mu.Lock()
	h.ctrl = ctrl
	h.snap.State = StateConnecting
	h.snap.ScalePct = 100
	h.snap.LastError = ""
	h.mu.Unlock()
	h.layoutViewportOnThread(hwnd, int(cr.right-cr.left), int(cr.bottom-cr.top))
	h.emitState()

	// Show or place offscreen BEFORE Connect so ActiveX initializes its rendering surface cleanly.
	if opts.StartHidden {
		h.applyHideOnThread(hwnd)
	} else {
		procShowWindow.Call(hwnd, swShow)
		procUpdateWindow.Call(hwnd)
	}

	if err := ctrl.Connect(); err != nil {
		ctrl.Release()
		procDestroyWindow.Call(hwnd)
		h.setError(err)
		sendInit(err)
		return
	}

	h.log("INFO", fmt.Sprintf("子会话连接请求已发出（%dx%d）", opts.DesktopWidth, opts.DesktopHeight))
	procSetTimer.Call(hwnd, timerPollStateID, 500, 0)
	sendInit(nil)

	var m msg
	for {
		ret, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(ret) <= 0 {
			break
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
}

func hostWndProc(hwnd, umsg, wParam, lParam uintptr) (ret uintptr) {
	defer func() {
		if r := recover(); r != nil {
			r0, _, _ := procDefWindowProcW.Call(hwnd, umsg, wParam, lParam)
			ret = r0
		}
	}()
	activeHostsMu.RLock()
	h := activeHosts[hwnd]
	activeHostsMu.RUnlock()

	if h == nil {
		r, _, _ := procDefWindowProcW.Call(hwnd, umsg, wParam, lParam)
		return r
	}

	switch umsg {
	case wmSize:
		w := int(lParam & 0xFFFF)
		ht := int((lParam >> 16) & 0xFFFF)
		if h.ctrl != nil && w > 0 && ht > 0 {
			h.layoutViewportOnThread(hwnd, w, ht)
		}
		if h.mouseLock.locked {
			h.clipCursorToClient(hwnd)
		}
		return 0

	case wmInput:
		h.handleRawInputOnThread(hwnd, lParam)
		return 0

	case wmActivate:
		// Auto-release mouse lock if the user switches away (Alt+Tab, Win key, etc.).
		if (wParam&0xFFFF) == 0 && h.mouseLock.locked {
			h.unlockMouseOnThread(hwnd)
		}
		return 0

	case wmTimer:
		if wParam == timerPollStateID {
			h.pollRDPStateOnThread(hwnd)
		}
		return 0

	case wmClose:
		// Clicking X hides to background instead of killing running games/scripts,
		// unless Stop() explicitly requested shutdown.
		h.mu.RLock()
		closing := h.closing
		h.mu.RUnlock()
		if !closing {
			h.applyHideOnThread(hwnd)
			if h.cb.OnHiddenByX != nil {
				go h.cb.OnHiddenByX()
			}
			return 0
		}
		h.cleanupAndDestroyOnThread(hwnd)
		return 0

	case wmCmdShow:
		h.mu.RLock()
		target := h.topWindowHwndLocked()
		h.mu.RUnlock()
		if target != 0 {
			h.applyShowOnThread(target)
		}
		return 0

	case wmCmdHide:
		h.mu.RLock()
		target := h.topWindowHwndLocked()
		h.mu.RUnlock()
		if target != 0 {
			h.applyHideOnThread(target)
		}
		return 0

	case wmCmdSetTopMost:
		h.mu.RLock()
		target := h.topWindowHwndLocked()
		h.mu.RUnlock()
		if target != 0 {
			h.applyTopMostOnThread(target, wParam != 0)
		}
		return 0

	case wmCmdSetMode:
		// If currently hidden and user switched mode, re-apply hide so the new mode takes effect immediately.
		h.mu.RLock()
		vis := h.snap.Visible
		target := h.topWindowHwndLocked()
		h.mu.RUnlock()
		if !vis && target != 0 {
			h.applyHideOnThread(target)
		}
		return 0

	case wmCmdMouseLock:
		if wParam != 0 {
			h.lockMouseOnThread(hwnd)
		} else {
			h.unlockMouseOnThread(hwnd)
		}
		return 0

	case wmCmdDisconnect:
		h.mu.RLock()
		embedded := h.embedded
		h.mu.RUnlock()
		if embedded {
			h.DetachEmbedded()
		} else {
			h.cleanupAndDestroyOnThread(hwnd)
		}
		return 0

	case wmDestroy:
		procKillTimer.Call(hwnd, timerPollStateID)
		h.mu.RLock()
		embedded := h.embedded
		h.mu.RUnlock()
		if !embedded {
			procPostQuitMessage.Call(0)
		}
		return 0
	}

	r, _, _ := procDefWindowProcW.Call(hwnd, umsg, wParam, lParam)
	return r
}

func (h *Host) pollRDPStateOnThread(hwnd uintptr) {
	if h.ctrl == nil {
		return
	}
	conn := h.ctrl.ConnectedState()
	h.mu.Lock()
	prev := h.snap.State
	switch conn {
	case 1:
		h.sawConnect = true
		h.zeroPollCount = 0
		h.snap.State = StateConnected
	case 2:
		h.zeroPollCount = 0
		h.snap.State = StateConnecting
	case 0:
		// If we were already connected and RDP dropped (e.g., user signed out inside child session),
		// or if connection failed back to 0 during handshake, tear down cleanly.
		h.zeroPollCount++
		if (h.sawConnect || h.zeroPollCount >= 3) && !h.closing {
			wasConnected := h.sawConnect
			embedded := h.embedded
			h.closing = true
			if !wasConnected {
				h.snap.State = StateError
				h.snap.LastError = "子会话连接在握手阶段被中断，请查看运行日志或重试"
			}
			h.mu.Unlock()
			if wasConnected {
				h.log("INFO", "检测到子会话已断开连接，自动关闭宿主窗口")
			} else {
				h.log("ERROR", "子会话连接未能建立（连接已中止）")
			}
			if embedded {
				h.DetachEmbedded()
			} else {
				h.cleanupAndDestroyOnThread(hwnd)
			}
			return
		}
	}
	changed := h.snap.State != prev
	h.mu.Unlock()
	if changed {
		if conn == 1 {
			h.log("INFO", "Windows 子会话连接成功，可在其中运行游戏或脚本")
			h.layoutViewportOnThread(hwnd, 0, 0)
		}
		h.emitState()
	}
}

func (h *Host) layoutViewportOnThread(hwnd uintptr, w, ht int) {
	if h.ctrl == nil || hwnd == 0 {
		return
	}
	if w <= 0 || ht <= 0 {
		var cr rect
		if r1, _, _ := procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&cr))); r1 == 0 {
			return
		}
		w = int(cr.right - cr.left)
		ht = int(cr.bottom - cr.top)
	}
	if w <= 0 || ht <= 0 {
		return
	}
	scalePct := h.ctrl.LayoutViewport(w, ht, h.ctrl.ConnectedState() == 1)
	procInvalidateRect.Call(hwnd, 0, 1)

	h.mu.Lock()
	scaleChanged := h.snap.ScalePct != scalePct
	h.snap.ScalePct = scalePct
	h.mu.Unlock()
	if scaleChanged {
		h.emitState()
	}
}

func (h *Host) applyHideOnThread(hwnd uintptr) {
	if h.mouseLock.locked {
		h.unlockMouseOnThread(hwnd)
	}
	h.mu.Lock()
	mode := h.opts.HideMode
	// Save current on-screen window rect before hiding.
	if !h.offscreen {
		isMin, _, _ := procIsIconic.Call(hwnd)
		if isMin == 0 {
			var r rect
			if r1, _, _ := procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&r))); r1 != 0 {
				if r.left > -10000 && (r.right-r.left) > 200 && (r.bottom-r.top) > 150 {
					h.savedRect = r
					h.hasSaved = true
				}
			}
		}
	}
	saved := h.savedRect
	h.mu.Unlock()

	if mode == config.HideModeStandard {
		// Undo offscreen toolwindow state if needed, then standard SW_HIDE.
		ex, _, _ := procGetWindowLongPtrW.Call(hwnd, gwlExStyle)
		ex = (ex &^ (wsExToolWindow | wsExNoActivate)) | wsExAppWindow
		procSetWindowLongPtrW.Call(hwnd, gwlExStyle, ex)
		procShowWindow.Call(hwnd, swHide)
		h.mu.Lock()
		h.offscreen = false
		h.snap.Visible = false
		h.mu.Unlock()
		h.emitState()
		return
	}

	// Offscreen keep-alive mode: keep window shown (un-minimized, full client dimensions)
	// as a non-activating tool window outside the visible monitor area so DirectX/GDI keeps rendering.
	w := int(saved.right - saved.left)
	ht := int(saved.bottom - saved.top)
	if w < 320 {
		w = 1280
	}
	if ht < 240 {
		ht = 720
	}

	ex, _, _ := procGetWindowLongPtrW.Call(hwnd, gwlExStyle)
	ex = (ex &^ wsExAppWindow) | wsExToolWindow | wsExNoActivate
	procSetWindowLongPtrW.Call(hwnd, gwlExStyle, ex)

	procShowWindow.Call(hwnd, swShowNoActivate)
	offXY := int32(offscreenCoord)
	procSetWindowPos.Call(
		hwnd,
		hwndNoTopMost,
		uintptr(offXY),
		uintptr(offXY),
		uintptr(w),
		uintptr(ht),
		swpNoActivate|swpFrameChanged,
	)

	h.mu.Lock()
	h.offscreen = true
	h.snap.Visible = false
	h.mu.Unlock()
	h.emitState()
}

func (h *Host) applyShowOnThread(hwnd uintptr) {
	h.mu.Lock()
	saved := h.savedRect
	hasSaved := h.hasSaved
	topMost := h.opts.AlwaysOnTop
	h.offscreen = false
	h.snap.Visible = true
	h.mu.Unlock()

	ex, _, _ := procGetWindowLongPtrW.Call(hwnd, gwlExStyle)
	ex = (ex &^ (wsExToolWindow | wsExNoActivate)) | wsExAppWindow
	procSetWindowLongPtrW.Call(hwnd, gwlExStyle, ex)

	zOrder := hwndNoTopMost
	if topMost {
		zOrder = hwndTopMost
	}

	if hasSaved {
		w := int(saved.right - saved.left)
		ht := int(saved.bottom - saved.top)
		x := int(saved.left)
		y := int(saved.top)
		if x < -2000 || y < -2000 {
			x, y = 80, 60
		}
		procSetWindowPos.Call(
			hwnd,
			zOrder,
			uintptr(int32(x)),
			uintptr(int32(y)),
			uintptr(w),
			uintptr(ht),
			swpFrameChanged|swpShowWindow,
		)
	} else {
		procSetWindowPos.Call(hwnd, zOrder, 0, 0, 0, 0, swpNoMove|swpNoSize|swpFrameChanged|swpShowWindow)
	}

	procShowWindow.Call(hwnd, swRestore)
	procShowWindow.Call(hwnd, swShow)
	procSetForegroundWindow.Call(hwnd)
	h.mu.RLock()
	embedded := h.embedded
	h.mu.RUnlock()
	if embedded {
		h.SyncEmbeddedBounds()
	}
	h.emitState()
}

func (h *Host) applyTopMostOnThread(hwnd uintptr, topMost bool) {
	h.mu.RLock()
	vis := h.snap.Visible
	h.mu.RUnlock()
	if !vis {
		return
	}
	z := hwndNoTopMost
	if topMost {
		z = hwndTopMost
	}
	procSetWindowPos.Call(hwnd, z, 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoActivate)
}

func (h *Host) cleanupAndDestroyOnThread(hwnd uintptr) {
	h.unlockMouseOnThread(hwnd)
	procKillTimer.Call(hwnd, timerPollStateID)
	if h.ctrl != nil {
		h.ctrl.Disconnect()
		// Pump messages briefly so mstscax.dll can drain disconnect notifications
		// before COM Release and DestroyWindow tear down the ActiveX site.
		deadline := time.Now().Add(200 * time.Millisecond)
		var m msg
		for time.Now().Before(deadline) {
			drained := false
			for {
				r1, _, _ := procPeekMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0, 1) // PM_REMOVE
				if r1 == 0 {
					break
				}
				drained = true
				if m.message == wmDestroy || m.message == wmCmdDisconnect {
					continue
				}
				procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
				procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
			}
			if h.ctrl.ConnectedState() == 0 && !drained {
				break
			}
			time.Sleep(15 * time.Millisecond)
		}
		h.ctrl.Release()
		h.ctrl = nil
	}
	procDestroyWindow.Call(hwnd)
}

func (h *Host) setError(err error) {
	h.mu.Lock()
	h.snap.State = StateError
	h.snap.Visible = false
	if err != nil {
		h.snap.LastError = err.Error()
	}
	h.mu.Unlock()
	if err != nil {
		h.log("ERROR", err.Error())
	}
	h.emitState()
}

func (h *Host) emitState() {
	if h.cb.OnStateChange != nil {
		snap := h.Snapshot()
		go h.cb.OnStateChange(snap)
	}
}

func (h *Host) log(level, text string) {
	if h.cb.OnLog != nil {
		go h.cb.OnLog(level, text)
	}
}

//go:build windows

package rdphost

import (
	"fmt"
	"math"
	"unsafe"

	"golang.org/x/sys/windows"

	"kurumi/internal/config"
)

const (
	gwlStyle = ^uintptr(15) // GWL_STYLE (-16)
	hwndTop  = uintptr(0)   // HWND_TOP
)

var procGetDpiForWindow = modUser32.NewProc("GetDpiForWindow")

func windowDPI(hwnd uintptr) float64 {
	if hwnd != 0 && procGetDpiForWindow.Find() == nil {
		if dpi, _, _ := procGetDpiForWindow.Call(hwnd); dpi >= 72 && dpi <= 480 {
			return float64(dpi)
		}
	}
	return 96.0
}

func dipToPx(hwnd uintptr, dip int) int {
	if dip <= 0 {
		return 0
	}
	return int(math.Round(float64(dip) * windowDPI(hwnd) / 96.0))
}

// AttachToParent embeds the RDP child session ActiveX host directly inside an existing
// Win32 top-level window (such as a MyGo Native UI window with a custom title bar) below topInsetDIP.
// MUST be called on the parent window's UI/STA thread (e.g., MyGo's main thread).
func (h *Host) AttachToParent(parentHwnd uintptr, topInsetDIP int, opts Options) error {
	if parentHwnd == 0 {
		return fmt.Errorf("父窗口句柄无效")
	}

	h.mu.Lock()
	if h.hwnd != 0 {
		h.mu.Unlock()
		return fmt.Errorf("子会话窗口已在运行中")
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
	h.embedded = true
	h.parentHwnd = parentHwnd
	h.topInsetDIP = topInsetDIP
	h.closing = false
	h.sawConnect = false
	h.zeroPollCount = 0
	h.offscreen = false
	h.hasSaved = false
	h.doneCh = nil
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

	if err := oleInitSTA(); err != nil {
		h.resetEmbeddedOnError(err)
		return err
	}
	h.mu.Lock()
	h.oleEmbedded = true
	h.mu.Unlock()

	if err := registerHostClass(); err != nil {
		h.resetEmbeddedOnError(err)
		return err
	}

	// Ensure parent clips child windows so MyGo's D3D11 surface does not paint over our ActiveX child.
	pStyle, _, _ := procGetWindowLongPtrW.Call(parentHwnd, gwlStyle)
	if (pStyle & wsClipChildren) == 0 {
		procSetWindowLongPtrW.Call(parentHwnd, gwlStyle, pStyle|wsClipChildren)
	}

	// Record parent's initial on-screen rect for offscreen hide/show restore.
	var pr rect
	if r1, _, _ := procGetWindowRect.Call(parentHwnd, uintptr(unsafe.Pointer(&pr))); r1 != 0 && pr.left > -10000 {
		h.mu.Lock()
		h.savedRect = pr
		h.hasSaved = true
		h.mu.Unlock()
	}

	var cr rect
	procGetClientRect.Call(parentHwnd, uintptr(unsafe.Pointer(&cr)))
	topPx := dipToPx(parentHwnd, topInsetDIP)
	childW := max(1, int(cr.right-cr.left))
	childH := max(1, int(cr.bottom-cr.top)-topPx)

	hInst, _, _ := procGetModuleHandleW.Call(0)
	clsPtr, _ := windows.UTF16PtrFromString(hostClassName)

	containerHwnd, _, createErr := procCreateWindowExW.Call(
		0,
		uintptr(unsafe.Pointer(clsPtr)),
		0,
		wsChild|wsVisible|wsClipSiblings|wsClipChildren,
		0, uintptr(topPx),
		uintptr(childW), uintptr(childH),
		parentHwnd,
		0, hInst, 0,
	)
	if containerHwnd == 0 {
		err := fmt.Errorf("创建嵌入式子会话容器失败: %w", createErr)
		h.resetEmbeddedOnError(err)
		return err
	}

	// Place above MyGoSurface sibling so RDP video frames render cleanly beneath the custom title bar.
	procSetWindowPos.Call(
		containerHwnd,
		hwndTop,
		0, uintptr(topPx),
		uintptr(childW), uintptr(childH),
		swpNoActivate|swpShowWindow,
	)

	activeHostsMu.Lock()
	activeHosts[containerHwnd] = h
	activeHostsMu.Unlock()

	h.mu.Lock()
	h.hwnd = containerHwnd
	h.mu.Unlock()

	ctrl, err := createRDPControl(containerHwnd, childW, childH, opts, h.cb.OnLog)
	if err != nil {
		activeHostsMu.Lock()
		delete(activeHosts, containerHwnd)
		activeHostsMu.Unlock()
		procDestroyWindow.Call(containerHwnd)
		h.resetEmbeddedOnError(err)
		return err
	}

	h.mu.Lock()
	ctrl.embedded = true
	h.ctrl = ctrl
	h.snap.State = StateConnecting
	h.snap.ScalePct = 100
	h.snap.LastError = ""
	h.mu.Unlock()
	h.layoutViewportOnThread(containerHwnd, childW, childH)
	h.emitState()

	if opts.AlwaysOnTop {
		h.applyTopMostOnThread(parentHwnd, true)
	}
	if opts.StartHidden {
		h.applyHideOnThread(parentHwnd)
	}

	if err := ctrl.Connect(); err != nil {
		ctrl.Release()
		activeHostsMu.Lock()
		delete(activeHosts, containerHwnd)
		activeHostsMu.Unlock()
		procDestroyWindow.Call(containerHwnd)
		h.resetEmbeddedOnError(err)
		return err
	}

	h.log("INFO", fmt.Sprintf("子会话连接请求已发出（%dx%d）", opts.DesktopWidth, opts.DesktopHeight))
	procSetTimer.Call(containerHwnd, timerPollStateID, 500, 0)
	return nil
}

// SyncEmbeddedBounds repositions the embedded RDP container to fill the parent window
// directly beneath the custom title bar. Must be called on the parent window's UI thread.
func (h *Host) SyncEmbeddedBounds() {
	h.mu.RLock()
	embedded := h.embedded
	parent := h.parentHwnd
	child := h.hwnd
	topDIP := h.topInsetDIP
	h.mu.RUnlock()

	if !embedded || parent == 0 || child == 0 {
		return
	}

	var cr rect
	if r1, _, _ := procGetClientRect.Call(parent, uintptr(unsafe.Pointer(&cr))); r1 == 0 {
		return
	}
	topPx := dipToPx(parent, topDIP)
	w := max(1, int(cr.right-cr.left))
	ht := max(1, int(cr.bottom-cr.top)-topPx)

	procSetWindowPos.Call(
		child,
		hwndTop,
		0, uintptr(topPx),
		uintptr(w), uintptr(ht),
		swpNoActivate,
	)
}

// DetachEmbedded disconnects and tears down the embedded RDP container on the UI thread
// without destroying the parent MyGo window.
func (h *Host) DetachEmbedded() {
	h.mu.Lock()
	if !h.embedded || h.hwnd == 0 {
		h.mu.Unlock()
		return
	}
	hwnd := h.hwnd
	parent := h.parentHwnd
	wasOffscreen := h.offscreen
	h.closing = true
	h.snap.State = StateDisconnecting
	h.mu.Unlock()
	h.emitState()

	// Restore parent window extended styles if it was hidden offscreen before tearing down.
	if wasOffscreen && parent != 0 {
		ex, _, _ := procGetWindowLongPtrW.Call(parent, gwlExStyle)
		ex = (ex &^ (wsExToolWindow | wsExNoActivate)) | wsExAppWindow
		procSetWindowLongPtrW.Call(parent, gwlExStyle, ex)
	}

	h.cleanupAndDestroyOnThread(hwnd)
	h.finishEmbeddedTeardown()
}

func (h *Host) finishEmbeddedTeardown() {
	h.mu.Lock()
	hwnd := h.hwnd
	oleInit := h.oleEmbedded
	h.hwnd = 0
	h.parentHwnd = 0
	h.ctrl = nil
	h.embedded = false
	h.oleEmbedded = false
	h.offscreen = false
	if h.snap.State != StateError {
		h.snap.State = StateStopped
	}
	h.snap.Visible = false
	h.snap.MouseLocked = false
	h.snap.RawMouseActive = false
	h.mu.Unlock()

	if hwnd != 0 {
		activeHostsMu.Lock()
		delete(activeHosts, hwnd)
		activeHostsMu.Unlock()
	}
	if oleInit {
		oleUninitSTA()
	}
	h.emitState()
}

func (h *Host) resetEmbeddedOnError(err error) {
	h.mu.Lock()
	oleInit := h.oleEmbedded
	h.hwnd = 0
	h.parentHwnd = 0
	h.ctrl = nil
	h.embedded = false
	h.oleEmbedded = false
	h.mu.Unlock()

	if oleInit {
		oleUninitSTA()
	}
	h.setError(err)
}

//go:build windows

package rdphost

import (
	"fmt"
	"math"
	"syscall"
	"unsafe"

	"github.com/go-ole/go-ole"
	"github.com/go-ole/go-ole/oleutil"
	"golang.org/x/sys/windows"
)

var (
	modAtl              = windows.NewLazySystemDLL("atl.dll")
	procAtlAxWinInit    = modAtl.NewProc("AtlAxWinInit")
	procAtlAxGetControl = modAtl.NewProc("AtlAxGetControl")

	modOle32            = windows.NewLazySystemDLL("ole32.dll")
	procOleInitialize   = modOle32.NewProc("OleInitialize")
	procOleUninitialize = modOle32.NewProc("OleUninitialize")
)

// IID_IMsRdpExtendedSettings = {302D8188-0052-4807-806A-362B628F9AC5}
var iidIMsRdpExtendedSettings = ole.NewGUID("{302D8188-0052-4807-806A-362B628F9AC5}")

// rdpControl wraps the COM interfaces of an embedded MsTscAx ActiveX control.
type rdpControl struct {
	embedded          bool
	axHwnd            uintptr
	unk               *ole.IUnknown
	disp              *ole.IDispatch
	desktopW          int
	desktopH          int
	smartSizingOpt    bool
	activeSmartSizing bool
	activeZoom        uint32
}

// aspectLayout describes the centered aspect-ratio-preserving bounds of the RDP surface inside a viewport.
type aspectLayout struct {
	X        int
	Y        int
	W        int
	H        int
	ScalePct int
	WantZoom uint32 // >100 when upscaling via IMsRdpExtendedSettings.ZoomLevel is desired.
}

var standardZoomTiers = []uint32{500, 400, 300, 250, 200, 175, 150, 125, 100}

// calcAspectFitLayout computes an aspect-ratio-preserving rectangle for desktopW x desktopH
// inside viewportW x viewportH.
func calcAspectFitLayout(viewportW, viewportH, desktopW, desktopH int, smartSizing, connected bool) aspectLayout {
	if viewportW < 1 {
		viewportW = 1
	}
	if viewportH < 1 {
		viewportH = 1
	}
	if desktopW < 1 || desktopH < 1 {
		return aspectLayout{X: 0, Y: 0, W: viewportW, H: viewportH, ScalePct: 100, WantZoom: 100}
	}

	if !smartSizing {
		// 1:1 native pixel mode: center inside viewport when smaller, otherwise fill viewport (scrollbars).
		w := min(viewportW, desktopW)
		h := min(viewportH, desktopH)
		return aspectLayout{
			X:        (viewportW - w) / 2,
			Y:        (viewportH - h) / 2,
			W:        w,
			H:        h,
			ScalePct: 100,
			WantZoom: 100,
		}
	}

	scaleW := float64(viewportW) / float64(desktopW)
	scaleH := float64(viewportH) / float64(desktopH)
	scale := math.Min(scaleW, scaleH)

	if scale <= 1.0 {
		fitW := max(1, int(math.Round(float64(desktopW)*scale)))
		fitH := max(1, int(math.Round(float64(desktopH)*scale)))
		if fitW > viewportW {
			fitW = viewportW
		}
		if fitH > viewportH {
			fitH = viewportH
		}
		pct := max(1, int(math.Round(scale*100)))
		return aspectLayout{
			X:        (viewportW - fitW) / 2,
			Y:        (viewportH - fitH) / 2,
			W:        fitW,
			H:        fitH,
			ScalePct: pct,
			WantZoom: 100,
		}
	}

	// Viewport is larger than native desktop resolution.
	// Before connection is established, keep 1:1 centered on dark canvas to avoid mstscax pre-connect zoom bugs.
	if !connected {
		return aspectLayout{
			X:        (viewportW - desktopW) / 2,
			Y:        (viewportH - desktopH) / 2,
			W:        desktopW,
			H:        desktopH,
			ScalePct: 100,
			WantZoom: 100,
		}
	}

	wantZoom := uint32(math.Floor(scale * 100))
	if wantZoom < 100 {
		wantZoom = 100
	}
	if wantZoom > 500 {
		wantZoom = 500
	}
	fitW := min(viewportW, max(1, int(math.Round(float64(desktopW)*float64(wantZoom)/100.0))))
	fitH := min(viewportH, max(1, int(math.Round(float64(desktopH)*float64(wantZoom)/100.0))))
	return aspectLayout{
		X:        (viewportW - fitW) / 2,
		Y:        (viewportH - fitH) / 2,
		W:        fitW,
		H:        fitH,
		ScalePct: int(wantZoom),
		WantZoom: wantZoom,
	}
}

func nearestLowerZoomTier(target uint32) uint32 {
	for _, tier := range standardZoomTiers {
		if tier <= target {
			return tier
		}
	}
	return 100
}

// iMsRdpExtendedSettings represents the raw COM vtable of IMsRdpExtendedSettings.
type iMsRdpExtendedSettings struct {
	vtbl *iMsRdpExtendedSettingsVtbl
}

type iMsRdpExtendedSettingsVtbl struct {
	QueryInterface uintptr
	AddRef         uintptr
	Release        uintptr
	PutProperty    uintptr
	GetProperty    uintptr
}

func (ext *iMsRdpExtendedSettings) Release() {
	if ext == nil || ext.vtbl == nil {
		return
	}
	syscall.SyscallN(ext.vtbl.Release, uintptr(unsafe.Pointer(ext)))
}

func (ext *iMsRdpExtendedSettings) PutBoolProperty(name string, value bool) error {
	if ext == nil || ext.vtbl == nil {
		return fmt.Errorf("IMsRdpExtendedSettings 接口为空")
	}
	bstr := ole.SysAllocString(name)
	if bstr == nil {
		return fmt.Errorf("SysAllocString(%q) 失败", name)
	}
	defer ole.SysFreeString(bstr)

	var vbool int64
	if value {
		// COM VARIANT_TRUE is -1 (0xFFFF).
		vbool = 0xFFFF
	}
	v := ole.NewVariant(ole.VT_BOOL, vbool)
	hr, _, _ := syscall.SyscallN(
		ext.vtbl.PutProperty,
		uintptr(unsafe.Pointer(ext)),
		uintptr(unsafe.Pointer(bstr)),
		uintptr(unsafe.Pointer(&v)),
	)
	if int32(hr) < 0 {
		return fmt.Errorf("put_Property(%q) 失败: HRESULT=0x%08X", name, uint32(hr))
	}
	return nil
}

func (ext *iMsRdpExtendedSettings) PutUint32Property(name string, value uint32) error {
	if ext == nil || ext.vtbl == nil {
		return fmt.Errorf("IMsRdpExtendedSettings 接口为空")
	}
	bstr := ole.SysAllocString(name)
	if bstr == nil {
		return fmt.Errorf("SysAllocString(%q) 失败", name)
	}
	defer ole.SysFreeString(bstr)

	v := ole.NewVariant(ole.VT_UI4, int64(value))
	hr, _, _ := syscall.SyscallN(
		ext.vtbl.PutProperty,
		uintptr(unsafe.Pointer(ext)),
		uintptr(unsafe.Pointer(bstr)),
		uintptr(unsafe.Pointer(&v)),
	)
	if int32(hr) < 0 {
		return fmt.Errorf("put_Property(%q=%d) 失败: HRESULT=0x%08X", name, value, uint32(hr))
	}
	return nil
}

func (ext *iMsRdpExtendedSettings) GetUint32Property(name string) (uint32, error) {
	if ext == nil || ext.vtbl == nil {
		return 0, fmt.Errorf("IMsRdpExtendedSettings 接口为空")
	}
	bstr := ole.SysAllocString(name)
	if bstr == nil {
		return 0, fmt.Errorf("SysAllocString(%q) 失败", name)
	}
	defer ole.SysFreeString(bstr)

	var v ole.VARIANT
	hr, _, _ := syscall.SyscallN(
		ext.vtbl.GetProperty,
		uintptr(unsafe.Pointer(ext)),
		uintptr(unsafe.Pointer(bstr)),
		uintptr(unsafe.Pointer(&v)),
	)
	if int32(hr) < 0 {
		return 0, fmt.Errorf("get_Property(%q) 失败: HRESULT=0x%08X", name, uint32(hr))
	}
	defer v.Clear()
	return uint32(v.Val), nil
}

func oleInitSTA() error {
	hr, _, _ := procOleInitialize.Call(0)
	// S_OK (0) and S_FALSE (1) both indicate STA is initialized.
	if int32(hr) < 0 {
		return fmt.Errorf("OleInitialize 失败: HRESULT=0x%08X", uint32(hr))
	}
	return nil
}

func oleUninitSTA() {
	procOleUninitialize.Call()
}

func atlAxWinInit() error {
	if err := procAtlAxWinInit.Find(); err != nil {
		return fmt.Errorf("未找到 atl.dll!AtlAxWinInit: %w", err)
	}
	r1, _, lastErr := procAtlAxWinInit.Call()
	if r1 == 0 {
		return fmt.Errorf("AtlAxWinInit 失败: %w", lastErr)
	}
	return nil
}

// createRDPControl creates an AtlAxWin child window hosting MsTscAx and configures it for child sessions.
func createRDPControl(parentHwnd uintptr, width, height int, opts Options, logFn func(level, msg string)) (*rdpControl, error) {
	if err := atlAxWinInit(); err != nil {
		return nil, err
	}

	className, err := windows.UTF16PtrFromString("AtlAxWin")
	if err != nil {
		return nil, err
	}

	// Try ProgIDs in order of preference. MsTscAx.MsTscAx resolves via CurVer on modern Windows.
	progIDs := []string{
		"MsTscAx.MsTscAx",
		"MsTscAx.MsTscAx.10",
		"MsTscAx.MsTscAx.9",
	}

	var axHwnd uintptr
	var unk *ole.IUnknown
	var lastCreateErr error

	for _, progID := range progIDs {
		wndName, _ := windows.UTF16PtrFromString(progID)
		h, _, createErr := procCreateWindowExW.Call(
			0,
			uintptr(unsafe.Pointer(className)),
			uintptr(unsafe.Pointer(wndName)),
			wsChild|wsVisible|wsClipChildren|wsClipSiblings,
			0, 0,
			uintptr(width), uintptr(height),
			parentHwnd,
			0,
			0,
			0,
		)
		if h == 0 {
			lastCreateErr = fmt.Errorf("创建 AtlAxWin(%s) 失败: %w", progID, createErr)
			continue
		}

		var rawUnk unsafe.Pointer
		hr, _, _ := procAtlAxGetControl.Call(h, uintptr(unsafe.Pointer(&rawUnk)))
		if int32(hr) < 0 || rawUnk == nil {
			procDestroyWindow.Call(h)
			lastCreateErr = fmt.Errorf("AtlAxGetControl(%s) 失败: HRESULT=0x%08X", progID, uint32(hr))
			continue
		}

		axHwnd = h
		unk = (*ole.IUnknown)(rawUnk)
		if logFn != nil {
			logFn("INFO", fmt.Sprintf("已加载 RDP ActiveX 控件: %s", progID))
		}
		break
	}

	if axHwnd == 0 || unk == nil {
		if lastCreateErr != nil {
			return nil, lastCreateErr
		}
		return nil, fmt.Errorf("无法初始化任何 MsTscAx ActiveX 控件")
	}

	disp, err := unk.QueryInterface(ole.IID_IDispatch)
	if err != nil || disp == nil {
		unk.Release()
		procDestroyWindow.Call(axHwnd)
		return nil, fmt.Errorf("获取 IDispatch 失败: %w", err)
	}

	ctrl := &rdpControl{
		axHwnd:            axHwnd,
		unk:               unk,
		disp:              disp,
		desktopW:          opts.DesktopWidth,
		desktopH:          opts.DesktopHeight,
		smartSizingOpt:    opts.SmartSizing,
		activeSmartSizing: opts.SmartSizing,
		activeZoom:        100,
	}

	if err := ctrl.configure(opts, logFn); err != nil {
		ctrl.Release()
		return nil, err
	}
	return ctrl, nil
}

func (c *rdpControl) configure(opts Options, logFn func(level, msg string)) error {
	// 1. Basic RDP properties.
	if _, err := oleutil.PutProperty(c.disp, "Server", "localhost"); err != nil {
		return fmt.Errorf("设置 Server 失败: %w", err)
	}
	if opts.DesktopWidth > 0 {
		_, _ = oleutil.PutProperty(c.disp, "DesktopWidth", int32(opts.DesktopWidth))
	}
	if opts.DesktopHeight > 0 {
		_, _ = oleutil.PutProperty(c.disp, "DesktopHeight", int32(opts.DesktopHeight))
	}
	if opts.ColorDepth > 0 {
		_, _ = oleutil.PutProperty(c.disp, "ColorDepth", int32(opts.ColorDepth))
	}

	// 2. AdvancedSettings2 (scaling, audio, clipboard, performance).
	if advVar, err := oleutil.GetProperty(c.disp, "AdvancedSettings2"); err == nil && advVar != nil {
		if adv := advVar.ToIDispatch(); adv != nil {
			_, _ = oleutil.PutProperty(adv, "SmartSizing", opts.SmartSizing)
			_, _ = oleutil.PutProperty(adv, "AudioRedirectionMode", int32(opts.AudioMode))
			_, _ = oleutil.PutProperty(adv, "EnableWindowsKey", int32(1))
			_, _ = oleutil.PutProperty(adv, "DisplayConnectionBar", false)
			_, _ = oleutil.PutProperty(adv, "RedirectClipboard", opts.RedirectClipboard)
			_, _ = oleutil.PutProperty(adv, "RedirectDrives", false)
			_, _ = oleutil.PutProperty(adv, "RedirectPrinters", false)
			_, _ = oleutil.PutProperty(adv, "RedirectPorts", false)
			_, _ = oleutil.PutProperty(adv, "RedirectSmartCards", false)
			_, _ = oleutil.PutProperty(adv, "BitmapPeristence", int32(1))
			if opts.DisableWallpaper {
				// TS_PERF_DISABLE_WALLPAPER (0x1) | TS_PERF_DISABLE_FULLWINDOWDRAG (0x2) | TS_PERF_DISABLE_MENUANIMATIONS (0x4)
				_, _ = oleutil.PutProperty(adv, "PerformanceFlags", int32(0x07))
			}
		}
		_ = advVar.Clear()
	}

	// 3. Security & relative mouse settings for local loopback child session:
	// Child sessions require CredSSP enabled; AuthenticationLevel=0 avoids cert warning prompts.
	if adv5Var, err := oleutil.GetProperty(c.disp, "AdvancedSettings5"); err == nil && adv5Var != nil {
		if adv5 := adv5Var.ToIDispatch(); adv5 != nil {
			_, _ = oleutil.PutProperty(adv5, "AuthenticationLevel", int32(0))
		}
		_ = adv5Var.Clear()
	}
	if opts.RDPRelativeMouse {
		if adv6Var, err := oleutil.GetProperty(c.disp, "AdvancedSettings6"); err == nil && adv6Var != nil {
			if adv6 := adv6Var.ToIDispatch(); adv6 != nil {
				_, _ = oleutil.PutProperty(adv6, "RelativeMouseMode", true)
			}
			_ = adv6Var.Clear()
		}
	}
	if adv7Var, err := oleutil.GetProperty(c.disp, "AdvancedSettings7"); err == nil && adv7Var != nil {
		if adv7 := adv7Var.ToIDispatch(); adv7 != nil {
			_, _ = oleutil.PutProperty(adv7, "EnableCredSspSupport", true)
		}
		_ = adv7Var.Clear()
	}
	if adv8Var, err := oleutil.GetProperty(c.disp, "AdvancedSettings8"); err == nil && adv8Var != nil {
		if adv8 := adv8Var.ToIDispatch(); adv8 != nil {
			_, _ = oleutil.PutProperty(adv8, "EnableCredSspSupport", true)
		}
		_ = adv8Var.Clear()
	}

	// 4. Critical: IMsRdpExtendedSettings -> ConnectToChildSession = TRUE.
	var extPtr unsafe.Pointer
	hr, _, _ := syscall.SyscallN(
		c.unk.VTable().QueryInterface,
		uintptr(unsafe.Pointer(c.unk)),
		uintptr(unsafe.Pointer(iidIMsRdpExtendedSettings)),
		uintptr(unsafe.Pointer(&extPtr)),
	)
	if int32(hr) < 0 || extPtr == nil {
		return fmt.Errorf("查询 IMsRdpExtendedSettings 失败: HRESULT=0x%08X", uint32(hr))
	}
	ext := (*iMsRdpExtendedSettings)(extPtr)
	defer ext.Release()

	if err := ext.PutBoolProperty("ConnectToChildSession", true); err != nil {
		return fmt.Errorf("启用 ConnectToChildSession 失败: %w", err)
	}
	if opts.EnableHardwareMode {
		if err := ext.PutBoolProperty("EnableHardwareMode", true); err != nil && logFn != nil {
			logFn("WARN", fmt.Sprintf("设置硬件加速属性失败（将回退默认渲染）: %v", err))
		}
	}
	return nil
}

func (c *rdpControl) Connect() error {
	if c == nil || c.disp == nil {
		return fmt.Errorf("RDP 控件尚未初始化")
	}
	res, err := oleutil.CallMethod(c.disp, "Connect")
	if res != nil {
		_ = res.Clear()
	}
	if err != nil {
		return fmt.Errorf("调用 RDP Connect() 失败: %w", err)
	}
	return nil
}

func (c *rdpControl) Disconnect() {
	if c == nil || c.disp == nil {
		return
	}
	if c.ConnectedState() != 0 {
		res, _ := oleutil.CallMethod(c.disp, "Disconnect")
		if res != nil {
			_ = res.Clear()
		}
	}
}

// ConnectedState returns the MsTscAx.Connected property: 0=disconnected, 1=connected, 2=connecting.
func (c *rdpControl) ConnectedState() int {
	if c == nil || c.disp == nil {
		return 0
	}
	v, err := oleutil.GetProperty(c.disp, "Connected")
	if err != nil || v == nil {
		return 0
	}
	defer v.Clear()
	switch val := v.Value().(type) {
	case int16:
		return int(val)
	case int32:
		return int(val)
	case int:
		return val
	default:
		return int(v.Val & 0xFFFF)
	}
}

func (c *rdpControl) queryExtendedSettings() *iMsRdpExtendedSettings {
	if c == nil || c.unk == nil {
		return nil
	}
	var extPtr unsafe.Pointer
	hr, _, _ := syscall.SyscallN(
		c.unk.VTable().QueryInterface,
		uintptr(unsafe.Pointer(c.unk)),
		uintptr(unsafe.Pointer(iidIMsRdpExtendedSettings)),
		uintptr(unsafe.Pointer(&extPtr)),
	)
	if int32(hr) < 0 || extPtr == nil {
		return nil
	}
	return (*iMsRdpExtendedSettings)(extPtr)
}

func (c *rdpControl) setSmartSizing(enabled bool) {
	if c == nil || c.disp == nil || c.activeSmartSizing == enabled {
		return
	}
	if advVar, err := oleutil.GetProperty(c.disp, "AdvancedSettings2"); err == nil && advVar != nil {
		if adv := advVar.ToIDispatch(); adv != nil {
			if _, err := oleutil.PutProperty(adv, "SmartSizing", enabled); err == nil {
				c.activeSmartSizing = enabled
			}
		}
		_ = advVar.Clear()
	}
}

// setZoomLevel applies IMsRdpExtendedSettings.ZoomLevel safely when connected.
// It returns the effective zoom percentage actually accepted by mstscax.dll.
func (c *rdpControl) setZoomLevel(target uint32) uint32 {
	if target < 100 {
		target = 100
	}
	if target > 500 {
		target = 500
	}
	if c == nil || c.unk == nil {
		return 100
	}
	if c.activeZoom == target {
		return c.activeZoom
	}
	ext := c.queryExtendedSettings()
	if ext == nil {
		return c.activeZoom
	}
	defer ext.Release()

	applied := uint32(100)
	if err := ext.PutUint32Property("ZoomLevel", target); err == nil {
		applied = target
	} else {
		tier := nearestLowerZoomTier(target)
		if tier != target && ext.PutUint32Property("ZoomLevel", tier) == nil {
			applied = tier
		} else {
			return c.activeZoom
		}
	}

	if got, err := ext.GetUint32Property("ZoomLevel"); err == nil && got >= 100 && got <= 500 {
		applied = got
	}
	c.activeZoom = applied
	return applied
}

// MsTscAx paints a one-pixel outline inside its client area while connecting.
// Clip just that startup surface at the parent, never the connected desktop.
func embeddedBounds(lay aspectLayout, width, height int, connected bool) aspectLayout {
	if !connected {
		lay.X, lay.Y = -1, -1
		lay.W, lay.H = width+2, height+2
	}
	return lay
}

// LayoutViewport positions and scales the RDP ActiveX surface inside viewportW x viewportH
// while strictly preserving the configured desktop aspect ratio (both downscaling and upscaling).
// Returns the effective display scale percentage.
func (c *rdpControl) LayoutViewport(viewportW, viewportH int, connected bool) int {
	if c == nil || c.axHwnd == 0 {
		return 100
	}
	if viewportW < 1 {
		viewportW = 1
	}
	if viewportH < 1 {
		viewportH = 1
	}

	lay := calcAspectFitLayout(viewportW, viewportH, c.desktopW, c.desktopH, c.smartSizingOpt, connected)

	if c.smartSizingOpt && connected {
		if lay.WantZoom > 100 {
			// SmartSizing and ZoomLevel are mutually exclusive in mstscax.dll:
			// disable SmartSizing before applying ZoomLevel for upscaling.
			c.setSmartSizing(false)
			actualZoom := c.setZoomLevel(lay.WantZoom)
			fitW := min(viewportW, max(1, int(math.Round(float64(c.desktopW)*float64(actualZoom)/100.0))))
			fitH := min(viewportH, max(1, int(math.Round(float64(c.desktopH)*float64(actualZoom)/100.0))))
			lay.W = fitW
			lay.H = fitH
			lay.X = (viewportW - fitW) / 2
			lay.Y = (viewportH - fitH) / 2
			lay.ScalePct = int(actualZoom)
		} else {
			// Downscaling or 1:1: reset ZoomLevel to 100 first, then enable SmartSizing.
			if c.activeZoom != 100 {
				c.setZoomLevel(100)
			}
			c.setSmartSizing(true)
		}
	}

	if c.embedded {
		lay = embeddedBounds(lay, viewportW, viewportH, connected)
	}
	procMoveWindow.Call(c.axHwnd, uintptr(lay.X), uintptr(lay.Y), uintptr(lay.W), uintptr(lay.H), 1)
	return lay.ScalePct
}

func (c *rdpControl) Resize(width, height int) {
	c.LayoutViewport(width, height, c.ConnectedState() == 1)
}

func (c *rdpControl) Release() {
	if c == nil {
		return
	}
	if c.disp != nil {
		c.disp.Release()
		c.disp = nil
	}
	if c.unk != nil {
		c.unk.Release()
		c.unk = nil
	}
	if c.axHwnd != 0 {
		procDestroyWindow.Call(c.axHwnd)
		c.axHwnd = 0
	}
}

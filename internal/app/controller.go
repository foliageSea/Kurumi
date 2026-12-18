//go:build windows

package app

import (
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"kurumi/internal/agentctrl"
	"kurumi/internal/childsession"
	"kurumi/internal/config"
	"kurumi/internal/history"
	"kurumi/internal/inputbridge"
	"kurumi/internal/mcpserver"
	"kurumi/internal/rdphost"
)

const (
	pageDashboard = "dashboard"
	pageProcesses = "processes"
	pageActivity  = "activity"
	pageLogs      = "logs"

	settingsTabSession    = "session"
	settingsTabMouse      = "mouse"
	settingsTabKeepAlive  = "keepalive"
	settingsTabHotkeys    = "hotkeys"
	settingsTabMCP        = "mcp"
	settingsTabAppearance = "appearance"
	settingsTabAbout      = "about"

	appLicense   = "MIT"
	appCopyright = "© 2026 Kurumi"
	appRepoURL   = "https://github.com/foliageSea/Kurumi"

	mainWindowWidth           = 900
	mainWindowHeight          = 610
	settingsWindowWidth       = 640
	settingsWindowHeight      = 520
	settingsCloseCaptionGuard = 250 * time.Millisecond
)

// defaultAppVersion is the fallback version for unbundled dev builds.
// Release builds inject the actual version via `mygo build -version` (or -ldflags).
var defaultAppVersion = "dev"

func appVersion() string {
	if v := strings.TrimSpace(mygo.App.Version()); v != "" {
		return v
	}
	return defaultAppVersion
}

func appVersionLabel() string {
	v := appVersion()
	if v == "dev" || strings.HasPrefix(v, "v") || strings.HasPrefix(v, "V") {
		return v
	}
	return "v" + v
}

type logEntry struct {
	Time  string
	Level string
	Text  string
}

type pendingToast struct {
	Title string
	Desc  string
	Kind  string // "", "error"
}

// App owns all UI state and coordinates the Windows child session, RDP host, tray, and hotkeys.
// All fields read/written by view() are mutated on the MyGo main thread.
type App struct {
	win                           *mygo.Window
	settingsWin                   *mygo.Window
	settingsClosedAt              time.Time
	stageWin                      *mygo.Window
	stageClosing                  bool
	tray                          *mygo.Tray
	host                          *rdphost.Host
	inputBridge                   *inputbridge.Server
	ctrlBridge                    *agentctrl.Server
	mcpSrv                        *mcpserver.Server
	history                       *history.Store
	historyDir, historyErr        string
	historyStats                  history.Stats
	historyRevision, statsRequest uint64
	appliedHistory                history.Options

	cfg         config.Config
	configPath  string
	page        string
	settingsTab string
	quitting    atomic.Bool
	stopOnce    sync.Once

	// Power management release closures.
	releaseKeepRunning func()
	releaseKeepAwake   func()

	// Live environment & host snapshots.
	env           childsession.EnvReport
	hostSnap      rdphost.Snapshot
	busyOp        bool
	rdpFrameBusy  bool
	logoffSID     uint32
	logoffStarted time.Time
	sessionEpoch  uint64 // invalidate in-flight environment and process snapshots on stop
	leanStartup   *childsession.LeanStartup
	leanDeadline  time.Time
	leanItems     []childsession.StartupItem
	leanListErr   error

	// Process monitor state.
	procs             []childsession.ProcessInfo
	procQuery         string
	procSort          ui.SortOrder
	procList          ui.ListState
	selectedProcIdx   int
	procLastRefresh   time.Time
	procInspectHost   bool // Allow inspecting main session when no child session is active.
	procTotalMemBytes uint64
	procErr           string
	procLoading       bool

	// Hotkey status and draft inputs on settings page.
	bossKeyDraft     string
	consoleKeyDraft  string
	mouseKeyDraft    string
	bossKeyStatus    string
	consoleKeyStatus string
	mouseKeyStatus   string
	agentConnected   bool
	ctrlConnected    bool
	agentRetry       agentRetryState
	mcpActivity      mcpserver.ActivitySnapshot
	mcpPortDraft     string
	mcpTokenDraft    string
	mcpAllowKill     atomic.Bool
	mcpAllowLaunch   atomic.Bool

	// Log stream.
	logs           []logEntry
	logLevelFilter string
	logScroll      ui.ScrollState
	timeline       timelineState

	// Pending toast notifications queued from callbacks to render on next frame.
	pendingToasts []pendingToast

	// Stop channel for background ticker.
	stopBg chan struct{}
}

// Run starts the Kurumi Native UI application.
func Run() error {
	cfg, err := config.Load()
	if err != nil {
		log.Printf("config load warning: %v", err)
	}
	cfgPath, _ := config.FilePath()

	a := &App{
		cfg:             cfg,
		configPath:      cfgPath,
		page:            pageDashboard,
		settingsTab:     settingsTabSession,
		selectedProcIdx: -1,
		procSort:        ui.SortOrder{Column: "内存", Descending: true},
		bossKeyDraft:    cfg.BossKeyShortcut,
		consoleKeyDraft: cfg.ShowConsoleShortcut,
		mouseKeyDraft:   cfg.MouseLockShortcut,
		mcpPortDraft:    fmt.Sprintf("%d", cfg.MCPPort),
		mcpTokenDraft:   cfg.MCPAuthToken,
		stopBg:          make(chan struct{}),
	}
	a.syncMCPPermissions()

	// Sync auto-start flag with actual Startup folder entry on load.
	a.cfg.AutoStartInputAgent = inputbridge.IsAutoStartEnabled()

	a.host = rdphost.New(rdphost.Callbacks{
		OnStateChange: func(snap rdphost.Snapshot) {
			a.onMain(func() {
				if (a.hostSnap.State == rdphost.StateConnected) != (snap.State == rdphost.StateConnected) {
					a.mcpSrv.NewDesktopEpoch()
				}
				a.hostSnap = snap
				if snap.State == rdphost.StateStopped || snap.State == rdphost.StateError {
					if a.stageWin != nil && !a.stageClosing {
						a.closeStageWindow()
					}
				}
				a.refreshEnvAsync()
				if snap.State == rdphost.StateConnected {
					a.refreshProcessesAsync()
				}
				a.invalidate()
			})
		},
		OnHiddenByX: func() {
			a.onMain(func() {
				a.addLog("INFO", "子会话窗口已转入后台继续运行")
				a.queueToast("子会话已转入后台保活", fmt.Sprintf("按老板键 [%s] 或在主控台随时呼出", a.cfg.BossKeyShortcut), "")
				a.invalidate()
			})
		},
		OnLog: func(level, msg string) {
			a.onMain(func() {
				a.addLog(level, msg)
				a.invalidate()
			})
		},
	})

	a.inputBridge = inputbridge.NewServer(func(connected bool) {
		a.onMain(func() {
			a.agentConnected = connected
			if connected {
				a.addLog("INFO", "子会话 3D 输入代理已连接")
			} else {
				a.addLog("INFO", "子会话 3D 输入代理已断开")
			}
			a.invalidate()
		})
	})
	a.host.SetInputBridge(a.inputBridge)

	a.ctrlBridge = agentctrl.NewServer(func(connected bool) {
		a.onMain(func() {
			a.ctrlConnected = connected
			if connected {
				a.addLog("INFO", "子会话 AI 控制代理已连接")
			} else {
				a.addLog("INFO", "子会话 AI 控制代理已断开")
			}
			a.invalidate()
		})
	})

	mygo.App.SetName("Kurumi")
	if mygo.App.Version() == "" {
		mygo.App.SetVersion(defaultAppVersion)
	}
	a.mcpSrv = mcpserver.New(appVersion(), &appMCPBackend{app: a})
	a.initHistory()
	applyThemePreference(cfg.Theme)

	mygo.App.OnBeforeQuit(func(*mygo.QuitEvent) {
		a.quitting.Store(true)
	})
	mygo.App.OnWillQuit(func(*mygo.QuitEvent) {
		a.quitting.Store(true)
		a.stopOnce.Do(func() { close(a.stopBg) })
		mygo.GlobalShortcut.UnregisterAll()
		if a.releaseKeepRunning != nil {
			a.releaseKeepRunning()
			a.releaseKeepRunning = nil
		}
		if a.releaseKeepAwake != nil {
			a.releaseKeepAwake()
			a.releaseKeepAwake = nil
		}
		if a.cfg.DisconnectOnQuit && a.host != nil && a.host.IsRunning() {
			a.host.DetachEmbedded()
			a.host.Stop()
		}
		if a.stageWin != nil {
			a.stageClosing = true
			a.stageWin.Destroy()
			a.stageWin = nil
		}
		a.finishLeanStartup()
		if a.mcpSrv != nil {
			_ = a.mcpSrv.Stop()
		}
		a.closeHistory()
		if a.ctrlBridge != nil {
			a.ctrlBridge.Close()
		}
		if a.inputBridge != nil {
			a.inputBridge.Close()
		}
		if a.settingsWin != nil {
			a.settingsWin.Destroy()
			a.settingsWin = nil
		}
		if a.tray != nil {
			a.tray.Destroy()
		}
	})

	mygo.App.WhenReady(a.onReady)
	return mygo.App.Run()
}

func (a *App) onReady() {
	a.win = mygo.NewWindow(mygo.WindowOptions{
		Title:             "Kurumi",
		Width:             mainWindowWidth,
		Height:            mainWindowHeight,
		MinWidth:          mainWindowWidth,
		MinHeight:         mainWindowHeight,
		MaxWidth:          mainWindowWidth,
		MaxHeight:         mainWindowHeight,
		StateKey:          "main",
		TitleBarStyle:     mygo.TitleBarHidden,
		HideWindowButtons: true,
		DisableResize:     true,
		DisableMaximize:   true,
		DisableFullScreen: true,
		Content:           ui.View(a.view),
	})
	if a.win.IsMaximized() {
		a.win.Unmaximize()
	}
	a.win.SetSize(mainWindowWidth, mainWindowHeight)

	a.win.OnClose(func(e *mygo.CloseEvent) {
		if !a.quitting.Load() && a.cfg.MinimizeToTrayOnClose && a.tray != nil {
			e.PreventDefault()
			a.win.Hide()
			bossKey := a.cfg.BossKeyShortcut
			go func() {
				_ = mygo.NewNotification(mygo.NotificationOptions{
					ID:    "kurumi-tray",
					Title: "Kurumi 已最小化到托盘",
					Body:  fmt.Sprintf("子会话继续在后台运行，按 %s 可呼出/隐藏子会话画面。", bossKey),
				}).Show()
			}()
		}
	})

	a.addLog("INFO", "Kurumi 已启动（纯 Go + MyGo Native UI）")
	a.recoverLeanStartup()
	if a.historyErr != "" {
		a.addLog("WARN", "操作记录已降级为仅内存："+a.historyErr)
	}
	a.setupTray()
	a.applyPowerPolicy()
	a.applyGlobalHotkeys()
	if a.cfg.MCPEnabled {
		a.applyMCPServer()
	}

	// Initial environment check & auto registry fix if configured.
	a.env = childsession.CheckEnvironment()
	if a.cfg.AutoFixRegistry && !a.env.SuppressMinimizedOK {
		if err := childsession.EnsureSuppressWhenMinimized(); err == nil {
			a.addLog("INFO", "已自动写入 RemoteDesktop_SuppressWhenMinimized=2（防止最小化/后台冻结渲染）")
			a.env = childsession.CheckEnvironment()
		}
	}
	a.refreshProcessesAsync()
	go a.backgroundPoller()
}

func (a *App) backgroundPoller() {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()

	ticks := 0
	for {
		select {
		case <-a.stopBg:
			return
		case <-ticker.C:
			a.onMain(func() {
				ticks++
				a.pollLeanStartup(time.Now())
				a.ensureAgent(false)
				interval := max(1, a.cfg.ProcessIntervalSec)
				if a.cfg.ProcessAutoRefresh && ticks%interval == 0 {
					// Refresh environment & processes when active or on process page.
					if a.page == pageProcesses || a.hostSnap.State == rdphost.StateConnected || a.env.HasActiveChildSession {
						a.refreshProcessesAsync()
					}
				}
				if ticks%4 == 0 {
					a.refreshEnvAsync()
				}
			})
		}
	}
}

func (a *App) onMain(fn func()) {
	if a.win == nil || a.quitting.Load() {
		return
	}
	mygo.RunOnMain(func() {
		if a.quitting.Load() {
			return
		}
		defer recoverAndLog("main")
		fn()
	})
}

func recoverAndLog(scope string) {
	if r := recover(); r != nil {
		msg := fmt.Sprintf("[%s] PANIC (%s): %v\n%s\n", time.Now().Format(time.RFC3339), scope, r, string(debug.Stack()))
		fmt.Fprint(os.Stderr, msg)
		if dir, err := os.UserConfigDir(); err == nil {
			logDir := filepath.Join(dir, "Kurumi")
			_ = os.MkdirAll(logDir, 0o755)
			if f, err := os.OpenFile(filepath.Join(logDir, "crash.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644); err == nil {
				_, _ = f.WriteString(msg)
				_ = f.Close()
			}
		}
	}
}

func (a *App) invalidate() {
	if a.win != nil {
		a.win.Invalidate()
	}
	if a.settingsWin != nil {
		a.settingsWin.Invalidate()
	}
	if a.stageWin != nil {
		a.stageWin.Invalidate()
	}
}

func (a *App) closeStageWindow() {
	if a.stageWin == nil {
		return
	}
	a.stageClosing = true
	sw := a.stageWin
	a.stageWin = nil
	sw.Close()
	a.stageClosing = false
}

func (a *App) openSettings(tab string) {
	if tab != "" {
		a.settingsTab = tab
	} else if a.settingsTab == "" {
		a.settingsTab = settingsTabSession
	}
	a.bossKeyDraft = a.cfg.BossKeyShortcut
	a.consoleKeyDraft = a.cfg.ShowConsoleShortcut
	a.mouseKeyDraft = a.cfg.MouseLockShortcut
	a.mcpPortDraft = fmt.Sprintf("%d", a.cfg.MCPPort)
	a.mcpTokenDraft = a.cfg.MCPAuthToken
	if a.cfg.LeanStartup {
		a.refreshLeanItems()
	}

	if a.settingsWin != nil {
		a.settingsWin.Show()
		a.settingsWin.Focus()
		a.settingsWin.Invalidate()
		return
	}

	sw := mygo.NewWindow(mygo.WindowOptions{
		Title:             "Kurumi 设置",
		Width:             settingsWindowWidth,
		Height:            settingsWindowHeight,
		MinWidth:          settingsWindowWidth,
		MinHeight:         settingsWindowHeight,
		MaxWidth:          settingsWindowWidth,
		MaxHeight:         settingsWindowHeight,
		StateKey:          "settings",
		Parent:            a.win,
		TitleBarStyle:     mygo.TitleBarHidden,
		HideWindowButtons: true,
		DisableResize:     true,
		DisableMaximize:   true,
		DisableFullScreen: true,
		Content:           ui.View(a.viewSettingsWindow),
	})
	if sw.IsMaximized() {
		sw.Unmaximize()
	}
	sw.SetSize(settingsWindowWidth, settingsWindowHeight)
	sw.OnClose(func(*mygo.CloseEvent) {
		a.settingsClosedAt = time.Now()
		// Hand activation back to the main window while this non-modal owned
		// window still owns the foreground, otherwise Windows may activate
		// another app's window underneath during DestroyWindow.
		if !a.quitting.Load() && a.win != nil && a.win.IsVisible() && !a.win.IsMinimized() {
			a.win.Focus()
		}
	})
	sw.OnClosed(func() {
		if a.settingsWin == sw {
			a.settingsWin = nil
		}
		a.settingsClosedAt = time.Now()
		a.invalidate()
	})
	a.settingsWin = sw
}

func (a *App) ignoreMainCaptionClick(now time.Time) bool {
	if a.settingsClosedAt.IsZero() {
		return false
	}
	d := now.Sub(a.settingsClosedAt)
	return d >= 0 && d < settingsCloseCaptionGuard
}

func (a *App) closeSettings() {
	if a.settingsWin != nil {
		a.settingsWin.Close()
	}
}

func (a *App) addLog(level, msg string) {
	entry := logEntry{
		Time:  time.Now().Format("15:04:05"),
		Level: level,
		Text:  msg,
	}
	a.logs = append(a.logs, entry)
	if len(a.logs) > 300 {
		a.logs = a.logs[len(a.logs)-300:]
	}
}

func (a *App) queueToast(title, desc, kind string) {
	a.pendingToasts = append(a.pendingToasts, pendingToast{
		Title: title,
		Desc:  desc,
		Kind:  kind,
	})
}

func (a *App) saveConfig() {
	a.cfg.Normalize()
	a.applyHistoryOptions()
	if err := config.Save(a.cfg); err != nil {
		a.addLog("ERROR", fmt.Sprintf("保存配置失败: %v", err))
		a.queueToast("保存配置失败", err.Error(), "error")
	}
}

func (a *App) applyPowerPolicy() {
	if a.cfg.KeepRunning && a.releaseKeepRunning == nil {
		a.releaseKeepRunning = mygo.Power.KeepRunning("Kurumi keeping child session responsive")
		a.addLog("INFO", "已启用防后台节流（关闭 Windows EcoQoS 降频）")
	} else if !a.cfg.KeepRunning && a.releaseKeepRunning != nil {
		a.releaseKeepRunning()
		a.releaseKeepRunning = nil
		a.addLog("INFO", "已关闭防后台节流")
	}

	if a.cfg.KeepAwake && a.releaseKeepAwake == nil {
		a.releaseKeepAwake = mygo.Power.KeepAwake("Kurumi running background child session", false)
		a.addLog("INFO", "已启用挂机防休眠模式")
	} else if !a.cfg.KeepAwake && a.releaseKeepAwake != nil {
		a.releaseKeepAwake()
		a.releaseKeepAwake = nil
		a.addLog("INFO", "已关闭挂机防休眠模式")
	}
}

func applyThemePreference(mode config.ThemeMode) {
	switch mode {
	case config.ThemeDark:
		mygo.Theme.SetSource(mygo.ThemeDark)
	case config.ThemeLight:
		mygo.Theme.SetSource(mygo.ThemeLight)
	default:
		mygo.Theme.SetSource(mygo.ThemeSystem)
	}
}

func (a *App) showConsole() {
	if a.win == nil {
		return
	}
	a.win.Show()
	a.win.Focus()
}

func (a *App) toggleConsole() {
	if a.win == nil {
		return
	}
	if a.win.IsVisible() {
		a.win.Hide()
	} else {
		a.win.Show()
		a.win.Focus()
	}
}

func (a *App) refreshEnvAsync() {
	if a.logoffSID != 0 {
		return
	}
	epoch := a.sessionEpoch
	go func() {
		rep := childsession.CheckEnvironment()
		a.onMain(func() {
			if epoch != a.sessionEpoch {
				return
			}
			a.env = rep
			a.invalidate()
		})
	}()
}

func (a *App) fixRegistryNow() {
	if err := childsession.EnsureSuppressWhenMinimized(); err != nil {
		a.addLog("ERROR", err.Error())
		a.queueToast("写入注册表失败", err.Error(), "error")
		return
	}
	a.addLog("INFO", "已设置 RemoteDesktop_SuppressWhenMinimized = 2")
	a.queueToast("防最小化冻结已生效", "子会话最小化或隐藏后将继续渲染画面", "")
	a.refreshEnvAsync()
}

func (a *App) setRDPFrameLimit(enable bool) {
	if a.rdpFrameBusy {
		return
	}
	a.rdpFrameBusy = true
	a.invalidate()
	mode, want := "default", childsession.RDPFrameDefault
	if enable {
		mode, want = "60", childsession.RDPFrame60FPS
	}
	go func() {
		err := childsession.ApplyRDPFrameLimit(mode)
		limit, readErr := childsession.ReadRDPFrameLimit()
		if err == nil {
			err = readErr
			if err == nil && limit != want {
				err = errors.New("Windows RDP 帧率设置与预期不符")
			}
		}
		a.onMain(func() {
			a.rdpFrameBusy = false
			a.env.RDPFrameLimit = limit
			a.env.RDPFrameLimitErr = ""
			if readErr != nil {
				a.env.RDPFrameLimitErr = readErr.Error()
			}
			if err != nil {
				a.addLog("WARN", fmt.Sprintf("更改 RDP 帧率上限失败: %v", err))
				a.queueToast("未能更改 RDP 帧率上限", err.Error(), "error")
			} else {
				a.addLog("INFO", fmt.Sprintf("已写入 Windows RDP 帧率设置 (%s)，重启电脑后生效", mode))
				a.queueToast("RDP 帧率设置已保存", "请保存工作并重启电脑后验证", "")
			}
			a.invalidate()
		})
	}()
}

func (a *App) enableChildSessionsNow() {
	if a.busyOp {
		return
	}
	a.busyOp = true
	a.addLog("INFO", "正在尝试启用 Windows 子会话并配置防冻结注册表...")
	a.invalidate()

	go func() {
		err := childsession.EnsureChildSessionReady()
		if errors.Is(err, childsession.ErrElevationRequired) {
			a.onMain(func() {
				a.addLog("INFO", "当前非管理员权限，正在请求 UAC 提权以开启 Windows 子会话...")
				a.invalidate()
			})
			err = childsession.ElevateEnableChildSessions()
		}
		rep := childsession.CheckEnvironment()
		a.onMain(func() {
			a.busyOp = false
			a.env = rep
			if err != nil {
				a.addLog("ERROR", fmt.Sprintf("开启子会话失败: %v", err))
				a.queueToast("开启子会话失败", err.Error(), "error")
			} else if rep.ChildSessionsEnabled {
				a.addLog("INFO", "Windows 子会话功能已成功开启！")
				a.queueToast("环境已就绪", "Windows 子会话已成功开启，现在可以启动子会话", "")
			} else {
				a.addLog("WARN", "提权命令已执行，但子会话状态仍为未开启，请确认系统版本支持 RDS 子会话")
				a.queueToast("未能确认开启状态", "请检查 Windows 专业版/企业版远程桌面服务状态", "error")
			}
			a.invalidate()
		})
	}()
}

func (a *App) startChildSession() {
	if a.busyOp {
		return
	}
	if a.host.IsRunning() {
		a.host.Show()
		return
	}

	if !a.env.EditionSupported {
		a.queueToast("系统版本不支持", "Windows 子会话需要 Windows 10/11 专业版、企业版或 Server", "error")
		a.addLog("ERROR", fmt.Sprintf("当前系统版本 %s (%s) 不支持子会话", a.env.OSProductName, a.env.EditionID))
		return
	}

	if !a.env.ChildSessionsEnabled {
		a.queueToast("尚未开启系统子会话", "请先点击「一键开启子会话」授权启用", "error")
		a.addLog("WARN", "启动中止：WTSIsChildSessionsEnabled 返回未启用")
		return
	}

	if a.cfg.AutoFixRegistry && !a.env.SuppressMinimizedOK {
		_ = childsession.EnsureSuppressWhenMinimized()
	}

	a.busyOp = true
	opts := rdphost.Options{
		Title:              fmt.Sprintf("Kurumi 子会话 (%dx%d)", a.cfg.DesktopWidth, a.cfg.DesktopHeight),
		DesktopWidth:       a.cfg.DesktopWidth,
		DesktopHeight:      a.cfg.DesktopHeight,
		ColorDepth:         a.cfg.ColorDepth,
		SmartSizing:        a.cfg.SmartSizing,
		AudioMode:          a.cfg.AudioMode,
		EnableHardwareMode: a.cfg.EnableHardwareMode,
		RedirectClipboard:  a.cfg.RedirectClipboard,
		DisableWallpaper:   a.cfg.DisableWallpaper,
		AlwaysOnTop:        a.cfg.AlwaysOnTop,
		StartHidden:        a.cfg.StartHidden,
		HideMode:           a.cfg.HideMode,
		RDPRelativeMouse:   a.cfg.GameMouseEnabled && a.cfg.RDPRelativeMouse,
		MouseSensitivity:   a.cfg.MouseSensitivity,
		MouseLockShortcut:  a.cfg.MouseLockShortcut,
	}
	a.addLog("INFO", fmt.Sprintf("正在启动自绘子会话窗口（%dx%d，音频：%s）...", opts.DesktopWidth, opts.DesktopHeight, a.cfg.AudioLabel()))

	// Fit initial window size comfortably within the primary display work area.
	work := mygo.Screen.PrimaryDisplay().WorkArea
	winW := opts.DesktopWidth
	winH := opts.DesktopHeight + stageTitleBarHeight
	maxW := work.Width - 80
	maxH := work.Height - 80
	if maxW > 640 && winW > maxW {
		scale := float64(maxW) / float64(winW)
		winW = maxW
		winH = int(float64(opts.DesktopHeight)*scale) + stageTitleBarHeight
	}
	if maxH > 480 && winH > maxH {
		availH := maxH - stageTitleBarHeight
		scale := float64(availH) / float64(opts.DesktopHeight)
		winH = maxH
		winW = int(float64(opts.DesktopWidth) * scale)
	}

	a.stageClosing = false
	sw := mygo.NewWindow(mygo.WindowOptions{
		Title:             opts.Title,
		Width:             max(640, winW),
		Height:            max(420, winH),
		MinWidth:          640,
		MinHeight:         420,
		Hidden:            opts.StartHidden && opts.HideMode == config.HideModeStandard,
		AlwaysOnTop:       opts.AlwaysOnTop,
		TitleBarStyle:     mygo.TitleBarHidden,
		HideWindowButtons: true,
		Content:           ui.View(a.viewStageWindow),
	})
	sw.OnShow(func() {
		a.host.SyncEmbeddedBounds()
	})
	sw.OnReadyToShow(func() {
		a.host.SyncEmbeddedBounds()
	})
	sw.OnFocus(func() {
		a.host.SyncEmbeddedBounds()
	})
	sw.OnResize(func() {
		a.host.SyncEmbeddedBounds()
	})
	sw.OnMaximize(func() {
		a.host.SyncEmbeddedBounds()
		a.invalidate()
	})
	sw.OnUnmaximize(func() {
		a.host.SyncEmbeddedBounds()
		a.invalidate()
	})
	sw.OnBlur(func() {
		if a.hostSnap.MouseLocked {
			a.host.SetMouseLocked(false)
		}
	})
	sw.OnClose(func(e *mygo.CloseEvent) {
		if !a.stageClosing && !a.quitting.Load() && a.host.IsRunning() {
			e.PreventDefault()
			a.host.Hide()
			a.addLog("INFO", "子会话窗口已转入后台继续运行")
			a.queueToast("子会话已转入后台保活", fmt.Sprintf("按老板键 [%s] 随时呼出", a.cfg.BossKeyShortcut), "")
			a.invalidate()
		}
	})
	sw.OnClosed(func() {
		if a.stageWin == sw {
			a.stageWin = nil
			if a.host.IsRunning() {
				a.host.DetachEmbedded()
			}
			a.finishLeanStartup()
		}
		a.invalidate()
	})
	a.stageWin = sw

	hwnd := sw.NativeHandle()
	a.beginLeanStartup()
	err := a.host.AttachToParent(hwnd, stageTitleBarHeight, opts)
	a.busyOp = false
	if err != nil {
		a.finishLeanStartup()
		a.addLog("ERROR", fmt.Sprintf("启动子会话失败: %v", err))
		a.queueToast("启动子会话失败", err.Error(), "error")
		a.closeStageWindow()
	} else {
		a.queueToast("子会话已启动", "", "")
		a.refreshEnvAsync()
	}
	a.invalidate()
}

func (a *App) stopChildSession(forceLogoff bool) {
	if a.busyOp {
		return
	}
	logoff := forceLogoff || a.cfg.LogoffOnDisconnect
	childSID := a.env.ChildSessionID
	a.busyOp = true
	a.sessionEpoch++
	if logoff && childSID > 0 {
		a.logoffSID = childSID
		a.logoffStarted = time.Now()
	}

	// Detach embedded ActiveX on the UI thread first, then close the MyGo stage window cleanly.
	if a.host.IsRunning() {
		a.host.DetachEmbedded()
	}
	a.finishLeanStartup()
	a.closeStageWindow()
	a.invalidate()

	go func() {
		if a.host.IsRunning() {
			a.host.Stop()
		}
		var logoffErr error
		if logoff && childSID > 0 {
			logoffErr = childsession.LogoffSession(childSID)
			if logoffErr == nil {
				logoffErr = waitSessionRelease(childSID, a.stopBg, childsession.ChildSessionExists)
			}
		}
		rep := childsession.CheckEnvironment()
		a.onMain(func() {
			a.busyOp = false
			a.logoffSID = 0
			a.env = rep
			if logoffErr != nil {
				a.addLog("WARN", fmt.Sprintf("注销子会话 #%d 失败: %v", childSID, logoffErr))
				a.queueToast("已断开窗口，但注销会话失败", logoffErr.Error(), "error")
			} else if logoff && childSID > 0 {
				a.procs = nil
				a.procTotalMemBytes = 0
				a.selectedProcIdx = -1
				a.addLog("INFO", fmt.Sprintf("已断开并注销子会话 #%d，所有子会话进程已清理", childSID))
				a.queueToast("子会话已彻底注销", fmt.Sprintf("会话 #%d 已关闭并释放资源", childSID), "")
			} else {
				a.addLog("INFO", "已断开子会话连接")
				a.queueToast("已断开子会话", "", "")
			}
			a.refreshProcessesAsync()
			a.invalidate()
		})
	}()
}

// WTSLogoffSession returns when the request is accepted, not when cleanup ends.
func waitSessionRelease(sid uint32, stop <-chan struct{}, exists func(uint32) (bool, error)) error {
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	timeout := time.NewTimer(15 * time.Second)
	defer timeout.Stop()
	for {
		present, err := exists(sid)
		if err == nil && !present {
			return nil
		}
		select {
		case <-stop:
			return fmt.Errorf("程序正在退出")
		case <-timeout.C:
			// Keep the start guard while Windows is still cleaning up.
			ticker.Reset(2 * time.Second)
		case <-ticker.C:
		}
	}
}

func (a *App) toggleChildWindow() {
	if !a.host.IsRunning() {
		a.queueToast("子会话尚未启动", "请先启动子会话窗口", "")
		a.invalidate()
		return
	}
	visible := a.host.ToggleVisibility()
	if visible {
		a.addLog("INFO", "已呼出子会话窗口")
	} else {
		a.addLog("INFO", "已将子会话窗口转入后台保活隐身")
	}
	a.invalidate()
}

func (a *App) toggleMouseLock() {
	if !a.cfg.GameMouseEnabled {
		a.queueToast("3D 相对视角未启用", "请在游戏鼠标设置中开启", "")
		a.invalidate()
		return
	}
	if !a.host.IsRunning() {
		a.queueToast("子会话尚未启动", "", "")
		a.invalidate()
		return
	}
	a.host.SetMouseConfig(a.cfg.MouseSensitivity, a.cfg.MouseLockShortcut)
	a.host.ToggleMouseLock()
	a.invalidate()
}

func (a *App) setAutoStartInputAgent(enable bool) {
	if err := inputbridge.SetAutoStartEnabled(enable); err != nil {
		a.addLog("ERROR", fmt.Sprintf("更新子会话输入代理自启失败: %v", err))
		a.queueToast("设置失败", err.Error(), "error")
		a.cfg.AutoStartInputAgent = inputbridge.IsAutoStartEnabled()
		return
	}
	a.cfg.AutoStartInputAgent = enable
	a.saveConfig()
	if enable {
		a.addLog("INFO", "已启用随子会话自动启动 3D 输入代理")
	} else {
		a.addLog("INFO", "已关闭随子会话自动启动 3D 输入代理")
	}
	a.invalidate()
}

func (a *App) activeMonitorSessionID() (uint32, bool) {
	if a.env.HasActiveChildSession && a.env.ChildSessionID > 0 {
		return a.env.ChildSessionID, true
	}
	if a.procInspectHost && a.env.CurrentSessionID > 0 {
		return a.env.CurrentSessionID, false
	}
	return 0, false
}

func (a *App) refreshProcessesAsync() {
	if a.procLoading || a.logoffSID != 0 {
		return
	}
	sid, _ := a.activeMonitorSessionID()
	if sid == 0 {
		a.procs = nil
		a.procTotalMemBytes = 0
		a.procErr = ""
		a.selectedProcIdx = -1
		return
	}
	a.procLoading = true
	epoch := a.sessionEpoch
	go func(targetSID uint32) {
		list, err := childsession.ListSessionProcesses(targetSID)
		var total uint64
		for _, p := range list {
			total += p.MemoryBytes
		}
		a.onMain(func() {
			a.procLoading = false
			if epoch != a.sessionEpoch {
				a.refreshProcessesAsync()
				return
			}
			if err != nil {
				a.procErr = err.Error()
			} else {
				a.procErr = ""
				a.procs = list
				a.procTotalMemBytes = total
				a.procLastRefresh = time.Now()
			}
			a.invalidate()
		})
	}(sid)
}

func (a *App) filteredProcesses() []childsession.ProcessInfo {
	q := strings.TrimSpace(strings.ToLower(a.procQuery))
	out := make([]childsession.ProcessInfo, 0, len(a.procs))
	for _, p := range a.procs {
		if q != "" {
			pidStr := fmt.Sprintf("%d", p.PID)
			if !strings.Contains(strings.ToLower(p.Name), q) &&
				!strings.Contains(pidStr, q) &&
				!strings.Contains(strings.ToLower(p.ExePath), q) {
				continue
			}
		}
		out = append(out, p)
	}
	slices.SortStableFunc(out, func(x, y childsession.ProcessInfo) int {
		var d int
		switch a.procSort.Column {
		case "进程名":
			d = strings.Compare(strings.ToLower(x.Name), strings.ToLower(y.Name))
		case "PID":
			d = int(x.PID) - int(y.PID)
		case "线程":
			d = int(x.ThreadCount) - int(y.ThreadCount)
		default: // "内存"
			switch {
			case x.MemoryBytes < y.MemoryBytes:
				d = -1
			case x.MemoryBytes > y.MemoryBytes:
				d = 1
			default:
				d = strings.Compare(strings.ToLower(x.Name), strings.ToLower(y.Name))
			}
		}
		if a.procSort.Descending {
			d = -d
		}
		return d
	})
	return out
}

func (a *App) killProcess(p childsession.ProcessInfo, tree bool) {
	sid, _ := a.activeMonitorSessionID()
	go func() {
		var err error
		killed := 1
		if tree && sid > 0 {
			killed, err = childsession.TerminateProcessTree(sid, p.PID)
		} else {
			err = childsession.TerminateProcess(p.PID)
		}
		a.onMain(func() {
			if err != nil {
				a.addLog("ERROR", fmt.Sprintf("结束进程 %s (PID %d) 失败: %v", p.Name, p.PID, err))
				a.queueToast("结束进程失败", err.Error(), "error")
			} else if tree {
				a.addLog("INFO", fmt.Sprintf("已结束进程树 %s (PID %d，共 %d 个进程)", p.Name, p.PID, killed))
				a.queueToast("进程树已结束", fmt.Sprintf("已终止 %s 及其子进程（共 %d 个）", p.Name, killed), "")
			} else {
				a.addLog("INFO", fmt.Sprintf("已结束进程 %s (PID %d)", p.Name, p.PID))
				a.queueToast("进程已结束", fmt.Sprintf("%s (PID %d) 已终止", p.Name, p.PID), "")
			}
			a.refreshProcessesAsync()
			a.invalidate()
		})
	}()
}

func (a *App) openConfigDir() {
	if a.configPath == "" {
		return
	}
	_ = mygo.Shell.OpenPath(filepath.Dir(a.configPath))
}

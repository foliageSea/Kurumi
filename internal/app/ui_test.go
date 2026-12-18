//go:build windows

package app

import (
	"errors"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"kurumi/internal/childsession"
	"kurumi/internal/config"
	"kurumi/internal/rdphost"
)

func newMockApp() *App {
	cfg := config.Default()
	return &App{
		cfg:              cfg,
		configPath:       `C:\Users\Demo\AppData\Roaming\Kurumi\config.json`,
		page:             pageDashboard,
		settingsTab:      settingsTabSession,
		selectedProcIdx:  -1,
		procSort:         ui.SortOrder{Column: "内存", Descending: true},
		bossKeyDraft:     cfg.BossKeyShortcut,
		consoleKeyDraft:  cfg.ShowConsoleShortcut,
		mouseKeyDraft:    cfg.MouseLockShortcut,
		mcpPortDraft:     "18960",
		bossKeyStatus:    "已激活 (CmdOrCtrl+Shift+H)",
		consoleKeyStatus: "已激活 (CmdOrCtrl+Shift+S)",
		mouseKeyStatus:   "已激活 (Alt+G)",
		agentConnected:   true,
		ctrlConnected:    true,
		host:             rdphost.New(rdphost.Callbacks{}),
		env: childsession.EnvReport{
			OSProductName:         "Windows 11 Pro",
			EditionID:             "Professional",
			BuildNumber:           "22631",
			EditionSupported:      true,
			ChildSessionsEnabled:  true,
			SuppressMinimizedOK:   true,
			MstscaxPresent:        true,
			AtlPresent:            true,
			CurrentSessionID:      1,
			ChildSessionID:        2,
			HasActiveChildSession: true,
			ChildSessionState:     childsession.StateActive,
		},
		procs: []childsession.ProcessInfo{
			{
				PID:         4242,
				SessionID:   2,
				Name:        "game_client.exe",
				ExePath:     `D:\Games\Demo\game_client.exe`,
				MemoryBytes: 512 * 1024 * 1024,
				ThreadCount: 24,
				StartTime:   time.Now().Add(-15 * time.Minute),
			},
			{
				PID:         5151,
				SessionID:   2,
				Name:        "auto_script.exe",
				ExePath:     `D:\Scripts\auto_script.exe`,
				MemoryBytes: 42 * 1024 * 1024,
				ThreadCount: 6,
				StartTime:   time.Now().Add(-5 * time.Minute),
			},
		},
		procTotalMemBytes: (512 + 42) * 1024 * 1024,
		logs: []logEntry{
			{Time: "14:00:00", Level: "INFO", Text: "Kurumi 已启动"},
			{Time: "14:00:02", Level: "INFO", Text: "Windows 子会话连接成功"},
		},
	}
}

func TestLogoffPendingDashboard(t *testing.T) {
	a := newMockApp()
	a.busyOp = true
	a.logoffSID = 2
	a.logoffStarted = time.Now()
	tt := ui.NewTester(a.view, mainWindowWidth, mainWindowHeight)
	for _, text := range []string{"正在注销子会话 #2", "注销中 #2", "正在释放会话 #2…", "注销中…"} {
		if !tt.HasText(text) {
			t.Fatalf("missing %q: %v", text, tt.Texts())
		}
	}
	for _, text := range []string{"启动子会话", "注销子会话", "检测到残留会话 #2"} {
		if _, ok := tt.Find(text); ok {
			t.Errorf("unexpected control or label: %q", text)
		}
	}
}

func TestWaitSessionRelease(t *testing.T) {
	calls := 0
	err := waitSessionRelease(21, nil, func(id uint32) (bool, error) {
		if id != 21 {
			t.Fatalf("unexpected session %d", id)
		}
		calls++
		switch calls {
		case 1:
			return true, nil
		case 2:
			return false, errors.New("query failed")
		default:
			return false, nil
		}
	})
	if err != nil || calls != 3 {
		t.Fatalf("expected confirmed release after retry, calls=%d err=%v", calls, err)
	}
	stop := make(chan struct{})
	close(stop)
	if waitSessionRelease(21, stop, func(uint32) (bool, error) { return true, nil }) == nil {
		t.Fatal("shutdown must not report successful logoff")
	}
}

func TestMainWindowPagesAndTitleBar(t *testing.T) {
	a := newMockApp()
	a.cfg.DesktopWidth, a.cfg.DesktopHeight = 1920, 1080
	a.hostSnap.State = rdphost.StateConnected
	a.hostSnap.Visible = true
	a.hostSnap.MouseLocked = true
	tt := ui.NewTester(a.view, mainWindowWidth, mainWindowHeight)

	if !tt.HasText("Kurumi") || !tt.HasText("快速配置") || !tt.HasText("运行环境") {
		t.Fatalf("dashboard missing expected elements; texts=%v", tt.Texts())
	}
	if _, ok := tt.Find("最大化"); ok {
		t.Fatalf("main window titlebar should not render maximize button")
	}
	if r, ok := tt.Find("1920 × 1080"); !ok || r.W < 60 {
		t.Fatalf("resolution telemetry chip squeezed: ok=%v rect=%+v", ok, r)
	}

	// Switch to Process page via top segmented nav.
	if err := tt.Click("进程"); err != nil {
		t.Fatalf("click process tab failed: %v", err)
	}
	if a.page != pageProcesses {
		t.Fatalf("expected page %q, got %q", pageProcesses, a.page)
	}
	if !tt.HasText("game_client.exe") || !tt.HasText("auto_script.exe") {
		t.Fatalf("process table did not render mocked processes")
	}

	// Switch to Logs page via top segmented nav.
	if err := tt.Click("日志"); err != nil {
		t.Fatalf("click logs tab failed: %v", err)
	}
	if a.page != pageLogs || !tt.HasText("Windows 子会话连接成功") {
		t.Fatalf("logs page did not render expected entries")
	}

	// Verify dark theme renders cleanly.
	tt.SetDark(true)
	tt.Frame()
}

func TestSettingsSubWindowAllTabs(t *testing.T) {
	a := newMockApp()
	tt := ui.NewTester(a.viewSettingsWindow, 640, 520)

	if !tt.HasText("偏好设置") || !tt.HasText("虚拟桌面分辨率") {
		t.Fatalf("settings session tab missing expected content; texts=%v", tt.Texts())
	}
	if !tt.HasText("RDP 帧率上限设为 60 FPS") {
		t.Fatalf("session tab missing the RDP frame limit setting; texts=%v", tt.Texts())
	}

	if err := tt.Click("游戏鼠标"); err != nil {
		t.Fatalf("click mouse tab failed: %v", err)
	}
	if a.settingsTab != settingsTabMouse || !tt.HasText("鼠标灵敏度") || !tt.HasText("子会话输入代理") {
		t.Fatalf("mouse tab did not render expected content; texts=%v", tt.Texts())
	}
	tt.SetSize(560, 440)
	if r, ok := tt.Find("CmdOrCtrl+Alt+G"); !ok || r.X+r.W > 540 {
		t.Fatalf("mouse preset chip overflowed settings window: ok=%v rect=%+v", ok, r)
	}
	tt.SetSize(640, 520)

	if err := tt.Click("后台保活"); err != nil {
		t.Fatalf("click keepalive tab failed: %v", err)
	}
	if a.settingsTab != settingsTabKeepAlive || !tt.HasText("子会话隐藏模式") {
		t.Fatalf("keepalive tab did not render expected content")
	}

	if err := tt.Click("快捷键与托盘"); err != nil {
		t.Fatalf("click hotkeys tab failed: %v", err)
	}
	if a.settingsTab != settingsTabHotkeys || !tt.HasText("老板键") {
		t.Fatalf("hotkeys tab did not render expected content")
	}
	// Verify preset chips do not overflow even at minimum window width (560).
	tt.SetSize(560, 440)
	if r, ok := tt.Find("CmdOrCtrl+Alt+B"); !ok || r.X+r.W > 540 {
		t.Fatalf("preset chip overflowed settings window at min width: ok=%v rect=%+v", ok, r)
	}
	tt.SetSize(640, 520)

	if err := tt.Click("AI MCP"); err != nil {
		t.Fatalf("click mcp tab failed: %v", err)
	}
	if a.settingsTab != settingsTabMCP || !tt.HasText("启用本地 AI MCP 服务") || !tt.HasText("复制 stdio 配置") {
		t.Fatalf("mcp tab did not render expected content; texts=%v", tt.Texts())
	}

	if err := tt.Click("外观与数据"); err != nil {
		t.Fatalf("click appearance tab failed: %v", err)
	}
	if a.settingsTab != settingsTabAppearance || !tt.HasText("界面主题") {
		t.Fatalf("appearance tab did not render expected content")
	}

	if err := tt.Click("关于"); err != nil {
		t.Fatalf("click about tab failed: %v", err)
	}
	if a.settingsTab != settingsTabAbout || !tt.HasText(appVersionLabel()) || !tt.HasText(appCopyright) || !tt.HasText(appRepoURL) {
		t.Fatalf("about tab did not render expected project/version info; texts=%v", tt.Texts())
	}

	tt.SetDark(true)
	tt.Frame()
}

func TestStageEmbeddedWindowTitleBar(t *testing.T) {
	a := newMockApp()
	a.hostSnap.State = rdphost.StateConnected
	a.hostSnap.Visible = true
	a.hostSnap.MouseLocked = true
	a.mcpActivity.Running = true

	tt := ui.NewTester(a.viewStageWindow, 1280, 760)
	if !tt.HasText("Kurumi 子会话") || !tt.HasText("3D 视角") || !tt.HasText("AI MCP") || !tt.HasText("3D 锁定 · Alt+G 释放") {
		t.Fatalf("stage window titlebar missing expected elements; texts=%v", tt.Texts())
	}

	tt.SetDark(true)
	tt.Frame()
	a.hostSnap.ScalePct = 44
	a.mcpActivity.Paused = true
	for _, width := range []int{710, 640, 760, 820, 920, 1280} {
		tt.SetSize(width, 420)
		tt.Frame()
		var right float32
		for _, label := range []string{"最小化", "最大化", "转入后台"} {
			r, ok := tt.Find(label)
			if !ok || r.W < 42 || r.X < right || r.X+r.W > float32(width) {
				t.Fatalf("width %d: %s missing, clipped or overlapping: %+v", width, label, r)
			}
			right = r.X + r.W
		}
	}
}

func TestIgnoreMainCaptionClickAfterSettingsClose(t *testing.T) {
	a := newMockApp()
	now := time.Now()
	if a.ignoreMainCaptionClick(now) {
		t.Fatal("should not ignore caption click before settings was closed")
	}

	a.settingsClosedAt = now
	if !a.ignoreMainCaptionClick(now) {
		t.Fatal("should ignore caption click immediately after settings close")
	}
	if !a.ignoreMainCaptionClick(now.Add(settingsCloseCaptionGuard - time.Millisecond)) {
		t.Fatal("should ignore caption click within guard window")
	}
	if a.ignoreMainCaptionClick(now.Add(settingsCloseCaptionGuard)) {
		t.Fatal("should allow caption click once guard window expires")
	}
}

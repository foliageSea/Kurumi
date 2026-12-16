//go:build windows

package app

import (
	"fmt"

	"github.com/egoist/mygo/ui"

	"kurumi/internal/rdphost"
)

const stageTitleBarHeight = 40

func (a *App) viewStageWindow(c *ui.Context) {
	t, p := a.applyTheme(c)
	width, _ := c.Size()

	ui.Column(c).Fill().Background(ui.Hex("#0B0D14")).Children(func() {
		// 1. Custom 40px Stage Title Bar.
		ui.Row(c).FillWidth().Height(stageTitleBarHeight).Background(p.chrome).AlignItems(ui.Center).Children(func() {
			// Give the draggable status area only the space left after the controls.
			ui.Row(c).Width(0).Grow(1).Clip().Padding(0, 10, 0, 12).FillHeight().AlignItems(ui.Center).Gap(8).DragWindow().Children(func() {
				ui.Image(c, brandIcon).Size(22, 22)
				dotColor := t.Warning
				switch a.hostSnap.State {
				case rdphost.StateConnected:
					dotColor = t.Success
				case rdphost.StateError:
					dotColor = t.Danger
				}
				ui.Box(c).Size(8, 8).Radius(4).Background(dotColor)
				ui.Text(c, "Kurumi 子会话").FontSize(12).Bold().SingleLine()

				if width >= 920 && a.env.HasActiveChildSession {
					telemetryChip(c, p, t, fmt.Sprintf("Session #%d", a.env.ChildSessionID))
				}
				if width >= 820 {
					resLabel := fmt.Sprintf("%d × %d", a.cfg.DesktopWidth, a.cfg.DesktopHeight)
					if a.hostSnap.ScalePct > 0 && a.hostSnap.ScalePct != 100 {
						resLabel = fmt.Sprintf("%s · %d%%", resLabel, a.hostSnap.ScalePct)
					}
					telemetryChip(c, p, t, resLabel)
				}

				if a.hostSnap.MouseLocked {
					shortcut := a.cfg.MouseLockShortcut
					if shortcut == "" {
						shortcut = "Alt+G"
					}
					ui.Badge(c, fmt.Sprintf("3D 锁定 · %s 释放", shortcut)).
						Background(t.Accent.Alpha(0.18)).TextColor(t.Accent)
				} else if a.agentConnected {
					ui.Badge(c, "3D 代理在线").Background(t.Success.Alpha(0.15)).TextColor(t.Success)
				}
			})

			// Right quick stage controls + native-feel window caption buttons.
			ui.Row(c).Shrink(0).FillHeight().AlignItems(ui.Center).Gap(2).Children(func() {
				if a.mcpActivity.Running {
					aiLabel := "AI MCP"
					aiIcon := iconBot
					aiActive := a.mcpActivity.ActiveTool != ""
					if a.mcpActivity.Paused {
						aiLabel = "AI 已暂停"
						aiIcon = iconPause
						aiActive = true
					}
					a.viewStageToolBtn(c, "stg-mcp-pause", aiIcon, aiLabel, aiActive, t, p, func() {
						a.toggleMCPPause()
					})
				}

				if a.cfg.GameMouseEnabled {
					a.viewStageToolBtn(c, "stg-mouse", iconMouse, "3D 视角", a.hostSnap.MouseLocked, t, p, func() {
						a.toggleMouseLock()
					})
				}

				a.viewStageToolBtn(c, "stg-pin", iconPin, "置顶", a.cfg.AlwaysOnTop, t, p, func() {
					a.cfg.AlwaysOnTop = !a.cfg.AlwaysOnTop
					a.host.SetAlwaysOnTop(a.cfg.AlwaysOnTop)
					a.saveConfig()
					a.invalidate()
				})

				a.viewStageToolBtn(c, "stg-hide", iconEyeOff, "后台", false, t, p, func() {
					a.host.Hide()
					a.addLog("INFO", "子会话窗口已转入后台保活")
					a.invalidate()
				})

				ui.Box(c).Width(1).Height(16).Margin(0, 4, 0, 4).Background(p.border)

				a.viewCaptionButton(c, "stg-min", "最小化", iconWinMin, false, false, p, func() {
					if a.stageWin != nil {
						a.stageWin.Minimize()
					}
				})

				maxIcon := iconWinMax
				maxLabel := "最大化"
				if a.stageWin != nil && a.stageWin.IsMaximized() {
					maxIcon = iconWinRestore
					maxLabel = "还原"
				}
				a.viewCaptionButton(c, "stg-max", maxLabel, maxIcon, true, false, p, func() {
					if a.stageWin != nil {
						if a.stageWin.IsMaximized() {
							a.stageWin.Unmaximize()
						} else {
							a.stageWin.Maximize()
						}
					}
				})

				a.viewCaptionButton(c, "stg-close", "转入后台", iconWinClose, false, true, p, func() {
					if a.stageWin != nil {
						a.stageWin.Close()
					}
				})
			})
		})

		ui.Box(c).FillWidth().Height(1).Background(p.border)

		// 2. Viewport placeholder beneath custom title bar (covered by embedded RDP child HWND).
		ui.Column(c).Grow(1).FillWidth().Center().Gap(8).Children(func() {
			statusText := "正在连接子会话..."
			if a.hostSnap.State == rdphost.StateError && a.hostSnap.LastError != "" {
				statusText = a.hostSnap.LastError
			} else if a.hostSnap.State == rdphost.StateConnected {
				statusText = "子会话运行中"
			}
			ui.Icon(c, iconMonitor).FontSize(28).TextColor(t.TextMuted)
			ui.Text(c, statusText).FontSize(13).TextColor(t.TextMuted)
		})
	})
}

func (a *App) viewStageToolBtn(c *ui.Context, key string, ic *ui.SVG, label string, active bool, t *ui.Theme, p palette, onClick func()) {
	width, _ := c.Size()
	btn := ui.ButtonBase(c.Key(key)).
		Padding(5, 8).Radius(6).
		AlignItems(ui.Center).Gap(5).Cursor(ui.CursorPointer)
	showLabel := width >= 760
	if !showLabel {
		btn.Label(label).Tooltip(label)
	}
	if active {
		btn.Background(t.Accent.Alpha(0.16)).TextColor(t.Accent)
	} else {
		btn.TextColor(t.TextMuted)
		if btn.Hovered() {
			btn.Background(p.pillBg).TextColor(t.Text)
		}
	}
	if btn.Children(func() {
		ui.Icon(c, ic).FontSize(12)
		if showLabel {
			ui.Text(c, label).FontSize(11).SingleLine()
		}
	}).Clicked() {
		onClick()
	}
}

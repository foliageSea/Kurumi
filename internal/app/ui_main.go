//go:build windows

package app

import (
	"fmt"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"kurumi/internal/childsession"
	"kurumi/internal/rdphost"
	"kurumi/resources"
)

var brandIcon = func() *ui.Bitmap {
	icon, err := ui.DecodeBitmap(resources.SmallIconPNG)
	if err != nil {
		panic(err)
	}
	return icon
}()

// Kurumi brand colors.
var (
	brandCrimson  = ui.Hex("#D11B41")
	brandFlare    = ui.Hex("#FF4967")
	brandMidnight = ui.Hex("#100E12")
	brandIvory    = ui.Hex("#F8F3ED")
	brandGold     = ui.Hex("#E6BC70")
)

type palette struct {
	accentInk ui.Color // Text on tinted backgrounds, not on solid primary buttons.
	info      ui.Color // Semantic info color, distinct from crimson brand accent.
	gold      ui.Color
	canvas    ui.Color
	chrome    ui.Color
	card      ui.Color
	cardHover ui.Color
	cardInset ui.Color
	border    ui.Color
	pillBg    ui.Color
	closeRed  ui.Color
}

func makePalette(t *ui.Theme) palette {
	if t.Dark {
		return palette{
			canvas:    brandMidnight,
			accentInk: ui.Hex("#FF879B"),
			info:      ui.Hex("#60A5FA"),
			gold:      brandGold,
			chrome:    ui.Hex("#19161B"),
			card:      ui.Hex("#201C22"),
			cardHover: ui.Hex("#2B242B"),
			cardInset: ui.Hex("#19161B"),
			border:    ui.Hex("#3B333C"),
			pillBg:    ui.Hex("#30282F"),
			closeRed:  ui.Hex("#E81123"),
		}
	}
	return palette{
		canvas:    ui.Hex("#F7F4F3"),
		accentInk: ui.Hex("#A00F2F"),
		info:      ui.Hex("#2563EB"),
		gold:      ui.Hex("#805719"),
		chrome:    ui.Hex("#FFFFFF"),
		card:      ui.Hex("#FFFFFF"),
		cardHover: ui.Hex("#FCF9F7"),
		cardInset: ui.Hex("#F4EFED"),
		border:    ui.Hex("#E9DFDD"),
		pillBg:    ui.Hex("#F3ECEA"),
		closeRed:  ui.Hex("#E81123"),
	}
}

func (a *App) applyTheme(c *ui.Context) (*ui.Theme, palette) {
	base := c.Theme()
	accent := brandCrimson
	if base.Dark {
		accent = brandFlare
	}
	t := *base.WithAccent(accent)
	if t.Dark {
		t.Text = brandIvory
		t.AccentText = brandMidnight
		t.AccentPressed = ui.Hex("#F23B5C")
	} else {
		t.Text = brandMidnight
		t.AccentText = ui.Hex("#FFFFFF")
	}
	t.Radius = 9
	t.InactiveAccent = t.Accent
	p := makePalette(&t)
	t.Background = p.canvas
	t.Border = p.border
	c.SetTheme(&t)
	return &t, p
}

func (a *App) view(c *ui.Context) {
	t, p := a.applyTheme(c)

	// Flush pending toasts queued by background callbacks.
	if len(a.pendingToasts) > 0 {
		for _, pt := range a.pendingToasts {
			c.AddToast(ui.Toast{
				Title:       pt.Title,
				Description: pt.Desc,
				Type:        pt.Kind,
			})
		}
		a.pendingToasts = a.pendingToasts[:0]
	}

	// Window shortcuts.
	if c.Shortcut(ui.Cmd, ui.KeyR) {
		a.refreshEnvAsync()
		a.refreshProcessesAsync()
	}
	if c.Shortcut(ui.Cmd, ui.KeyComma) {
		a.openSettings("")
	}

	ui.Column(c).Fill().Background(p.canvas).Children(func() {
		// 1. Custom product title bar.
		a.viewMainTitleBar(c, t, p)
		ui.Box(c).FillWidth().Height(1).Background(p.border)

		// 2. Main workspace content.
		ui.Column(c).Grow(1).FillWidth().Children(func() {
			switch a.page {
			case pageDashboard:
				a.viewDashboard(c, t, p)
			case pageProcesses:
				a.viewProcesses(c, t, p)
			case pageActivity:
				a.viewActivity(c, t, p)
			case pageLogs:
				a.viewLogs(c, t, p)
			default:
				a.viewDashboard(c, t, p)
			}
		})

		// 3. Compact status footer bar.
		ui.Box(c).FillWidth().Height(1).Background(p.border)
		a.viewStatusBar(c, t, p)
	})
}

func (a *App) viewMainTitleBar(c *ui.Context, t *ui.Theme, p palette) {
	ui.Row(c).FillWidth().Height(46).Background(p.chrome).AlignItems(ui.Center).Children(func() {
		// Left draggable brand + live status pill.
		ui.Row(c).Padding(0, 12, 0, 14).FillHeight().AlignItems(ui.Center).Gap(10).DragWindow().Children(func() {
			ui.Image(c, brandIcon).Size(24, 24)
			ui.Text(c, "Kurumi").FontSize(14).Bold().SingleLine()
			a.viewTitleStatusDot(c, t, p)
		})

		// Flexible drag spacer left of nav.
		ui.Box(c).Grow(1).FillHeight().DragWindow()

		// Centered segmented navigation bar.
		ui.Row(c).Padding(3).Radius(10).Background(p.pillBg).Border(1, p.border).Gap(2).AlignItems(ui.Center).Children(func() {
			a.viewNavTab(c, t, p, pageDashboard, iconMonitor, "控制台", 0)
			a.viewNavTab(c, t, p, pageProcesses, iconCPU, "进程", len(a.procs))
			a.viewNavTab(c, t, p, pageActivity, iconBot, "操作记录", 0)
			a.viewNavTab(c, t, p, pageLogs, iconTerminal, "日志", len(a.logs))
		})

		// Flexible drag spacer right of nav.
		ui.Box(c).Grow(1).FillHeight().DragWindow()

		// Right controls: Settings sub-window trigger + window chrome buttons.
		ui.Row(c).FillHeight().AlignItems(ui.Center).Children(func() {
			settingsBtn := ui.ButtonBase(c.Key("tb-settings")).
				Padding(6, 10).Margin(0, 6, 0, 0).Radius(7).
				AlignItems(ui.Center).Gap(6).Cursor(ui.CursorPointer)
			if a.settingsWin != nil {
				settingsBtn.Background(t.Accent.Alpha(0.16)).TextColor(p.accentInk)
			} else if settingsBtn.Hovered() {
				settingsBtn.Background(p.pillBg)
			}
			if settingsBtn.Children(func() {
				ui.Icon(c, iconSettings).FontSize(14)
				ui.Text(c, "设置").FontSize(12).SingleLine()
			}).Clicked() {
				a.openSettings("")
			}

			ui.Box(c).Width(1).Height(18).Margin(0, 4, 0, 2).Background(p.border)

			// Native-feel Windows caption buttons.
			a.viewCaptionButton(c, "tb-min", "最小化", iconWinMin, false, false, p, func() {
				if a.ignoreMainCaptionClick(time.Now()) {
					return
				}
				if a.win != nil {
					a.win.Minimize()
				}
			})

			a.viewCaptionButton(c, "tb-close", "关闭", iconWinClose, false, true, p, func() {
				if a.ignoreMainCaptionClick(time.Now()) {
					return
				}
				if a.win != nil {
					a.win.Close()
				}
			})
		})
	})
}

func (a *App) viewNavTab(c *ui.Context, t *ui.Theme, p palette, id string, ic *ui.SVG, label string, count int) {
	active := a.page == id
	btn := ui.ButtonBase(c.Key("nav-"+id)).
		Padding(5, 12).Radius(7).
		AlignItems(ui.Center).Gap(6).Cursor(ui.CursorPointer)

	if active {
		btn.Background(p.card).TextColor(t.Text).
			Shadow(0, 1, 2, 0, ui.RGBA(0, 0, 0, 0.08))
	} else {
		btn.TextColor(t.TextMuted)
		if btn.Hovered() {
			btn.Background(t.Text.Alpha(0.05)).TextColor(t.Text)
		}
	}

	if btn.Children(func() {
		icEl := ui.Icon(c, ic).FontSize(13)
		if active {
			icEl.TextColor(t.Accent)
		}
		txt := ui.Text(c, label).FontSize(12).SingleLine()
		if active {
			txt.Bold()
		}
		if count > 0 {
			bg := t.Text.Alpha(0.08)
			fg := t.TextMuted
			if active {
				bg = t.Accent.Alpha(0.16)
				fg = p.accentInk
			}
			ui.Box(c).Padding(1, 5).Radius(99).Background(bg).Children(func() {
				ui.Textf(c, "%d", count).FontSize(10).Bold().TextColor(fg).SingleLine()
			})
		}
	}).Clicked() {
		a.page = id
		if id != pageActivity {
			a.timeline.next = time.Time{}
			a.timeline.bitmap = nil
			a.timeline.frameID = 0
		}
		if id == pageProcesses {
			a.refreshProcessesAsync()
		}
	}
}

func (a *App) viewCaptionButton(c *ui.Context, key, label string, ic *ui.SVG, isMax, isClose bool, p palette, onClick func()) {
	btn := ui.ButtonBase(c.Key(key)).
		Width(42).FillHeight().Center().
		Label(label).Cursor(ui.CursorPointer)
	if isMax {
		btn.MaximizeButton()
	}
	if btn.Hovered() {
		if isClose {
			btn.Background(p.closeRed).TextColor(ui.Hex("#FFFFFF"))
		} else {
			btn.Background(p.pillBg)
		}
	}
	if btn.Children(func() {
		ui.Icon(c, ic).FontSize(13)
	}).Clicked() {
		onClick()
	}
}

func (a *App) viewTitleStatusDot(c *ui.Context, t *ui.Theme, p palette) {
	dotColor := t.TextMuted
	label := "待机"
	bg := p.pillBg

	switch a.hostSnap.State {
	case rdphost.StateConnected:
		if a.hostSnap.Visible {
			dotColor = t.Success
			label = "运行中"
			bg = t.Success.Alpha(0.14)
		} else {
			dotColor = p.accentInk
			label = "后台保活"
			bg = t.Accent.Alpha(0.16)
		}
	case rdphost.StateStarting, rdphost.StateConnecting:
		dotColor = t.Warning
		label = "连接中"
		bg = t.Warning.Alpha(0.16)
	case rdphost.StateError:
		dotColor = t.Danger
		label = "异常"
		bg = t.Danger.Alpha(0.16)
	default:
		if a.env.HasActiveChildSession {
			dotColor = t.Warning
			label = fmt.Sprintf("会话 #%d", a.env.ChildSessionID)
			bg = t.Warning.Alpha(0.14)
		}
	}

	if a.logoffSID != 0 {
		dotColor = t.Warning
		label = fmt.Sprintf("注销中 #%d", a.logoffSID)
		bg = t.Warning.Alpha(0.14)
	}
	ui.Row(c).Padding(3, 8).Radius(99).Background(bg).AlignItems(ui.Center).Gap(5).Children(func() {
		ui.Box(c).Size(6, 6).Radius(3).Background(dotColor)
		ui.Text(c, label).FontSize(11).Bold().TextColor(dotColor).SingleLine()
	})
}

func (a *App) viewStatusBar(c *ui.Context, t *ui.Theme, p palette) {
	ui.Row(c).FillWidth().Height(30).Background(p.chrome).Padding(0, 14).AlignItems(ui.Center).Gap(14).Children(func() {
		if a.cfg.EnableGlobalHotkeys && a.cfg.BossKeyShortcut != "" {
			ui.Row(c).AlignItems(ui.Center).Gap(5).Children(func() {
				ui.Icon(c, iconKeyboard).FontSize(12).TextColor(t.TextMuted)
				ui.Textf(c, "老板键 %s", a.cfg.BossKeyShortcut).FontSize(11).TextColor(t.TextMuted).SingleLine()
			})
		}

		if a.cfg.EnableGlobalHotkeys && a.cfg.GameMouseEnabled && a.cfg.MouseLockShortcut != "" {
			ui.Row(c).AlignItems(ui.Center).Gap(5).Children(func() {
				ui.Icon(c, iconMouse).FontSize(12).TextColor(t.TextMuted)
				ui.Textf(c, "3D 视角 %s", a.cfg.MouseLockShortcut).FontSize(11).TextColor(t.TextMuted).SingleLine()
			})
		}

		if a.cfg.KeepRunning {
			ui.Text(c, "防降频").FontSize(11).TextColor(t.Success).SingleLine()
		}
		if a.cfg.KeepAwake {
			ui.Text(c, "防休眠").FontSize(11).TextColor(t.Accent).SingleLine()
		}
		if a.mcpActivity.Running {
			if a.mcpActivity.Paused {
				ui.Text(c, "MCP 已暂停").FontSize(11).TextColor(t.Warning).SingleLine()
			} else {
				ui.Textf(c, "MCP :%d", a.cfg.MCPPort).FontSize(11).TextColor(t.Accent).SingleLine()
			}
		}

		ui.Spacer(c)

		sid, isChild := a.activeMonitorSessionID()
		if a.logoffSID != 0 {
			ui.Textf(c, "正在释放会话 #%d…", a.logoffSID).FontSize(11).TextColor(t.TextMuted).SingleLine()
		} else if isChild {
			statBtn := ui.ButtonBase(c.Key("sb-proc-jump")).
				Padding(2, 6).Radius(5).AlignItems(ui.Center).Gap(6).Cursor(ui.CursorPointer)
			if statBtn.Hovered() {
				statBtn.Background(p.pillBg)
			}
			if statBtn.Children(func() {
				ui.Textf(c, "Session #%d · %d 进程 · %s", sid, len(a.procs), childsession.FormatBytes(a.procTotalMemBytes)).
					FontSize(11).TextColor(t.TextMuted).SingleLine()
			}).Clicked() {
				a.page = pageProcesses
				a.refreshProcessesAsync()
			}
		} else {
			ui.Textf(c, "主桌面 Session #%d", a.env.CurrentSessionID).
				FontSize(11).TextColor(t.TextMuted).SingleLine()
		}
	})
}

// card draws a clean product card container.
func card(c *ui.Context, p palette, content func()) {
	ui.Column(c).Padding(18).Gap(14).Radius(14).
		Background(p.card).Border(1, p.border).
		Shadow(0, 2, 8, 0, ui.RGBA(0, 0, 0, 0.05)).
		Children(content)
}

func statusBadge(c *ui.Context, ok bool, okText, failText string, t *ui.Theme) {
	if ok {
		ui.Badge(c, okText).Background(t.Success.Alpha(0.15)).TextColor(t.Success)
	} else {
		ui.Badge(c, failText).Background(t.Warning.Alpha(0.16)).TextColor(t.Warning)
	}
}

func (a *App) copyText(text, toastTitle string) {
	mygo.Clipboard.WriteText(text)
	a.queueToast(toastTitle, "", "")
	a.invalidate()
}

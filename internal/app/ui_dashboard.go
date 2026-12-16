//go:build windows

package app

import (
	"fmt"
	"math"
	"time"

	"github.com/egoist/mygo/ui"

	"kurumi/internal/config"
	"kurumi/internal/rdphost"
)

func (a *App) viewDashboard(c *ui.Context, t *ui.Theme, p palette) {
	ui.Scroll(c).Grow(1).FillWidth().Padding(20, 22).Gap(16).Children(func() {
		// 1. Hero Stage Banner.
		a.viewStageHeroCard(c, t, p)

		// 2. Two-column Bento Grid: Quick Config (left) + System Readiness (right).
		ui.Row(c).FillWidth().Gap(16).AlignItems(ui.Stretch).Children(func() {
			ui.Column(c).Grow(1).Children(func() {
				a.viewQuickConfigCard(c, t, p)
			})
			ui.Column(c).Grow(1).Children(func() {
				a.viewEnvironmentCard(c, t, p)
			})
		})
	})
}

func (a *App) viewLogoffCard(c *ui.Context, t *ui.Theme, p palette) {
	elapsed := time.Since(a.logoffStarted)
	card(c, p, func() {
		ui.Row(c).AlignItems(ui.Center).Gap(16).Children(func() {
			ui.Box(c).Size(50, 50).Radius(14).Shrink(0).
				Gradient(ui.Hex("#F59E0B"), ui.Hex("#B45309"), 135).Center().Children(func() {
				ui.Icon(c, iconMonitor).FontSize(23).TextColor(ui.Hex("#FFFFFF"))
			})
			ui.Column(c).Grow(1).Gap(7).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
					ui.Textf(c, "正在注销子会话 #%d", a.logoffSID).FontSize(17).Bold()
					ui.Badge(c, "释放资源中").Background(t.Warning.Alpha(0.16)).TextColor(t.Warning)
				})
				ui.Text(c, "正在关闭应用程序并释放系统资源，请稍候").FontSize(12).TextColor(t.TextMuted)
			})
			ui.PrimaryButton(c.Key("logoff-pending"), "").Disabled(true).Padding(10, 18).Radius(10).Children(func() {
				ui.Spinner(c).Size(16, 16)
				ui.Text(c, "注销中…").Bold()
			})
		})
		// Move a fixed-width segment instead of implying a completion percentage.
		pos := float32(0.5 - 0.5*math.Cos(elapsed.Seconds()*math.Pi))
		ui.Row(c).FillWidth().Height(4).Radius(2).Background(p.cardInset).Children(func() {
			ui.Box(c).Grow(pos)
			ui.Box(c).Grow(0.3).Height(4).Radius(2).Background(t.Warning)
			ui.Box(c).Grow(1 - pos)
		})
		ui.Row(c).FillWidth().Height(32).AlignItems(ui.Center).Children(func() {
			msg := "正在等待 Windows 完成注销"
			if elapsed >= 15*time.Second {
				msg = "尚未确认会话释放，正在每 2 秒重新检测"
			}
			ui.Text(c, msg).FontSize(12).TextColor(t.TextMuted)
			ui.Spacer(c)
			ui.Textf(c, "已耗时 %.1f 秒", elapsed.Seconds()).FontSize(12).TextColor(t.TextMuted)
		})
	})
	c.AnimationFrame()
}

func (a *App) viewStageHeroCard(c *ui.Context, t *ui.Theme, p palette) {
	if a.logoffSID != 0 {
		a.viewLogoffCard(c, t, p)
		return
	}
	running := a.host.IsRunning()

	heroTitle := "子会话待机"
	accentColor := t.TextMuted
	gradFrom := ui.Hex("#493842")
	gradTo := brandMidnight
	monitorColor := ui.Hex("#FFFFFF")

	switch a.hostSnap.State {
	case rdphost.StateConnected:
		if a.hostSnap.Visible {
			heroTitle = "子会话前台运行"
			accentColor = t.Success
			gradFrom = ui.Hex("#22C55E")
			gradTo = ui.Hex("#15803D")
		} else {
			heroTitle = "子会话后台保活"
			accentColor = p.accentInk
			gradFrom = brandCrimson
			gradTo = ui.Hex("#850E2F")
		}
	case rdphost.StateStarting, rdphost.StateConnecting:
		heroTitle = "正在连接子会话"
		accentColor = t.Warning
		gradFrom = ui.Hex("#F59E0B")
		gradTo = ui.Hex("#D97706")
	case rdphost.StateError:
		heroTitle = "子会话连接异常"
		accentColor = t.Danger
		gradFrom = ui.Hex("#EF4444")
		gradTo = ui.Hex("#B91C1C")
	default:
		if a.env.HasActiveChildSession {
			heroTitle = fmt.Sprintf("检测到残留会话 #%d", a.env.ChildSessionID)
			accentColor = t.Warning
			gradFrom = ui.Hex("#F59E0B")
			gradTo = ui.Hex("#B45309")
		} else {
			monitorColor = brandGold
		}
	}

	card(c, p, func() {
		// Row 1: Stage status visual + full telemetry chips + single primary CTA.
		ui.Row(c).AlignItems(ui.Center).Gap(16).Children(func() {
			// Stage visual badge.
			ui.Box(c).Size(50, 50).Radius(14).Shrink(0).
				Gradient(gradFrom, gradTo, 135).
				Shadow(0, 4, 14, 0, accentColor.Alpha(0.28)).
				Center().Children(func() {
				ui.Icon(c, iconMonitor).FontSize(23).TextColor(monitorColor)
			})

			// Title + full non-shrinking telemetry chips.
			ui.Column(c).Grow(1).Gap(7).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(8).Wrap().Children(func() {
					ui.Text(c, heroTitle).FontSize(17).Bold().SingleLine()
					if a.env.HasActiveChildSession {
						ui.Badge(c, fmt.Sprintf("Session #%d", a.env.ChildSessionID)).
							Background(accentColor.Alpha(0.16)).TextColor(accentColor)
					}
					if a.hostSnap.State == rdphost.StateConnected && a.mcpActivity.Running {
						if a.mcpActivity.Paused {
							ui.Badge(c, "AI 控制已暂停").TextColor(t.Warning)
						} else {
							statusBadge(c, a.ctrlConnected, "AI 控制已就绪", "AI 代理未连接", t)
						}
					}
					if a.agentConnected {
						ui.Badge(c, "3D 代理在线").Background(t.Success.Alpha(0.15)).TextColor(t.Success)
					}
					if a.hostSnap.MouseLocked {
						ui.Badge(c, "视角已锁定").Background(t.Accent.Alpha(0.16)).TextColor(p.accentInk)
					}
				})

				hideDesc := "离屏保活"
				if a.cfg.HideMode == config.HideModeStandard {
					hideDesc = "标准隐藏"
				}
				ui.Row(c).Gap(6).Wrap().AlignItems(ui.Center).Children(func() {
					telemetryChip(c, p, t, fmt.Sprintf("%d × %d", a.cfg.DesktopWidth, a.cfg.DesktopHeight))
					telemetryChip(c, p, t, a.cfg.AudioLabel())
					telemetryChip(c, p, t, hideDesc)
				})

				if a.hostSnap.LastError != "" {
					ui.Text(c, a.hostSnap.LastError).FontSize(12).TextColor(t.Danger)
				}
			})

			// Single primary CTA button on the right.
			if !running {
				if ui.PrimaryButton(c.Key("btn-start"), "").Disabled(a.busyOp).Shrink(0).Padding(10, 18).Radius(10).Children(func() {
					ui.Icon(c, iconPlay)
					ui.Text(c, "启动子会话").Bold().SingleLine()
				}).Clicked() {
					a.startChildSession()
				}
			} else if a.hostSnap.Visible {
				if ui.PrimaryButton(c.Key("btn-hide"), "").Shrink(0).Padding(10, 18).Radius(10).Children(func() {
					ui.Icon(c, iconEyeOff)
					ui.Text(c, "隐入后台").Bold().SingleLine()
				}).Clicked() {
					a.host.Hide()
					a.addLog("INFO", "子会话窗口已转入后台保活")
				}
			} else {
				if ui.PrimaryButton(c.Key("btn-show"), "").Shrink(0).Padding(10, 18).Radius(10).Children(func() {
					ui.Icon(c, iconEye)
					ui.Text(c, "呼出画面").Bold().SingleLine()
				}).Clicked() {
					a.host.Show()
					a.addLog("INFO", "已呼出子会话窗口")
				}
			}
		})

		// Row 2: Secondary controls bar (only shown when running or a child session exists).
		if running || a.env.HasActiveChildSession {
			ui.Divider(c)
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				if running {
					if a.cfg.GameMouseEnabled {
						lockBtn := ui.Button(c.Key("btn-mouselock"), "").Padding(7, 12).Radius(8)
						if a.hostSnap.MouseLocked {
							lockBtn.Background(t.Accent.Alpha(0.16)).TextColor(p.accentInk)
						}
						if lockBtn.Children(func() {
							ui.Icon(c, iconMouse)
							ui.Text(c, "3D 视角").SingleLine()
						}).Clicked() {
							a.toggleMouseLock()
						}
					}

					pinBtn := ui.Button(c.Key("btn-pin"), "").Padding(7, 12).Radius(8)
					if a.cfg.AlwaysOnTop {
						pinBtn.Background(t.Accent.Alpha(0.16)).TextColor(p.accentInk)
					}
					if pinBtn.Children(func() {
						ui.Icon(c, iconPin)
						ui.Text(c, "置顶").SingleLine()
					}).Clicked() {
						a.cfg.AlwaysOnTop = !a.cfg.AlwaysOnTop
						a.host.SetAlwaysOnTop(a.cfg.AlwaysOnTop)
						a.saveConfig()
					}

					if ui.Button(c.Key("btn-stop"), "").Disabled(a.busyOp).Padding(7, 12).Radius(8).Children(func() {
						ui.Icon(c, iconPower)
						ui.Text(c, "断开连接").SingleLine()
					}).Clicked() {
						a.stopChildSession(false)
					}
				}

				ui.Spacer(c)

				if a.env.HasActiveChildSession {
					if ui.Button(c.Key("btn-logoff"), "").Disabled(a.busyOp).Padding(7, 12).Radius(8).TextColor(t.Danger).Children(func() {
						ui.Icon(c, iconTrash)
						ui.Text(c, "注销子会话").SingleLine()
					}).Clicked() {
						a.stopChildSession(true)
					}
				}
			})
		}
	})
}

func telemetryChip(c *ui.Context, p palette, t *ui.Theme, text string) {
	ui.Box(c).Shrink(0).Padding(3, 8).Radius(6).Background(p.cardInset).Border(1, p.border).Children(func() {
		ui.Text(c, text).FontSize(11).TextColor(t.TextMuted).SingleLine()
	})
}

func (a *App) viewQuickConfigCard(c *ui.Context, t *ui.Theme, p palette) {
	card(c, p, func() {
		ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Icon(c, iconSliders).FontSize(15).TextColor(t.Accent)
			ui.Text(c, "快速配置").FontSize(14).Bold().Grow(1)
			moreBtn := ui.ButtonBase(c.Key("qc-more")).Padding(4, 8).Radius(6).Cursor(ui.CursorPointer)
			if moreBtn.Hovered() {
				moreBtn.Background(p.pillBg)
			}
			if moreBtn.Children(func() {
				ui.Text(c, "更多设置").FontSize(11).TextColor(p.accentInk).SingleLine()
			}).Clicked() {
				a.openSettings(settingsTabSession)
			}
		})

		resOptions := make([]string, len(config.ResolutionPresets))
		for i, preset := range config.ResolutionPresets {
			resOptions[i] = preset.Label
		}
		resVal := a.cfg.ResolutionLabel()
		audioVal := a.cfg.AudioLabel()

		ui.Row(c).Gap(10).Children(func() {
			ui.Column(c).Grow(1).Gap(5).Children(func() {
				ui.Text(c, "分辨率").FontSize(11).TextColor(t.TextMuted)
				if ui.Select(c.Key("cfg-res"), &resVal, resOptions).Label("分辨率").FillWidth().Changed() {
					if a.cfg.ApplyResolutionLabel(resVal) {
						a.saveConfig()
					}
				}
			})
			ui.Column(c).Grow(1).Gap(5).Children(func() {
				ui.Text(c, "音频").FontSize(11).TextColor(t.TextMuted)
				if ui.Select(c.Key("cfg-audio"), &audioVal, config.AudioModeLabels).Label("音频").FillWidth().Changed() {
					if a.cfg.ApplyAudioLabel(audioVal) {
						a.saveConfig()
					}
				}
			})
		})

		ui.Divider(c)

		ui.Column(c).Gap(11).Children(func() {
			a.configSwitchRow(c, "qc-smart", "画面自适应缩放", &a.cfg.SmartSizing)
			a.configSwitchRow(c, "qc-hw", "硬件加速渲染", &a.cfg.EnableHardwareMode)
			ui.Row(c.Key("qc-mouse")).AlignItems(ui.Center).Gap(12).Children(func() {
				ui.Text(c, "3D 相对视角").FontSize(13).Grow(1)
				if ui.Switch(c.Key("qc-mouse-sw"), &a.cfg.GameMouseEnabled).Label("3D 相对视角").Changed() {
					a.saveConfig()
					a.applyGlobalHotkeys()
				}
			})
			a.configSwitchRow(c, "qc-hide", "启动后直接后台隐身", &a.cfg.StartHidden)
		})
	})
}

func (a *App) viewEnvironmentCard(c *ui.Context, t *ui.Theme, p palette) {
	card(c, p, func() {
		ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Icon(c, iconShield).FontSize(15).TextColor(t.Accent)
			ui.Text(c, "运行环境").FontSize(14).Bold().Grow(1)
			if a.env.Ready() && a.env.SuppressMinimizedOK {
				ui.Badge(c, "就绪").Background(t.Success.Alpha(0.15)).TextColor(t.Success)
			} else {
				ui.Badge(c, "待配置").Background(t.Warning.Alpha(0.16)).TextColor(t.Warning)
			}
			refBtn := ui.ButtonBase(c.Key("env-refresh")).
				Size(26, 26).Radius(6).Center().Label("刷新环境").Cursor(ui.CursorPointer)
			if refBtn.Hovered() {
				refBtn.Background(p.pillBg)
			}
			if refBtn.Children(func() {
				ui.Icon(c, iconRefresh).FontSize(13).TextColor(t.TextMuted)
			}).Clicked() {
				a.refreshEnvAsync()
			}
		})

		ui.Column(c).Gap(10).Children(func() {
			osDesc := fmt.Sprintf("%s · %s", a.env.OSProductName, a.env.BuildNumber)
			envCheckRow(c, t, p, "Windows 版本", osDesc, a.env.EditionSupported, "支持", "不支持")
			envCheckRow(c, t, p, "子会话开关", a.env.ChildSessionCheckErr, a.env.ChildSessionsEnabled, "已开启", "未开启")
			envCheckRow(c, t, p, "防最小化冻结", "", a.env.SuppressMinimizedOK, "已生效", "未配置")
			dllOK := a.env.MstscaxPresent && a.env.AtlPresent
			envCheckRow(c, t, p, "ActiveX 组件", "", dllOK, "正常", "缺失")
		})

		if !a.env.ChildSessionsEnabled || !a.env.SuppressMinimizedOK {
			ui.Divider(c)
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				if !a.env.ChildSessionsEnabled {
					if ui.PrimaryButton(c.Key("env-enable-wts"), "").Disabled(a.busyOp || !a.env.EditionSupported).Children(func() {
						ui.Icon(c, iconShield)
						ui.Text(c, "一键开启子会话").SingleLine()
					}).Clicked() {
						a.enableChildSessionsNow()
					}
				}
				if !a.env.SuppressMinimizedOK {
					if ui.Button(c.Key("env-fix-reg"), "修复防冻结").Clicked() {
						a.fixRegistryNow()
					}
				}
			})
		}
	})
}

func envCheckRow(c *ui.Context, t *ui.Theme, p palette, title, detail string, ok bool, okLabel, failLabel string) {
	ui.Row(c).Padding(8, 10).Radius(8).Background(p.cardInset).AlignItems(ui.Center).Gap(10).Children(func() {
		if ok {
			ui.Icon(c, iconCheck).FontSize(14).TextColor(t.Success)
		} else {
			ui.Icon(c, iconAlert).FontSize(14).TextColor(t.Warning)
		}
		ui.Column(c).Grow(1).Gap(1).Children(func() {
			ui.Text(c, title).FontSize(12).Bold()
			if detail != "" {
				ui.Text(c, detail).FontSize(11).TextColor(t.TextMuted).SingleLine()
			}
		})
		statusBadge(c, ok, okLabel, failLabel, t)
	})
}

func (a *App) configSwitchRow(c *ui.Context, key, title string, val *bool) {
	ui.Row(c.Key(key)).AlignItems(ui.Center).Gap(12).Children(func() {
		ui.Text(c, title).FontSize(13).Grow(1)
		if ui.Switch(c.Key(key+"-sw"), val).Label(title).Changed() {
			a.saveConfig()
		}
	})
}

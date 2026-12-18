//go:build windows

package app

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"

	"kurumi/internal/childsession"
	"kurumi/internal/config"
	"kurumi/internal/inputbridge"
	"kurumi/internal/mcpserver"
)

func (a *App) viewSettingsWindow(c *ui.Context) {
	t, p := a.applyTheme(c)

	if c.Shortcut(0, ui.KeyEscape) || c.Shortcut(ui.Cmd, ui.KeyW) {
		a.closeSettings()
		return
	}

	ui.Column(c).Fill().Background(p.canvas).Children(func() {
		// Custom title bar for settings sub-window.
		ui.Row(c).FillWidth().Height(42).Background(p.chrome).AlignItems(ui.Center).Children(func() {
			ui.Row(c).Grow(1).FillHeight().Padding(0, 12, 0, 14).AlignItems(ui.Center).Gap(8).DragWindow().Children(func() {
				ui.Image(c, brandIcon).Size(22, 22)
				ui.Text(c, "偏好设置").FontSize(13).Bold().SingleLine()
			})

			a.viewCaptionButton(c, "set-win-close", "关闭设置", iconWinClose, false, true, p, func() {
				a.closeSettings()
			})
		})
		ui.Box(c).FillWidth().Height(1).Background(p.border)

		// Split layout: left category rail + right setting detail pane.
		ui.Row(c).Grow(1).FillWidth().Children(func() {
			// Category rail.
			ui.Column(c).Width(156).FillHeight().Background(p.chrome).Padding(12, 10).Gap(4).Children(func() {
				a.viewSettingsNavItem(c, t, p, settingsTabSession, iconSliders, "子会话")
				a.viewSettingsNavItem(c, t, p, settingsTabMouse, iconMouse, "游戏鼠标")
				a.viewSettingsNavItem(c, t, p, settingsTabKeepAlive, iconShield, "后台保活")
				a.viewSettingsNavItem(c, t, p, settingsTabHotkeys, iconKeyboard, "快捷键与托盘")
				a.viewSettingsNavItem(c, t, p, settingsTabMCP, iconBot, "AI MCP")
				a.viewSettingsNavItem(c, t, p, settingsTabHistory, iconFolder, "操作记录")
				a.viewSettingsNavItem(c, t, p, settingsTabAppearance, iconPalette, "外观与数据")
				a.viewSettingsNavItem(c, t, p, settingsTabAbout, iconInfo, "关于")
			})

			ui.Box(c).Width(1).FillHeight().Background(p.border)

			// Right scroll content.
			ui.Scroll(c).Grow(1).FillHeight().Padding(18, 20).Gap(14).Children(func() {
				switch a.settingsTab {
				case settingsTabMouse:
					a.viewSettingsMouse(c, t, p)
				case settingsTabKeepAlive:
					a.viewSettingsKeepAlive(c, t, p)
				case settingsTabHotkeys:
					a.viewSettingsHotkeys(c, t, p)
				case settingsTabMCP:
					a.viewSettingsMCP(c, t, p)
				case settingsTabHistory:
					a.viewSettingsHistory(c, t, p)
				case settingsTabAppearance:
					a.viewSettingsAppearance(c, t, p)
				case settingsTabAbout:
					a.viewSettingsAbout(c, t, p)
				default:
					a.viewSettingsSession(c, t, p)
				}
			})
		})
	})
}

func (a *App) viewSettingsNavItem(c *ui.Context, t *ui.Theme, p palette, id string, ic *ui.SVG, label string) {
	active := a.settingsTab == id
	btn := ui.ButtonBase(c.Key("snav-"+id)).
		FillWidth().Padding(8, 12).Radius(8).
		Justify(ui.Start).AlignItems(ui.Center).Gap(8).Cursor(ui.CursorPointer)

	if active {
		btn.Background(t.Accent.Alpha(0.15)).TextColor(p.accentInk)
	} else {
		btn.TextColor(t.TextMuted)
		if btn.Hovered() {
			btn.Background(p.pillBg).TextColor(t.Text)
		}
	}

	if btn.Children(func() {
		ui.Icon(c, ic).FontSize(14)
		txt := ui.Text(c, label).FontSize(12).SingleLine()
		if active {
			txt.Bold()
		}
	}).Clicked() {
		a.settingsTab = id
	}
}

func (a *App) viewSettingsSession(c *ui.Context, t *ui.Theme, p palette) {
	ui.Text(c, "子会话").FontSize(16).Bold()

	card(c, p, func() {
		resOptions := make([]string, len(config.ResolutionPresets))
		for i, preset := range config.ResolutionPresets {
			resOptions[i] = preset.Label
		}
		resVal := a.cfg.ResolutionLabel()
		audioVal := a.cfg.AudioLabel()

		ui.Row(c).Gap(12).Children(func() {
			ui.Column(c).Grow(1).Gap(6).Children(func() {
				ui.Text(c, "虚拟桌面分辨率").FontSize(12).TextColor(t.TextMuted)
				if ui.Select(c.Key("s-res"), &resVal, resOptions).Label("虚拟桌面分辨率").FillWidth().Changed() {
					if a.cfg.ApplyResolutionLabel(resVal) {
						a.saveConfig()
						a.invalidate()
					}
				}
			})
			ui.Column(c).Grow(1).Gap(6).Children(func() {
				ui.Text(c, "音频模式").FontSize(12).TextColor(t.TextMuted)
				if ui.Select(c.Key("s-audio"), &audioVal, config.AudioModeLabels).Label("音频模式").FillWidth().Changed() {
					if a.cfg.ApplyAudioLabel(audioVal) {
						a.saveConfig()
						a.invalidate()
					}
				}
			})
		})

		ui.Divider(c)

		a.settingsSwitchRow(c, "s-smart", "画面自适应缩放", &a.cfg.SmartSizing)
		a.settingsSwitchRow(c, "s-hw", "硬件加速渲染", &a.cfg.EnableHardwareMode)
		a.settingsSwitchRow(c, "s-clip", "共享剪贴板", &a.cfg.RedirectClipboard)
		a.settingsSwitchRow(c, "s-wall", "精简视觉效果", &a.cfg.DisableWallpaper)
		a.settingsSwitchRow(c, "s-start-hide", "启动后直接后台隐身", &a.cfg.StartHidden)
		a.settingsSwitchRow(c, "s-auto-reg", "自动维护防冻结注册表", &a.cfg.AutoFixRegistry)
	})
	a.viewRDPFrameLimit(c, t, p)
	a.viewLeanStartup(c, t, p)
}

func (a *App) viewRDPFrameLimit(c *ui.Context, t *ui.Theme, p palette) {
	card(c, p, func() {
		limit := a.env.RDPFrameLimit
		enabled := limit == childsession.RDPFrame60FPS
		unavailable := a.env.RDPFrameLimitErr != "" || limit == childsession.RDPFrameCustom
		ui.Row(c).AlignItems(ui.Center).Gap(12).Children(func() {
			ui.Text(c, "RDP 帧率上限设为 60 FPS").FontSize(13).Grow(1)
			if ui.Switch(c.Key("s-rdp-60fps"), &enabled).Label("RDP 帧率上限设为 60 FPS").Disabled(a.rdpFrameBusy || unavailable).Changed() {
				a.setRDPFrameLimit(enabled)
			}
		})
		if a.rdpFrameBusy {
			ui.Text(c, "正在更改 Windows RDP 帧率设置…").FontSize(12).TextColor(t.TextMuted)
		} else if a.env.RDPFrameLimitErr != "" {
			ui.Text(c, a.env.RDPFrameLimitErr).FontSize(12).TextColor(t.Danger)
		} else if limit == childsession.RDPFrameCustom {
			ui.Text(c, "检测到系统已有自定义帧率设置，Kurumi 不会覆盖它。").FontSize(12).TextColor(t.TextMuted)
		}
	})
}

func (a *App) viewSettingsMouse(c *ui.Context, t *ui.Theme, p palette) {
	ui.Text(c, "游戏鼠标").FontSize(16).Bold()

	card(c, p, func() {
		ui.Row(c).AlignItems(ui.Center).Gap(12).Children(func() {
			ui.Text(c, "启用 3D 相对视角").FontSize(13).Grow(1)
			if ui.Switch(c.Key("sm-enable"), &a.cfg.GameMouseEnabled).Label("启用 3D 相对视角").Changed() {
				a.saveConfig()
				a.applyGlobalHotkeys()
				a.invalidate()
			}
		})

		a.settingsSwitchRow(c, "sm-rdp-rel", "RDP 原生相对鼠标", &a.cfg.RDPRelativeMouse)

		ui.Row(c).AlignItems(ui.Center).Gap(12).Children(func() {
			ui.Text(c, "随子会话自动启动输入代理").FontSize(13).Grow(1)
			autoAgent := a.cfg.AutoStartInputAgent
			if ui.Switch(c.Key("sm-autostart"), &autoAgent).Label("随子会话自动启动输入代理").Changed() {
				a.setAutoStartInputAgent(autoAgent)
			}
		})

		ui.Divider(c)

		// Sensitivity slider.
		ui.Column(c).Gap(8).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
				ui.Text(c, "鼠标灵敏度").FontSize(12).Bold().Grow(1)
				ui.Textf(c, "%.2fx", a.cfg.MouseSensitivity).FontSize(12).Bold().TextColor(p.accentInk)
				if a.cfg.MouseSensitivity != 1.0 {
					resetBtn := ui.ButtonBase(c.Key("sm-sens-reset")).
						Padding(2, 7).Radius(5).Background(p.cardInset).Border(1, p.border).Cursor(ui.CursorPointer)
					if resetBtn.Children(func() {
						ui.Text(c, "1.0x").FontSize(11).TextColor(t.TextMuted).SingleLine()
					}).Clicked() {
						a.cfg.MouseSensitivity = 1.0
						a.host.SetMouseConfig(a.cfg.MouseSensitivity, a.cfg.MouseLockShortcut)
						a.saveConfig()
						a.invalidate()
					}
				}
			})
			if ui.Slider(c.Key("sm-sens"), &a.cfg.MouseSensitivity, 0.25, 2.5).Step(0.05).Label("鼠标灵敏度").FillWidth().Changed() {
				a.host.SetMouseConfig(a.cfg.MouseSensitivity, a.cfg.MouseLockShortcut)
				a.saveConfig()
			}
		})

		ui.Divider(c)

		// Lock / release shortcut.
		ui.Column(c).Gap(6).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
				ui.Text(c, "锁定 / 释放热键").FontSize(12).Bold()
				ui.Text(c, a.mouseKeyStatus).FontSize(11).TextColor(t.TextMuted).SingleLine()
			})
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.TextInput(c.Key("sm-key"), &a.mouseKeyDraft).
					Placeholder("Alt+G").
					Disabled(!a.cfg.GameMouseEnabled || !a.cfg.EnableGlobalHotkeys).
					Grow(1)
				if ui.PrimaryButton(c.Key("sm-key-apply"), "应用").
					Disabled(!a.cfg.GameMouseEnabled || !a.cfg.EnableGlobalHotkeys).Clicked() {
					a.cfg.MouseLockShortcut = strings.TrimSpace(a.mouseKeyDraft)
					a.host.SetMouseConfig(a.cfg.MouseSensitivity, a.cfg.MouseLockShortcut)
					a.saveConfig()
					a.applyGlobalHotkeys()
					a.invalidate()
				}
			})
			ui.Row(c).Gap(6).Wrap().AlignItems(ui.Center).Children(func() {
				for _, preset := range []string{"Alt+G", "CmdOrCtrl+Alt+G", "F8"} {
					pr := preset
					btn := ui.ButtonBase(c.Key("sm-preset-"+pr)).
						Padding(4, 9).Radius(6).
						Background(p.cardInset).Border(1, p.border).
						Disabled(!a.cfg.GameMouseEnabled || !a.cfg.EnableGlobalHotkeys).Cursor(ui.CursorPointer)
					if a.cfg.MouseLockShortcut == pr {
						btn.Background(t.Accent.Alpha(0.14)).Border(1, t.Accent.Alpha(0.4)).TextColor(p.accentInk)
					} else {
						btn.TextColor(t.TextMuted)
						if btn.Hovered() {
							btn.Background(p.pillBg).TextColor(t.Text)
						}
					}
					if btn.Children(func() {
						ui.Text(c, pr).FontSize(11).SingleLine()
					}).Clicked() {
						a.mouseKeyDraft = pr
						a.cfg.MouseLockShortcut = pr
						a.host.SetMouseConfig(a.cfg.MouseSensitivity, a.cfg.MouseLockShortcut)
						a.saveConfig()
						a.applyGlobalHotkeys()
						a.invalidate()
					}
				}
			})
		})
	})

	// Input agent connection status card.
	card(c, p, func() {
		ui.Row(c).AlignItems(ui.Center).Gap(10).Children(func() {
			ui.Text(c, "子会话输入代理").FontSize(13).Bold().Grow(1)
			statusBadge(c, a.agentConnected, "已连接", "未连接", t)
			if ui.Button(c.Key("sm-copy-cmd"), "").Children(func() {
				ui.Icon(c, iconCopy)
				ui.Text(c, "复制启动命令").SingleLine()
			}).Clicked() {
				a.copyText(inputbridge.ManualLaunchCommand(), "已复制代理启动命令")
			}
		})
	})
}

func (a *App) viewSettingsKeepAlive(c *ui.Context, t *ui.Theme, p palette) {
	ui.Text(c, "后台保活").FontSize(16).Bold()

	card(c, p, func() {
		hideModes := []string{
			"无感离屏保活",
			"标准隐藏窗口",
		}
		curHide := hideModes[0]
		if a.cfg.HideMode == config.HideModeStandard {
			curHide = hideModes[1]
		}
		ui.Column(c).Gap(6).Children(func() {
			ui.Text(c, "子会话隐藏模式").FontSize(12).TextColor(t.TextMuted)
			if ui.Select(c.Key("s-hidemode"), &curHide, hideModes).Label("子会话隐藏模式").FillWidth().Changed() {
				if curHide == hideModes[1] {
					a.cfg.HideMode = config.HideModeStandard
				} else {
					a.cfg.HideMode = config.HideModeOffscreen
				}
				a.host.SetHideMode(a.cfg.HideMode)
				a.saveConfig()
				a.invalidate()
				a.addLog("INFO", fmt.Sprintf("隐藏模式已切换：%s", curHide))
			}
		})

		ui.Divider(c)

		ui.Row(c).AlignItems(ui.Center).Gap(12).Children(func() {
			ui.Text(c, "阻止后台降频").FontSize(13).Grow(1)
			if ui.Switch(c.Key("s-keeprun"), &a.cfg.KeepRunning).Label("阻止后台降频").Changed() {
				a.applyPowerPolicy()
				a.saveConfig()
				a.invalidate()
			}
		})

		ui.Row(c).AlignItems(ui.Center).Gap(12).Children(func() {
			ui.Text(c, "防止自动休眠").FontSize(13).Grow(1)
			if ui.Switch(c.Key("s-keepawake"), &a.cfg.KeepAwake).Label("防止自动休眠").Changed() {
				a.applyPowerPolicy()
				a.saveConfig()
				a.invalidate()
			}
		})

		a.settingsSwitchRow(c, "s-disc-quit", "退出时断开子会话", &a.cfg.DisconnectOnQuit)
		a.settingsSwitchRow(c, "s-logoff-disc", "断开时注销子会话", &a.cfg.LogoffOnDisconnect)
	})
}

func (a *App) viewSettingsHotkeys(c *ui.Context, t *ui.Theme, p palette) {
	ui.Text(c, "快捷键与托盘").FontSize(16).Bold()

	card(c, p, func() {
		a.settingsSwitchRow(c, "s-min-tray", "关闭主窗口最小化到托盘", &a.cfg.MinimizeToTrayOnClose)

		ui.Row(c).AlignItems(ui.Center).Gap(12).Children(func() {
			ui.Text(c, "启用全局快捷键").FontSize(13).Grow(1)
			if ui.Switch(c.Key("s-hotkeys"), &a.cfg.EnableGlobalHotkeys).Label("启用全局快捷键").Changed() {
				a.applyGlobalHotkeys()
				a.saveConfig()
				a.invalidate()
			}
		})

		ui.Divider(c)

		ui.Column(c).Gap(6).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
				ui.Text(c, "老板键").FontSize(12).Bold()
				ui.Text(c, a.bossKeyStatus).FontSize(11).TextColor(t.TextMuted).SingleLine()
			})
			ui.TextInput(c.Key("s-bosskey"), &a.bossKeyDraft).
				Placeholder("CmdOrCtrl+Shift+H").
				Disabled(!a.cfg.EnableGlobalHotkeys)
			ui.Row(c).Gap(6).Wrap().AlignItems(ui.Center).Children(func() {
				for _, preset := range []string{"CmdOrCtrl+Shift+H", "Alt+F9", "CmdOrCtrl+Alt+B"} {
					pr := preset
					btn := ui.ButtonBase(c.Key("s-preset-"+pr)).
						Padding(4, 9).Radius(6).
						Background(p.cardInset).Border(1, p.border).
						Disabled(!a.cfg.EnableGlobalHotkeys).Cursor(ui.CursorPointer)
					if a.cfg.BossKeyShortcut == pr {
						btn.Background(t.Accent.Alpha(0.14)).Border(1, t.Accent.Alpha(0.4)).TextColor(p.accentInk)
					} else {
						btn.TextColor(t.TextMuted)
						if btn.Hovered() {
							btn.Background(p.pillBg).TextColor(t.Text)
						}
					}
					if btn.Children(func() {
						ui.Text(c, pr).FontSize(11).SingleLine()
					}).Clicked() {
						a.bossKeyDraft = pr
						a.cfg.BossKeyShortcut = pr
						a.saveConfig()
						a.applyGlobalHotkeys()
						a.invalidate()
					}
				}
			})
		})

		ui.Column(c).Gap(6).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
				ui.Text(c, "主控台快捷键").FontSize(12).Bold()
				ui.Text(c, a.consoleKeyStatus).FontSize(11).TextColor(t.TextMuted).SingleLine()
			})
			ui.TextInput(c.Key("s-consolekey"), &a.consoleKeyDraft).
				Placeholder("CmdOrCtrl+Shift+S").
				Disabled(!a.cfg.EnableGlobalHotkeys)
		})

		ui.Row(c).Justify(ui.End).Children(func() {
			if ui.PrimaryButton(c.Key("s-apply-keys"), "应用快捷键").
				Disabled(!a.cfg.EnableGlobalHotkeys).Clicked() {
				a.cfg.BossKeyShortcut = strings.TrimSpace(a.bossKeyDraft)
				a.cfg.ShowConsoleShortcut = strings.TrimSpace(a.consoleKeyDraft)
				a.saveConfig()
				a.applyGlobalHotkeys()
				a.invalidate()
			}
		})
	})
}

func (a *App) viewSettingsMCP(c *ui.Context, t *ui.Theme, p palette) {
	ui.Text(c, "AI MCP").FontSize(16).Bold()

	// 1. Service control & network card.
	card(c, p, func() {
		ui.Row(c).AlignItems(ui.Center).Gap(10).Children(func() {
			ui.Text(c, "启用本地 AI MCP 服务").FontSize(13).Bold().Grow(1)
			if a.mcpActivity.Running {
				if a.mcpActivity.Paused {
					ui.Badge(c, "已暂停").Background(t.Warning.Alpha(0.16)).TextColor(t.Warning)
				} else {
					ui.Badge(c, "运行中").Background(t.Success.Alpha(0.15)).TextColor(t.Success)
				}
			} else if a.mcpActivity.LastError != "" {
				ui.Badge(c, "启动失败").Background(t.Danger.Alpha(0.16)).TextColor(t.Danger)
			}
			if ui.Switch(c.Key("smcp-enable"), &a.cfg.MCPEnabled).Label("启用本地 AI MCP 服务").Changed() {
				a.saveConfig()
				a.applyMCPServer()
			}
		})

		ui.Row(c).AlignItems(ui.Center).Gap(10).Children(func() {
			ui.Text(c, "子会话控制代理").FontSize(12).TextColor(t.TextMuted).Grow(1)
			statusBadge(c, a.ctrlConnected, "已连接", "未连接", t)
			if !a.ctrlConnected || !a.agentConnected {
				if ui.Button(c.Key("smcp-reconnect"), "重新连接代理").Disabled(a.agentRetry.busy || !a.host.IsRunning()).Clicked() {
					a.ensureAgent(true)
				}
			}
			if a.mcpActivity.Running {
				pauseLabel := "暂停 AI"
				if a.mcpActivity.Paused {
					pauseLabel = "恢复 AI"
				}
				if ui.Button(c.Key("smcp-pause"), "").Children(func() {
					ui.Text(c, pauseLabel).FontSize(11).SingleLine()
				}).Clicked() {
					a.toggleMCPPause()
				}
			}
		})

		if a.mcpActivity.TotalCalls > 0 {
			ui.Textf(c, "累计工具调用：%d 次 · 最近：%s", a.mcpActivity.TotalCalls, a.mcpActivity.LastTool).
				FontSize(11).TextColor(t.TextMuted).SingleLine()
		}

		ui.Divider(c)

		// Port configuration (loopback-only 127.0.0.1).
		ui.Column(c).Gap(6).Children(func() {
			ui.Text(c, "监听端口（仅限 127.0.0.1 本地访问）").FontSize(12).TextColor(t.TextMuted)
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.TextInput(c.Key("smcp-port"), &a.mcpPortDraft).Placeholder("18960").Grow(1)
				if ui.PrimaryButton(c.Key("smcp-port-apply"), "应用").Clicked() {
					port, err := strconv.Atoi(strings.TrimSpace(a.mcpPortDraft))
					if err != nil || port < 1024 || port > 65535 {
						a.queueToast("端口无效", "请输入 1024 - 65535 之间的端口号", "error")
					} else {
						a.cfg.MCPPort = port
						a.mcpPortDraft = strconv.Itoa(port)
						a.saveConfig()
						if a.cfg.MCPEnabled {
							a.applyMCPServer()
						}
					}
					a.invalidate()
				}
			})
		})

		// Optional Bearer token.
		ui.Column(c).Gap(6).Children(func() {
			ui.Text(c, "访问令牌 Bearer Token（留空为本地免密）").FontSize(12).TextColor(t.TextMuted)
			ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
				ui.TextInput(c.Key("smcp-token"), &a.mcpTokenDraft).Placeholder("可选").Grow(1)
				if ui.Button(c.Key("smcp-token-gen"), "生成").Clicked() {
					a.mcpTokenDraft = mcpserver.GenerateToken()
					a.cfg.MCPAuthToken = a.mcpTokenDraft
					a.saveConfig()
					if a.mcpSrv != nil {
						a.mcpSrv.SetAuthToken(a.cfg.MCPAuthToken)
					}
					a.invalidate()
				}
				if ui.Button(c.Key("smcp-token-apply"), "保存").Clicked() {
					a.cfg.MCPAuthToken = strings.TrimSpace(a.mcpTokenDraft)
					a.mcpTokenDraft = a.cfg.MCPAuthToken
					a.saveConfig()
					if a.mcpSrv != nil {
						a.mcpSrv.SetAuthToken(a.cfg.MCPAuthToken)
					}
					a.queueToast("已保存访问令牌", "", "")
					a.invalidate()
				}
			})
		})
	})

	// 2. High-privilege permissions & client integration card.
	card(c, p, func() {
		ui.Row(c).AlignItems(ui.Center).Gap(12).Children(func() {
			ui.Text(c, "允许 AI 结束子会话进程").FontSize(13).Grow(1)
			if ui.Switch(c.Key("smcp-kill"), &a.cfg.MCPAllowProcessKill).Label("允许 AI 结束子会话进程").Changed() {
				a.syncMCPPermissions()
				a.saveConfig()
				a.invalidate()
			}
		})

		ui.Row(c).AlignItems(ui.Center).Gap(12).Children(func() {
			ui.Text(c, "允许 AI 在子会话启动应用").FontSize(13).Grow(1)
			if ui.Switch(c.Key("smcp-launch"), &a.cfg.MCPAllowAppLaunch).Label("允许 AI 在子会话启动应用").Changed() {
				a.syncMCPPermissions()
				a.saveConfig()
				a.invalidate()
			}
		})

		ui.Divider(c)

		ui.Column(c).Gap(8).Children(func() {
			ui.Text(c, "客户端接入（Streamable HTTP / --mcp stdio 桥接）").FontSize(12).TextColor(t.TextMuted)
			ui.Row(c).Gap(8).Wrap().Children(func() {
				if ui.Button(c.Key("smcp-copy-url"), "").Children(func() {
					ui.Icon(c, iconCopy)
					ui.Text(c, "复制 HTTP 地址").SingleLine()
				}).Clicked() {
					a.copyText(a.mcpEndpointURL(), "已复制 MCP HTTP 地址")
				}
				if ui.Button(c.Key("smcp-copy-stdio"), "").Children(func() {
					ui.Icon(c, iconCopy)
					ui.Text(c, "复制 stdio 配置").SingleLine()
				}).Clicked() {
					a.copyText(a.mcpStdioConfigJSON(), "已复制 MCP stdio 客户端配置")
				}
			})
		})
	})
}

func (a *App) viewSettingsAppearance(c *ui.Context, t *ui.Theme, p palette) {
	ui.Text(c, "外观与数据").FontSize(16).Bold()

	card(c, p, func() {
		ui.Column(c).Gap(8).Children(func() {
			ui.Text(c, "界面主题").FontSize(12).TextColor(t.TextMuted)
			ui.Row(c).Padding(3).Radius(9).Background(p.pillBg).Border(1, p.border).Gap(3).Children(func() {
				for _, opt := range []struct {
					mode  config.ThemeMode
					label string
				}{
					{config.ThemeSystem, "跟随系统"},
					{config.ThemeDark, "深色"},
					{config.ThemeLight, "浅色"},
				} {
					active := a.cfg.Theme == opt.mode
					btn := ui.ButtonBase(c.Key("s-theme-"+string(opt.mode))).
						Grow(1).Padding(7, 10).Radius(6).Center().Cursor(ui.CursorPointer)
					if active {
						btn.Background(p.card).TextColor(t.Text).
							Shadow(0, 1, 2, 0, ui.RGBA(0, 0, 0, 0.08))
					} else {
						btn.TextColor(t.TextMuted)
					}
					if btn.Children(func() {
						txt := ui.Text(c, opt.label).FontSize(12).SingleLine()
						if active {
							txt.Bold()
						}
					}).Clicked() {
						a.cfg.Theme = opt.mode
						mode := opt.mode
						a.saveConfig()
						go func() {
							a.onMain(func() {
								applyThemePreference(mode)
								a.invalidate()
							})
						}()
					}
				}
			})
		})

		ui.Divider(c)

		ui.Column(c).Gap(8).Children(func() {
			ui.Text(c, "配置文件").FontSize(12).TextColor(t.TextMuted)
			ui.Row(c).Padding(8, 10).Radius(8).Background(p.cardInset).Border(1, p.border).AlignItems(ui.Center).Gap(8).Children(func() {
				ui.Text(c, a.configPath).FontSize(11).TextColor(t.TextMuted).Grow(1).SingleLine()
				if ui.Button(c.Key("s-open-cfg"), "").Children(func() {
					ui.Icon(c, iconFolder)
					ui.Text(c, "打开目录").SingleLine()
				}).Clicked() {
					a.openConfigDir()
				}
			})
		})
	})
}

func (a *App) viewSettingsAbout(c *ui.Context, t *ui.Theme, p palette) {
	ui.Text(c, "关于").FontSize(16).Bold()

	card(c, p, func() {
		ui.Row(c).AlignItems(ui.Center).Gap(12).Children(func() {
			ui.Image(c, brandIcon).Size(40, 40)
			ui.Column(c).Grow(1).Gap(3).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
					ui.Text(c, "Kurumi").FontSize(15).Bold().SingleLine()
					ui.Badge(c, appVersionLabel()).Background(p.gold.Alpha(0.12)).TextColor(p.gold)
				})
				ui.Text(c, "Windows 子会话后台运行管理器").
					FontSize(12).TextColor(t.TextMuted).SingleLine()
			})
		})

		ui.Divider(c)

		a.aboutInfoRow(c, t, "版本", appVersionLabel())
		a.aboutInfoRow(c, t, "协议", appLicense+" License")
		a.aboutInfoRow(c, t, "版权", appCopyright)
		a.aboutLinkRow(c, t, "仓库", appRepoURL, appRepoURL)
	})
}

func (a *App) aboutInfoRow(c *ui.Context, t *ui.Theme, label, value string) {
	ui.Row(c).AlignItems(ui.Center).Gap(12).Children(func() {
		ui.Text(c, label).FontSize(12).TextColor(t.TextMuted).SingleLine()
		ui.Spacer(c)
		ui.Text(c, value).FontSize(12).SingleLine()
	})
}

func (a *App) aboutLinkRow(c *ui.Context, t *ui.Theme, label, text, url string) {
	ui.Row(c).AlignItems(ui.Center).Gap(12).Children(func() {
		ui.Text(c, label).FontSize(12).TextColor(t.TextMuted).SingleLine()
		ui.Spacer(c)
		ui.Link(c, text, url).FontSize(12).SingleLine()
	})
}

func (a *App) settingsSwitchRow(c *ui.Context, key, title string, val *bool) {
	ui.Row(c.Key(key)).AlignItems(ui.Center).Gap(12).Children(func() {
		ui.Text(c, title).FontSize(13).Grow(1)
		if ui.Switch(c.Key(key+"-sw"), val).Label(title).Changed() {
			a.saveConfig()
			a.invalidate()
		}
	})
}

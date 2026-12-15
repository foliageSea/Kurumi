//go:build windows

package app

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo"

	"kurumi/resources"
)

func (a *App) setupTray() {
	tray, err := mygo.NewTray(mygo.TrayOptions{
		Icon:    resources.SmallIconPNG,
		ToolTip: "Kurumi — Windows 子会话后台管理",
	})
	if err != nil {
		a.addLog("WARN", fmt.Sprintf("创建系统托盘失败: %v", err))
		return
	}
	a.tray = tray

	menu := mygo.NewMenu([]*mygo.MenuItem{
		{
			Label: "打开主控台",
			Click: func(*mygo.MenuItem, *mygo.Window) {
				a.showConsole()
			},
		},
		{
			Label: "偏好设置",
			Click: func(*mygo.MenuItem, *mygo.Window) {
				a.showConsole()
				a.openSettings("")
			},
		},
		mygo.Separator(),
		{
			Label: "启动子会话",
			Click: func(*mygo.MenuItem, *mygo.Window) {
				a.startChildSession()
			},
		},
		{
			Label: "显示 / 隐藏子会话画面（老板键）",
			Click: func(*mygo.MenuItem, *mygo.Window) {
				a.toggleChildWindow()
			},
		},
		{
			Label: "锁定 / 释放 3D 相对视角",
			Click: func(*mygo.MenuItem, *mygo.Window) {
				a.toggleMouseLock()
			},
		},
		{
			Label: "断开子会话",
			Click: func(*mygo.MenuItem, *mygo.Window) {
				a.stopChildSession(false)
			},
		},
		mygo.Separator(),
		{
			Label: "退出 Kurumi",
			Click: func(*mygo.MenuItem, *mygo.Window) {
				a.quitting.Store(true)
				mygo.App.Quit()
			},
		},
	})

	a.tray.SetMenu(menu)
	a.tray.OnClick(func() {
		a.toggleConsole()
	})
	a.addLog("INFO", "系统托盘已就绪，单击可呼出或隐藏主控台")
}

func (a *App) applyGlobalHotkeys() {
	mygo.GlobalShortcut.UnregisterAll()
	a.bossKeyStatus = "未启用"
	a.consoleKeyStatus = "未启用"
	a.mouseKeyStatus = "未启用"

	if !a.cfg.EnableGlobalHotkeys {
		a.addLog("INFO", "全局快捷键已关闭")
		return
	}

	bossKey := strings.TrimSpace(a.cfg.BossKeyShortcut)
	if bossKey != "" {
		if err := mygo.GlobalShortcut.Register(bossKey, func() {
			a.toggleChildWindow()
		}); err != nil {
			a.bossKeyStatus = fmt.Sprintf("注册失败（%v）", err)
			a.addLog("WARN", fmt.Sprintf("老板键 [%s] 注册失败: %v", bossKey, err))
		} else {
			a.bossKeyStatus = fmt.Sprintf("已激活 (%s)", bossKey)
			a.addLog("INFO", fmt.Sprintf("已注册老板键 [%s]：一键显示/隐藏子会话", bossKey))
		}
	}

	consoleKey := strings.TrimSpace(a.cfg.ShowConsoleShortcut)
	if consoleKey != "" {
		if strings.EqualFold(consoleKey, bossKey) {
			a.consoleKeyStatus = "与老板键冲突，已跳过"
			a.addLog("WARN", "主控台快捷键与老板键相同，已跳过注册")
		} else if err := mygo.GlobalShortcut.Register(consoleKey, func() {
			a.toggleConsole()
		}); err != nil {
			a.consoleKeyStatus = fmt.Sprintf("注册失败（%v）", err)
			a.addLog("WARN", fmt.Sprintf("主控台快捷键 [%s] 注册失败: %v", consoleKey, err))
		} else {
			a.consoleKeyStatus = fmt.Sprintf("已激活 (%s)", consoleKey)
			a.addLog("INFO", fmt.Sprintf("已注册主控台快捷键 [%s]", consoleKey))
		}
	}

	mouseKey := strings.TrimSpace(a.cfg.MouseLockShortcut)
	if a.cfg.GameMouseEnabled && mouseKey != "" {
		if strings.EqualFold(mouseKey, bossKey) || strings.EqualFold(mouseKey, consoleKey) {
			a.mouseKeyStatus = "与其他热键冲突"
			a.addLog("WARN", fmt.Sprintf("3D 视角热键 [%s] 与其他热键冲突，已跳过", mouseKey))
		} else if err := mygo.GlobalShortcut.Register(mouseKey, func() {
			a.toggleMouseLock()
		}); err != nil {
			a.mouseKeyStatus = fmt.Sprintf("注册失败（%v）", err)
			a.addLog("WARN", fmt.Sprintf("3D 视角热键 [%s] 注册失败: %v", mouseKey, err))
		} else {
			a.mouseKeyStatus = fmt.Sprintf("已激活 (%s)", mouseKey)
			a.addLog("INFO", fmt.Sprintf("已注册 3D 视角热键 [%s]", mouseKey))
		}
	}
}

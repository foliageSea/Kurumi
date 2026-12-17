//go:build windows

package app

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"kurumi/internal/childsession"
	"kurumi/internal/rdphost"
)

const (
	leanStartupLimit = 60 * time.Second
	leanStartupGrace = 15 * time.Second
)

func (a *App) recoverLeanStartup() {
	if a.configPath == "" {
		return
	}
	recovered, err := childsession.RecoverLeanStartup(filepath.Dir(a.configPath))
	if err != nil {
		a.addLog("WARN", fmt.Sprintf("精简启动恢复未完成: %v", err))
		a.queueToast("精简启动恢复未完成", "请查看日志；恢复记录已保留。", "error")
	} else if recovered {
		a.addLog("INFO", "已处理上次精简启动留下的恢复记录")
	}
}

func (a *App) beginLeanStartup() {
	if !a.cfg.LeanStartup || a.cfg.LeanStartupItems == "" || a.leanStartup != nil {
		return
	}
	if a.configPath == "" {
		a.addLog("WARN", "未执行精简启动：找不到恢复记录保存目录")
		return
	}
	// Disconnected sessions also have an ID. Never change startup settings for a reconnect.
	_, exists, err := childsession.GetChildSessionID()
	if err != nil {
		a.addLog("WARN", fmt.Sprintf("无法确认是否为新会话，按普通模式启动: %v", err))
		return
	}
	if exists {
		return
	}
	guard, err := childsession.BeginLeanStartup(filepath.Dir(a.configPath), a.cfg.LeanStartupItems)
	if err != nil {
		a.addLog("WARN", fmt.Sprintf("精简启动未执行，按普通模式启动: %v", err))
		a.queueToast("将按普通模式启动", "精简启动未执行，请查看日志。", "error")
		return
	}
	if guard != nil {
		a.leanStartup = guard
		a.leanDeadline = time.Now().Add(leanStartupLimit)
		a.addLog("INFO", fmt.Sprintf("精简启动：已临时暂停 %d 个用户自启项", guard.Count))
	} else {
		a.addLog("INFO", "精简启动：没有需要暂停的已选自启项")
	}
}

func (a *App) pollLeanStartup(now time.Time) {
	if a.leanStartup == nil {
		return
	}
	// Use the current host snapshot, not an asynchronously delivered state notification.
	a.leanDeadline = leanStartupDeadline(a.host.Snapshot().State, now, a.leanDeadline)
	if !now.Before(a.leanDeadline) {
		a.finishLeanStartup()
	}
}

func leanStartupDeadline(state rdphost.State, now, deadline time.Time) time.Time {
	switch state {
	case rdphost.StateStopped, rdphost.StateError, rdphost.StateDisconnecting:
		return now
	case rdphost.StateConnected:
		// Transport connectivity can precede Explorer reading the startup settings.
		if grace := now.Add(leanStartupGrace); grace.Before(deadline) {
			return grace
		}
	}
	return deadline
}

func (a *App) finishLeanStartup() {
	if a.leanStartup == nil {
		return
	}
	guard := a.leanStartup
	a.leanStartup = nil
	if err := guard.Restore(); err != nil {
		a.addLog("WARN", fmt.Sprintf("自启项恢复未完成，已保留恢复记录: %v", err))
		a.queueToast("自启项恢复未完成", "下次打开 Kurumi 时将重试；详情请查看日志。", "error")
	} else {
		a.addLog("INFO", "精简启动结束，用户自启设置已恢复")
	}
}

func (a *App) refreshLeanItems() {
	a.leanItems, a.leanListErr = childsession.ListStartupItems()
}

func (a *App) viewLeanStartup(c *ui.Context, t *ui.Theme, p palette) {
	card(c, p, func() {
		ui.Row(c).AlignItems(ui.Center).Gap(12).Children(func() {
			ui.Text(c, "精简启动").FontSize(13).Grow(1)
			if ui.Switch(c.Key("lean-startup"), &a.cfg.LeanStartup).Label("精简启动").Changed() {
				if a.cfg.LeanStartup {
					a.refreshLeanItems()
				} else {
					a.finishLeanStartup()
				}
				a.saveConfig()
				a.invalidate()
			}
		})
		ui.Text(c, "仅在新建子会话时暂停勾选的自启项，稍后恢复；同一用户下的其他会话也会短暂受影响。").FontSize(12).TextColor(t.TextMuted)
		if !a.cfg.LeanStartup {
			return
		}
		if ui.Button(c.Key("lean-refresh"), "刷新自启项").Clicked() {
			a.refreshLeanItems()
			a.invalidate()
		}
		if a.leanListErr != nil {
			ui.Textf(c, "读取自启项失败：%v", a.leanListErr).FontSize(12).TextColor(t.TextMuted)
		} else if len(a.leanItems) == 0 {
			ui.Text(c, "没有找到可选的当前用户自启项。").FontSize(12).TextColor(t.TextMuted)
		}
		for _, item := range a.leanItems {
			selected := slices.ContainsFunc(strings.Split(a.cfg.LeanStartupItems, "\n"), func(id string) bool {
				return strings.EqualFold(id, item.ID)
			})
			label := fmt.Sprintf("%s（%s）", item.Name, item.Group)
			ui.Row(c.Key("lean-item-" + item.ID)).AlignItems(ui.Center).Gap(10).Children(func() {
				ui.Text(c, label).FontSize(12).Grow(1)
				if ui.Switch(c.Key("lean-select-"+item.ID), &selected).Label(label).Changed() {
					a.cfg.LeanStartupItems = updateLeanSelection(a.cfg.LeanStartupItems, item.ID, selected)
					a.saveConfig()
					a.invalidate()
				}
			})
		}
	})
}

func updateLeanSelection(current, id string, selected bool) string {
	ids := strings.Split(current, "\n")
	ids = slices.DeleteFunc(ids, func(saved string) bool { return saved == "" || strings.EqualFold(saved, id) })
	if selected {
		ids = append(ids, id)
	}
	return strings.Join(ids, "\n")
}

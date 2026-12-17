//go:build windows

package app

import (
	"fmt"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"kurumi/internal/childsession"
	"kurumi/internal/history"
)

const settingsTabHistory = "history"

// Keep the pending action local to this pane. Navigating away cancels it.
type historyConfirmation struct {
	open                   bool
	title, message, action string
	apply                  func()
}

func (d *historyConfirmation) ask(title, message, action string, apply func()) {
	*d = historyConfirmation{true, title, message, action, apply}
}

func (d *historyConfirmation) show(c *ui.Context) {
	if !d.open {
		return
	}
	choice := ui.AlertDialogWith(c, &d.open, d.title, d.message, ui.AlertButton{Label: "取消"}, ui.AlertButton{Label: d.action, Destructive: true})
	if choice == 1 {
		d.apply()
	}
	if !d.open {
		*d = historyConfirmation{}
	}
}

func (a *App) viewSettingsHistory(c *ui.Context, t *ui.Theme, p palette) {
	heading := ui.Row(c.Key("history-heading")).FillWidth().AlignItems(ui.Center).Gap(8)
	confirm := ui.Local(heading, "confirm", func() historyConfirmation {
		a.refreshHistoryStats()
		return historyConfirmation{}
	})
	heading.Children(func() {
		ui.Text(c, "操作记录").FontSize(16).Bold()
		message := a.historyErr
		if a.history != nil {
			if err := a.history.Err(); err != nil {
				message = err.Error()
			}
		}
		ui.Text(c, a.historyStatus()).FontSize(11).TextColor(t.TextMuted).Grow(1).SingleLine().Tooltip(message)
		if ui.Button(c.Key("history-refresh"), "").Label("刷新统计").Tooltip("刷新统计").Disabled(a.history == nil).Size(28, 28).Padding(0).Center().Children(func() { ui.Icon(c, iconRefresh).FontSize(14) }).Clicked() {
			a.refreshHistoryStats()
		}
	})

	cfg := &a.cfg
	card(c, p, func() {
		a.settingsSwitchRow(c, "save-history", "保存操作历史", &cfg.HistoryEnabled)
		ui.Row(c).FillWidth().Gap(12).Children(func() {
			a.historyLimit(c, t, confirm, "记录保留时间", &cfg.HistoryDays, "天", []int{1, 3, 7, 15, 30, 90, 0})
			a.historyLimit(c, t, confirm, "最大记录数", &cfg.HistoryMaxRows, "条", []int{1000, 5000, 10000, 50000, 100000, 200000, 500000})
		})
		ui.Divider(c)
		ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Text(c, "保存历史截图").FontSize(13)
			ui.Text(c, "仅随历史写入，画面可能含隐私").FontSize(11).TextColor(t.TextMuted).Grow(1)
			if ui.Switch(c.Key("save-screenshots"), &cfg.HistoryScreenshots).Label("保存历史截图").Disabled(!cfg.HistoryEnabled).Changed() {
				a.saveConfig()
				a.invalidate()
			}
		})
		ui.Row(c).FillWidth().Gap(12).Children(func() {
			a.historyLimit(c, t, confirm, "截图保留时间", &cfg.HistoryImageDays, "天", []int{1, 3, 7, 15, 30})
			a.historyLimit(c, t, confirm, "截图容量上限", &cfg.HistoryImageMB, "MB", []int{128, 256, 512, 1024, 2048, 5120})
		})
	})

	stats := a.historyStats
	card(c, p, func() {
		ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Textf(c, "记录 %d 条 · %s", stats.Records, childsession.FormatBytes(uint64(stats.DBBytes))).FontSize(12)
			ui.Spacer(c)
			ui.Textf(c, "截图 %d 张 · %s", stats.Images, childsession.FormatBytes(uint64(stats.ImageBytes))).FontSize(12)
		})
		ui.Progress(c, min(1.0, float64(stats.ImageBytes)/float64(int64(cfg.HistoryImageMB)<<20))).Label("截图空间用量").FillWidth()
		ui.Row(c).Gap(8).Children(func() {
			if ui.Button(c.Key("history-folder"), "打开目录").Tooltip(a.historyDir).Disabled(a.historyDir == "").Clicked() {
				if err := mygo.Shell.OpenPath(a.historyDir); err != nil {
					c.AddToast(ui.Toast{Title: "无法打开历史目录", Description: err.Error(), Type: "error"})
				}
			}
			ui.Spacer(c)
			if ui.Button(c.Key("history-clear-images"), "清理截图").Disabled(a.history == nil).Clicked() {
				confirm.ask("清理全部历史截图？", "所有运行批次的本地截图将被删除，操作记录仍会保留。此操作无法撤销。", "删除截图", func() { a.clearHistory(history.Filter{}, true) })
			}
			if ui.Button(c.Key("history-clear-all"), "清空全部历史").Disabled(a.history == nil).Clicked() {
				confirm.ask("清空全部历史？", "删除所有运行批次的操作记录及截图，包括本次运行。此操作无法撤销。", "全部删除", func() { a.clearHistory(history.Filter{}, false) })
			}
		})
	})
	confirm.show(c)
}

func (a *App) historyLimit(c *ui.Context, t *ui.Theme, d *historyConfirmation, title string, value *int, unit string, choices []int) {
	labels := make([]string, len(choices))
	current := fmt.Sprintf("%d %s", *value, unit)
	for i, v := range choices {
		labels[i] = fmt.Sprintf("%d %s", v, unit)
		if v == 0 {
			labels[i] = "不限天数"
		}
		if v == *value {
			current = labels[i]
		}
	}
	ui.Column(c.Key(title)).Grow(1).Gap(4).Children(func() {
		ui.Text(c, title).FontSize(12).TextColor(t.TextMuted)
		if !ui.Select(c.Key(title+"-select"), &current, labels).Label(title).FillWidth().Changed() {
			return
		}
		for i, label := range labels {
			if current != label {
				continue
			}
			next := choices[i]
			apply := func() { *value = next; a.saveConfig(); a.invalidate() }
			if next > 0 && (*value == 0 || next < *value) {
				d.ask("缩减"+title+"？", "改为 "+label+" 后，超出限制的历史数据将被自动清理，无法恢复。", "确认调整", apply)
			} else {
				apply()
			}
			return
		}
	})
}

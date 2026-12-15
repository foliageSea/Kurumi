//go:build windows

package app

import (
	"fmt"

	"github.com/egoist/mygo/ui"

	"kurumi/internal/childsession"
)

func (a *App) viewProcesses(c *ui.Context, t *ui.Theme, p palette) {
	sid, isChild := a.activeMonitorSessionID()
	filtered := a.filteredProcesses()

	if a.selectedProcIdx >= len(filtered) {
		a.selectedProcIdx = len(filtered) - 1
	}

	ui.Column(c).Fill().Padding(18, 22).Gap(12).Children(func() {
		// Compact toolbar with KPI badges + search + refresh.
		ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
			ui.TextInput(c.Key("proc-search"), &a.procQuery).
				Placeholder("搜索进程名、PID 或路径...").
				Grow(1)

			if sid > 0 {
				sessionTag := fmt.Sprintf("主会话 #%d", sid)
				if isChild {
					sessionTag = fmt.Sprintf("子会话 #%d", sid)
				}
				telemetryChip(c, p, t, sessionTag)
				telemetryChip(c, p, t, fmt.Sprintf("%d 进程", len(filtered)))
				telemetryChip(c, p, t, childsession.FormatBytes(a.procTotalMemBytes))
			}

			ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
				ui.Text(c, "自动刷新").FontSize(12).TextColor(t.TextMuted)
				if ui.Switch(c.Key("proc-auto"), &a.cfg.ProcessAutoRefresh).Label("自动刷新").Changed() {
					a.saveConfig()
				}
			})

			if !a.env.HasActiveChildSession {
				ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
					ui.Text(c, "主会话").FontSize(12).TextColor(t.TextMuted)
					if ui.Switch(c.Key("proc-host"), &a.procInspectHost).Label("主会话").Changed() {
						a.selectedProcIdx = -1
						a.refreshProcessesAsync()
					}
				})
			}

			if ui.Button(c.Key("proc-refresh"), "").Disabled(a.procLoading).Children(func() {
				ui.Icon(c, iconRefresh)
				ui.Text(c, "刷新").SingleLine()
			}).Clicked() {
				a.refreshProcessesAsync()
			}
		})

		if a.procErr != "" {
			ui.Row(c).Padding(8, 12).Radius(8).Background(t.Danger.Alpha(0.12)).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, iconAlert).TextColor(t.Danger)
				ui.Text(c, a.procErr).FontSize(12).TextColor(t.Danger)
			})
		}

		if sid == 0 {
			ui.Column(c).Grow(1).FillWidth().Center().Radius(14).Background(p.card).Border(1, p.border).Gap(12).Children(func() {
				ui.Icon(c, iconCPU).FontSize(34).TextColor(t.TextMuted)
				ui.Text(c, "暂无活动子会话").FontSize(15).Bold()
				ui.Row(c).Gap(8).Children(func() {
					if ui.PrimaryButton(c.Key("proc-empty-start"), "前往启动").Clicked() {
						a.page = pageDashboard
					}
					if ui.Button(c.Key("proc-empty-host"), "查看主会话").Clicked() {
						a.procInspectHost = true
						a.refreshProcessesAsync()
					}
				})
			})
			return
		}

		cols := []ui.TableColumn{
			{Title: "进程名", Width: 200, Sortable: true},
			{Title: "PID", Width: 74, Align: ui.End, Sortable: true},
			{Title: "内存", Width: 94, Align: ui.End, Sortable: true},
			{Title: "线程", Width: 62, Align: ui.End, Sortable: true},
			{Title: "运行时间", Width: 84, Align: ui.End},
			{Title: "路径"},
		}
		a.procList.Selected = &a.selectedProcIdx
		a.procList.Sort = &a.procSort
		a.procList.RowHeight = 32
		a.procList.Key = func(i int) any {
			if i >= 0 && i < len(filtered) {
				return filtered[i].PID
			}
			return i
		}

		ui.Column(c).Grow(1).FillWidth().Radius(12).Background(p.card).Border(1, p.border).Clip().Children(func() {
			ui.Table(c.Key("proc-table"), &a.procList, cols, len(filtered), func(row, col int) {
				pr := filtered[row]
				switch col {
				case 0:
					ui.Text(c, pr.Name).SingleLine()
				case 1:
					ui.Textf(c, "%d", pr.PID).SingleLine()
				case 2:
					ui.Text(c, childsession.FormatBytes(pr.MemoryBytes)).SingleLine()
				case 3:
					ui.Textf(c, "%d", pr.ThreadCount).SingleLine()
				case 4:
					ui.Text(c, childsession.FormatUptime(pr.StartTime)).SingleLine()
				case 5:
					pathText := pr.ExePath
					if pathText == "" {
						pathText = "-"
					}
					ui.Text(c, pathText).SingleLine()
				}
			}).Grow(1)
		})

		var selected *childsession.ProcessInfo
		if a.selectedProcIdx >= 0 && a.selectedProcIdx < len(filtered) {
			pr := filtered[a.selectedProcIdx]
			selected = &pr
		}

		if selected != nil {
			ui.Row(c).Padding(10, 14).Radius(10).Background(p.card).Border(1, p.border).AlignItems(ui.Center).Gap(10).Children(func() {
				ui.Column(c).Grow(1).Gap(2).Children(func() {
					ui.Textf(c, "%s · PID %d · %s", selected.Name, selected.PID, childsession.FormatBytes(selected.MemoryBytes)).
						FontSize(13).Bold().SingleLine()
					if selected.ExePath != "" {
						ui.Text(c, selected.ExePath).FontSize(11).TextColor(t.TextMuted).SingleLine()
					}
				})

				if selected.ExePath != "" {
					if ui.Button(c.Key("proc-copy"), "").Children(func() {
						ui.Icon(c, iconCopy)
						ui.Text(c, "复制路径").SingleLine()
					}).Clicked() {
						a.copyText(selected.ExePath, "已复制路径")
					}
				}

				if ui.Button(c.Key("proc-kill"), "").TextColor(t.Danger).Children(func() {
					ui.Icon(c, iconTrash)
					ui.Text(c, "结束进程").SingleLine()
				}).Clicked() {
					a.killProcess(*selected, false)
				}

				if ui.Button(c.Key("proc-kill-tree"), "").TextColor(t.Danger).Children(func() {
					ui.Icon(c, iconPower)
					ui.Text(c, "结束进程树").SingleLine()
				}).Clicked() {
					a.killProcess(*selected, true)
				}
			})
		}
	})
}

//go:build windows

package app

import (
	"fmt"
	"math"
	"strings"

	"github.com/egoist/mygo/ui"
)

func (a *App) viewLogs(c *ui.Context, t *ui.Theme, p palette) {
	filtered := make([]logEntry, 0, len(a.logs))
	for _, entry := range a.logs {
		if a.logLevelFilter != "" && entry.Level != a.logLevelFilter {
			continue
		}
		filtered = append(filtered, entry)
	}

	ui.Column(c).Fill().Padding(18, 22).Gap(12).Children(func() {
		// Filter chips + actions toolbar.
		ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Row(c).Padding(3).Radius(9).Background(p.pillBg).Border(1, p.border).Gap(2).Children(func() {
				for _, opt := range []struct{ key, label string }{
					{"", "全部"},
					{"INFO", "INFO"},
					{"WARN", "WARN"},
					{"ERROR", "ERROR"},
				} {
					active := a.logLevelFilter == opt.key
					btn := ui.ButtonBase(c.Key("log-flt-"+opt.label)).
						Padding(4, 10).Radius(6).Cursor(ui.CursorPointer)
					if active {
						btn.Background(p.card).TextColor(t.Text)
					} else {
						btn.TextColor(t.TextMuted)
					}
					if btn.Children(func() {
						ui.Text(c, opt.label).FontSize(11).SingleLine()
					}).Clicked() {
						a.logLevelFilter = opt.key
					}
				}
			})

			ui.Spacer(c)

			if ui.Button(c.Key("log-copy"), "").Disabled(len(filtered) == 0).Children(func() {
				ui.Icon(c, iconCopy)
				ui.Text(c, "复制").SingleLine()
			}).Clicked() {
				var sb strings.Builder
				for _, entry := range filtered {
					fmt.Fprintf(&sb, "[%s] [%s] %s\n", entry.Time, entry.Level, entry.Text)
				}
				a.copyText(sb.String(), "已复制日志")
			}
			if ui.Button(c.Key("log-clear"), "").Disabled(len(a.logs) == 0).Children(func() {
				ui.Icon(c, iconTrash)
				ui.Text(c, "清空").SingleLine()
			}).Clicked() {
				a.logs = nil
			}
		})

		if a.logScroll.Y >= a.logScroll.MaxY-8 {
			a.logScroll.Y = math.MaxFloat32
		}

		ui.Column(c).Grow(1).FillWidth().Radius(12).Background(p.card).Border(1, p.border).Clip().Children(func() {
			if len(filtered) == 0 {
				ui.Column(c).Fill().Center().Children(func() {
					ui.Text(c, "暂无日志").FontSize(13).TextColor(t.TextMuted)
				})
				return
			}

			ui.Scroll(c).TrackScroll(&a.logScroll).Grow(1).Padding(12, 14).Gap(6).Children(func() {
				for i, entry := range filtered {
					ui.Row(c.Key(i)).AlignItems(ui.Center).Gap(10).Padding(4, 6).Radius(6).Children(func() {
						ui.Text(c, entry.Time).FontSize(11).TextColor(t.TextMuted).Width(58).SingleLine()

						lvlColor := p.accentInk
						switch entry.Level {
						case "WARN":
							lvlColor = t.Warning
						case "ERROR":
							lvlColor = t.Danger
						}
						ui.Badge(c, entry.Level).Background(lvlColor.Alpha(0.15)).TextColor(lvlColor)
						ui.Text(c, entry.Text).FontSize(12).Grow(1)
					})
				}
			})
		})
	})
}

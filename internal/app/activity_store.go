//go:build windows

package app

import (
	"log"
	"os"
	"path/filepath"
	"time"

	"kurumi/internal/history"
)

func (a *App) historyOptions() history.Options {
	c := a.cfg
	return history.Options{Enabled: c.HistoryEnabled, Screenshots: c.HistoryScreenshots, Days: c.HistoryDays, MaxRows: c.HistoryMaxRows, ImageDays: c.HistoryImageDays, ImageMB: c.HistoryImageMB}
}

func (a *App) initHistory() {
	base, err := os.UserCacheDir() // LocalAppData on Windows, not the roaming profile.
	if err != nil || !filepath.IsAbs(base) {
		a.historyErr = "无法定位本地应用数据目录"
		return
	}
	a.historyDir = filepath.Join(base, "Kurumi", "history")
	a.appliedHistory = a.historyOptions()
	store, err := history.Open(a.historyDir, appVersion(), a.appliedHistory)
	if err != nil {
		a.historyErr = err.Error()
		return
	}
	a.history = store
	a.mcpSrv.ObserveOperations(store.Record)
}

func (a *App) closeHistory() {
	if a.history == nil {
		return
	}
	a.mcpSrv.ObserveOperations(nil)
	done := make(chan error, 1)
	go func() { done <- a.history.Close() }()
	select {
	case err := <-done:
		if err != nil {
			log.Printf("操作记录退出时写入失败: %v", err)
		}
	case <-time.After(4 * time.Second):
		log.Print("操作记录退出时写入超时")
	}
}

func (a *App) applyHistoryOptions() {
	opts := a.historyOptions()
	if a.history == nil || opts == a.appliedHistory {
		return
	}
	a.appliedHistory = opts
	a.history.Configure(opts)
	a.historyRevision++
	a.refreshHistoryStats()
}

func (a *App) historyStatus() string {
	switch {
	case a.history == nil:
		return "仅内存 · 存储不可用"
	case !a.cfg.HistoryEnabled:
		return "仅内存"
	case a.history.Err() != nil:
		return "保存异常 · 请检查设置"
	case a.cfg.HistoryScreenshots:
		return "本地记录 + 截图"
	default:
		return "本地记录 · 截图仅内存"
	}
}

func (a *App) refreshHistoryStats() {
	if a.history == nil {
		return
	}
	a.statsRequest++
	request := a.statsRequest
	go func() {
		stats, err := a.history.Stats()
		a.onMain(func() {
			if request != a.statsRequest {
				return
			}
			if err != nil {
				a.historyErr = err.Error()
			} else {
				a.historyStats = stats
				a.historyErr = ""
			}
			a.invalidate()
		})
	}()
}

// Clear confirmations always target a run, time interval or all records. Do not
// broaden future text/category filters to a whole live timeline by accident.
func (a *App) clearHistory(f history.Filter, imagesOnly bool) {
	if f.Category != "" || f.Query != "" || f.Before != 0 || f.After != 0 {
		a.queueToast("无法清理", "请选择日期或运行批次", "error")
		return
	}
	if a.history == nil {
		if a.mcpSrv != nil {
			a.mcpSrv.ClearRange(f.From, f.To, imagesOnly, nil)
		}
		a.historyRevision++
		a.invalidate()
		return
	}
	var done <-chan error
	submit := func() bool {
		done = a.history.QueueClear(f, imagesOnly)
		// A full or closed writer reports rejection immediately. Preserve live
		// calls and their completion callbacks if the request was rejected.
		select {
		case err := <-done:
			ready := make(chan error, 1)
			ready <- err
			done = ready
			return err == nil
		default:
			return true
		}
	}
	if a.mcpSrv != nil && (f.RunID == "" || f.RunID == a.history.RunID()) {
		a.mcpSrv.ClearRange(f.From, f.To, imagesOnly, submit)
	} else {
		submit()
	}
	a.invalidate()
	go func() {
		err := <-done
		a.onMain(func() {
			a.historyRevision++
			if err != nil {
				a.addLog("WARN", "历史清理失败: "+err.Error())
				a.queueToast("本地历史清理失败", err.Error(), "error")
			} else {
				a.queueToast("历史清理完成", "", "")
			}
			a.refreshHistoryStats()
			a.invalidate()
		})
	}()
}

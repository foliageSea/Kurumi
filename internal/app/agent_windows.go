package app

import (
	"time"

	"kurumi/internal/inputbridge"
	"kurumi/internal/rdphost"
)

type agentRetryState struct {
	busy  bool
	next  time.Time
	delay time.Duration
}

func (r *agentRetryState) begin(now time.Time, needed, manual bool) bool {
	if !needed {
		r.next = time.Time{}
		r.delay = 0
		return false
	}
	if r.busy || (!manual && now.Before(r.next)) {
		return false
	}
	r.busy = true
	r.delay = min(60*time.Second, max(5*time.Second, 2*r.delay))
	r.next = now.Add(r.delay)
	return true
}

// Called only on the UI thread. Never enable MCP or change its permissions here.
func (a *App) ensureAgent(manual bool) {
	enabled := a.mcpActivity.Running && !a.mcpActivity.Paused || a.cfg.GameMouseEnabled || a.cfg.AutoStartInputAgent
	needed := a.hostSnap.State == rdphost.StateConnected && a.logoffSID == 0 && (manual || enabled) && (!a.ctrlConnected || !a.agentConnected)
	if !a.agentRetry.begin(time.Now(), needed, manual) {
		return
	}
	a.invalidate()
	go func() {
		err := inputbridge.LaunchChildAgent()
		a.onMain(func() {
			a.agentRetry.busy = false
			if a.hostSnap.State == rdphost.StateConnected && (!a.ctrlConnected || !a.agentConnected) {
				if err != nil {
					a.addLog("WARN", err.Error())
					if manual {
						a.queueToast("代理连接未完成", err.Error(), "error")
					}
				} else {
					a.addLog("INFO", "已请求启动子会话代理，等待连接")
				}
			}
			a.invalidate()
		})
	}()
}

//go:build windows

package app

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"kurumi/internal/childsession"
	"kurumi/internal/mcpserver"
)

type appMCPBackend struct {
	app *App
}

func (a *App) callMainSync(ctx context.Context, fn func() error) error {
	if a.win == nil || a.quitting.Load() {
		return fmt.Errorf("Kurumi 主窗口未就绪")
	}
	resCh := make(chan error, 1)
	a.onMain(func() {
		resCh <- fn()
	})
	select {
	case err := <-resCh:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (b *appMCPBackend) SessionStatus(ctx context.Context) (mcpserver.SessionStatus, error) {
	var st mcpserver.SessionStatus
	err := b.app.callMainSync(ctx, func() error {
		a := b.app
		st = mcpserver.SessionStatus{
			Running:            a.host != nil && a.host.IsRunning(),
			State:              a.hostSnap.State.String(),
			Visible:            a.hostSnap.Visible,
			ChildSessionID:     a.env.ChildSessionID,
			DesktopWidth:       a.cfg.DesktopWidth,
			DesktopHeight:      a.cfg.DesktopHeight,
			ScalePct:           a.hostSnap.ScalePct,
			InputAgentOnline:   a.agentConnected,
			ControlAgentOnline: a.ctrlConnected,
		}
		if st.ScalePct == 0 {
			st.ScalePct = 100
		}
		return nil
	})
	return st, err
}

func (b *appMCPBackend) StartSession(ctx context.Context) error {
	return b.app.callMainSync(ctx, func() error {
		a := b.app
		if a.logoffSID != 0 {
			return fmt.Errorf("会话 #%d 正在注销，请等待释放后再试", a.logoffSID)
		}
		if a.host != nil && a.host.IsRunning() {
			return nil
		}
		if !a.env.EditionSupported {
			return fmt.Errorf("当前 Windows 版本不支持子会话（需要专业版/企业版/Server）")
		}
		if !a.env.ChildSessionsEnabled {
			return fmt.Errorf("系统尚未启用 Windows 子会话，请先在主控台点击「一键开启子会话」")
		}
		a.startChildSession()
		return nil
	})
}

func (b *appMCPBackend) StopSession(ctx context.Context, logoff bool) error {
	return b.app.callMainSync(ctx, func() error {
		a := b.app
		if a.logoffSID != 0 {
			return fmt.Errorf("会话 #%d 正在注销，请等待释放后再试", a.logoffSID)
		}
		if a.host == nil || !a.host.IsRunning() {
			return nil
		}
		a.stopChildSession(logoff)
		return nil
	})
}

func (b *appMCPBackend) SetSessionVisibility(ctx context.Context, visible bool) error {
	return b.app.callMainSync(ctx, func() error {
		a := b.app
		if a.host == nil || !a.host.IsRunning() {
			return fmt.Errorf("子会话尚未启动")
		}
		if visible {
			a.host.Show()
		} else {
			a.host.Hide()
		}
		a.invalidate()
		return nil
	})
}

func (b *appMCPBackend) ListProcesses(ctx context.Context, query string) ([]mcpserver.ProcessEntry, error) {
	var sid uint32
	if err := b.app.callMainSync(ctx, func() error {
		if b.app.env.HasActiveChildSession && b.app.env.ChildSessionID > 0 {
			sid = b.app.env.ChildSessionID
		}
		return nil
	}); err != nil {
		return nil, err
	}
	if sid == 0 {
		return nil, fmt.Errorf("当前没有活动中的 Windows 子会话")
	}
	procs, err := childsession.ListSessionProcesses(sid)
	if err != nil {
		return nil, err
	}
	q := strings.ToLower(strings.TrimSpace(query))
	out := make([]mcpserver.ProcessEntry, 0, len(procs))
	for _, p := range procs {
		if q != "" {
			pidStr := fmt.Sprintf("%d", p.PID)
			if !strings.Contains(strings.ToLower(p.Name), q) && !strings.Contains(pidStr, q) {
				continue
			}
		}
		out = append(out, mcpserver.ProcessEntry{
			PID:         p.PID,
			Name:        p.Name,
			MemoryBytes: p.MemoryBytes,
			MemoryHuman: childsession.FormatBytes(p.MemoryBytes),
			Threads:     p.ThreadCount,
			ExePath:     p.ExePath,
		})
	}
	return out, nil
}

func (b *appMCPBackend) KillProcess(ctx context.Context, pid uint32, tree bool) error {
	var sid uint32
	if err := b.app.callMainSync(ctx, func() error {
		if b.app.env.HasActiveChildSession && b.app.env.ChildSessionID > 0 {
			sid = b.app.env.ChildSessionID
		}
		return nil
	}); err != nil {
		return err
	}
	if sid == 0 {
		return fmt.Errorf("当前没有活动中的 Windows 子会话")
	}

	// Safety guardrail: only allow killing processes that belong to the active child session.
	procs, err := childsession.ListSessionProcesses(sid)
	if err != nil {
		return err
	}
	belongs := false
	for _, p := range procs {
		if p.PID == pid {
			belongs = true
			break
		}
	}
	if !belongs {
		return fmt.Errorf("安全限制：PID %d 不属于当前子会话 #%d，已拒绝终止", pid, sid)
	}
	if tree {
		if _, err := childsession.TerminateProcessTree(sid, pid); err != nil {
			return err
		}
	} else if err := childsession.TerminateProcess(pid); err != nil {
		return err
	}
	b.app.onMain(func() {
		b.app.refreshProcessesAsync()
	})
	return nil
}

func (b *appMCPBackend) CallAgent(ctx context.Context, method string, params any, out any) error {
	if b.app.ctrlBridge == nil {
		return fmt.Errorf("子会话控制通道未初始化")
	}
	return b.app.ctrlBridge.Call(ctx, method, params, out)
}

func (b *appMCPBackend) AllowProcessKill() bool {
	return b.app.mcpAllowKill.Load()
}

func (b *appMCPBackend) AllowAppLaunch() bool {
	return b.app.mcpAllowLaunch.Load()
}

func (b *appMCPBackend) OnToolLog(level, msg string) {
	b.app.onMain(func() {
		b.app.addLog(level, msg)
		b.app.invalidate()
	})
}

func (b *appMCPBackend) OnActivityChange(snap mcpserver.ActivitySnapshot) {
	b.app.onMain(func() {
		b.app.mcpActivity = snap
		b.app.invalidate()
	})
}

// --- App-side MCP management helpers (called on UI main thread) ---

func (a *App) syncMCPPermissions() {
	a.mcpAllowKill.Store(a.cfg.MCPAllowProcessKill)
	a.mcpAllowLaunch.Store(a.cfg.MCPAllowAppLaunch)
}

func (a *App) applyMCPServer() {
	a.syncMCPPermissions()
	if a.mcpSrv == nil {
		return
	}
	if !a.cfg.MCPEnabled {
		_ = a.mcpSrv.Stop()
		a.mcpActivity = a.mcpSrv.Activity()
		a.addLog("INFO", "AI MCP 服务已关闭")
		a.invalidate()
		return
	}
	if err := a.mcpSrv.Start(a.cfg.MCPPort, a.cfg.MCPAuthToken); err != nil {
		a.mcpActivity = a.mcpSrv.Activity()
		a.addLog("ERROR", err.Error())
		a.queueToast("启动 AI MCP 失败", err.Error(), "error")
		a.invalidate()
		return
	}
	a.mcpActivity = a.mcpSrv.Activity()
	a.addLog("INFO", fmt.Sprintf("AI MCP 服务已启动：%s", a.mcpEndpointURL()))
	a.invalidate()
}

func (a *App) toggleMCPPause() {
	if a.mcpSrv == nil {
		return
	}
	next := !a.mcpSrv.IsPaused()
	a.mcpSrv.SetPaused(next)
	a.mcpActivity = a.mcpSrv.Activity()
	if next {
		a.addLog("WARN", "已暂停 AI MCP 操作控制（只读查询仍可用）")
		a.queueToast("已暂停 AI 控制", "所有键鼠与修改类 MCP 工具已拦截", "")
	} else {
		a.addLog("INFO", "已恢复 AI MCP 操作控制")
		a.queueToast("已恢复 AI 控制", "", "")
	}
	a.invalidate()
}

func (a *App) mcpEndpointURL() string {
	return fmt.Sprintf("http://127.0.0.1:%d/mcp", a.cfg.MCPPort)
}

func (a *App) mcpStdioConfigJSON() string {
	exe, err := os.Executable()
	if err != nil || exe == "" {
		exe = "Kurumi.exe"
	}
	cfg := map[string]any{
		"mcpServers": map[string]any{
			"kurumi": map[string]any{
				"command": exe,
				"args":    []string{"--mcp"},
			},
		},
	}
	b, _ := json.MarshalIndent(cfg, "", "  ")
	return string(b)
}

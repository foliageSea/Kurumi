package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"kurumi/internal/agentctrl"
)

func desktopTools() []toolDefinition {
	text := func(desc string) any { return map[string]any{"type": "string", "description": desc} }
	number := map[string]any{"type": "integer", "minimum": 1}
	timeout := map[string]any{"type": "integer", "minimum": 1, "maximum": 15000, "description": "等待窗口的毫秒数，默认 10000"}
	browser := map[string]any{"type": "string", "enum": []string{"auto", "chrome", "edge"}}
	return []toolDefinition{
		{Name: "browser_open", Description: "打开网址首选。复用子会话 Chrome/Edge 并新开标签，否则用独立用户目录启动并等待窗口。需要允许 AI 启动应用。用 desktop_inspect 验证页面。", InputSchema: objSchema(map[string]any{"url": text("完整 HTTP(S) 网址，省略时仅打开浏览器"), "browser": browser, "wait_title": text("等待目标窗口标题包含此文字（忽略大小写），不代表页面加载完成"), "timeout_ms": timeout}, nil)},
		{Name: "browser_navigate", Description: "在子会话现有 Chrome/Edge 当前标签页跳转，不启动进程。优先前台窗口，可指定 hwnd。需允许 AI 启动应用。", InputSchema: objSchema(map[string]any{"url": text("完整 HTTP(S) 网址"), "browser": browser, "wait_title": text("等待目标窗口标题包含此文字（忽略大小写），不代表页面加载完成"), "hwnd": number, "timeout_ms": timeout}, []string{"url"})},
		{Name: "app_open", Description: "按程序名或路径打开图形应用，默认复用同名窗口，无窗口则启动并等待。传 args 时启动新请求。交互式 cmd（无参数或仅 /k）使用 Windows Terminal。可用 title 匹配由其他进程接管的窗口。需允许 AI 启动应用。", InputSchema: objSchema(map[string]any{"path": text("如 notepad、notepad.exe 或绝对路径"), "args": map[string]any{"type": "array", "items": text("命令行参数")}, "work_dir": text("工作目录"), "title": text("标题包含此文字"), "timeout_ms": timeout, "new_instance": map[string]any{"type": "boolean"}}, []string{"path"})},
		{Name: "window_wait", Description: "等待符合全部指定条件的可见窗口，至少指定一个条件。返回窗口详情，超时不重启应用。", InputSchema: objSchema(map[string]any{"title": text("标题包含此文字，忽略大小写"), "class_name": text("窗口类名"), "exe": text("进程文件名"), "pid": number, "hwnd": number, "focused": map[string]any{"type": "boolean"}, "timeout_ms": timeout}, nil)},
		{Name: "desktop_inspect", Description: "一次获取子会话截图、原始屏幕尺寸、窗口列表和焦点句柄。", InputSchema: captureSchema()},
	}
}

func (s *Server) screenResult(ctx context.Context, res agentctrl.ScreenCaptureResult, inspect bool) callToolResult {
	meta := map[string]any{"image_width": res.Width, "image_height": res.Height, "screen_width": res.ScreenWidth, "screen_height": res.ScreenHeight, "format": res.Format}
	if res.Actual != nil {
		meta["actual_region"] = res.Actual
		meta["requested_region"] = res.Requested
		meta["clipped"] = res.Requested != nil && *res.Actual != *res.Requested
	}
	if inspect {
		wins, err := s.windows(ctx)
		if err != nil {
			return errorToolResult(err.Error())
		}
		meta["windows"] = wins
		meta["focused_hwnd"] = 0
		for _, w := range wins {
			if w.Focused {
				meta["focused_hwnd"] = w.HWND
				break
			}
		}
	}
	b, _ := json.Marshal(meta)
	return callToolResult{Content: []contentItem{{Type: "image", Data: res.DataBase64, MimeType: res.MimeType}, {Type: "text", Text: string(b)}}}
}

type windowFilter struct {
	Title   string `json:"title"`
	Class   string `json:"class_name"`
	Exe     string `json:"exe"`
	PID     uint32 `json:"pid"`
	HWND    uint64 `json:"hwnd"`
	Focused *bool  `json:"focused"`
}

func exeName(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return ""
	}
	name = filepath.Base(strings.ReplaceAll(name, string(rune(92)), "/"))
	if filepath.Ext(name) == "" {
		name += ".exe"
	}
	return name
}

func (f windowFilter) matches(w agentctrl.WindowInfo) bool {
	return (f.HWND == 0 || w.HWND == f.HWND) && (f.PID == 0 || w.PID == f.PID) && (f.Focused == nil || w.Focused == *f.Focused) && (f.Exe == "" || strings.EqualFold(exeName(f.Exe), exeName(w.Exe))) && (f.Class == "" || strings.EqualFold(f.Class, w.ClassName)) && strings.Contains(strings.ToLower(w.Title), strings.ToLower(f.Title))
}

func (s *Server) windows(ctx context.Context) ([]agentctrl.WindowInfo, error) {
	var list agentctrl.WindowListResult
	err := s.backend.CallAgent(ctx, agentctrl.MethodWindowList, nil, &list)
	return list.Windows, err
}

func (s *Server) waitWindow(ctx context.Context, match func(agentctrl.WindowInfo) bool) (agentctrl.WindowInfo, error) {
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	for {
		wins, err := s.windows(ctx)
		if err != nil {
			return agentctrl.WindowInfo{}, err
		}
		for _, w := range wins {
			if match(w) {
				return w, nil
			}
		}
		select {
		case <-ctx.Done():
			return agentctrl.WindowInfo{}, fmt.Errorf("未等到匹配的子会话窗口，请用 desktop_inspect 检查，不要重复启动: %w", ctx.Err())
		case <-ticker.C:
		}
	}
}

type desktopParams struct {
	windowFilter
	agentctrl.AppLaunchParams
	URL         string `json:"url"`
	WaitTitle   string `json:"wait_title"`
	Browser     string `json:"browser"`
	Timeout     int    `json:"timeout_ms"`
	NewInstance bool   `json:"new_instance"`
}

func (s *Server) desktopAction(ctx context.Context, name string, raw json.RawMessage) callToolResult {
	var p desktopParams
	if err := decodeArgs(raw, &p); err != nil {
		return errorToolResult("参数错误: " + err.Error())
	}
	if p.Timeout == 0 {
		p.Timeout = 10000
	}
	if p.Timeout < 1 || p.Timeout > 15000 {
		return errorToolResult("timeout_ms 必须在 1-15000 之间")
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(p.Timeout)*time.Millisecond)
	defer cancel()
	p.WaitTitle = strings.TrimSpace(p.WaitTitle)
	p.Title = strings.TrimSpace(p.Title)
	if name == "window_wait" {
		if p.windowFilter == (windowFilter{}) {
			return errorToolResult("请指定至少一个窗口筛选条件")
		}
		w, err := s.waitWindow(ctx, p.matches)
		if err != nil {
			return errorToolResult(err.Error())
		}
		return jsonTextResult(w)
	}
	if !s.backend.AllowAppLaunch() {
		return errorToolResult("请在 Kurumi 设置 → AI MCP 中启用「允许 AI 启动应用」")
	}
	if !s.desktopMu.TryLock() {
		return errorToolResult("另一项窗口操作正在进行，请稍后再试")
	}
	defer s.desktopMu.Unlock()
	result, err := s.openDesktop(ctx, name, p)
	if err != nil {
		return errorToolResult(err.Error())
	}
	return jsonTextResult(result)
}

func (s *Server) mutate(ctx context.Context, method string, p, out any) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.IsPaused() || !s.backend.AllowAppLaunch() {
		return fmt.Errorf("AI 已暂停或应用启动授权已撤销")
	}
	return s.backend.CallAgent(ctx, method, p, out)
}

func validURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Hostname() != "" && u.User == nil && !strings.ContainsRune(raw, 92) && strings.IndexFunc(raw, unicode.IsControl) < 0
}

func browserExe(name string) string {
	switch strings.ToLower(name) {
	case "chrome.exe":
		return "chrome"
	case "msedge.exe":
		return "edge"
	}
	return ""
}
func browserPath(choice string) (string, string, error) {
	for _, b := range []struct{ key, dir, exe string }{{"chrome", "Google/Chrome/Application", "chrome.exe"}, {"edge", "Microsoft/Edge/Application", "msedge.exe"}} {
		if choice != "auto" && choice != b.key {
			continue
		}
		for _, root := range []string{"ProgramFiles", "ProgramFiles(x86)", "LOCALAPPDATA"} {
			if base := os.Getenv(root); base != "" {
				path := filepath.Join(base, b.dir, b.exe)
				if info, err := os.Stat(path); err == nil && !info.IsDir() {
					return path, b.key, nil
				}
			}
		}
		if path, err := exec.LookPath(b.exe); err == nil {
			return path, b.key, nil
		}
	}
	return "", "", fmt.Errorf("未找到指定浏览器，请安装 Chrome 或 Edge")
}

func systemWindow(w agentctrl.WindowInfo) bool {
	switch strings.ToLower(w.ClassName) {
	case "progman", "workerw", "shell_traywnd", "shell_secondarytraywnd":
		return true
	}
	switch strings.ToLower(w.Exe) {
	case "textinputhost.exe", "startmenuexperiencehost.exe", "shellexperiencehost.exe":
		return true
	}
	return false
}

// Browser navigation must never type into a transient UI surface.
func mainCandidate(w agentctrl.WindowInfo) bool {
	if w.OwnerHWND != 0 || w.ToolWindow {
		return false
	}
	if browserExe(w.Exe) != "" {
		return !w.Popup && strings.HasPrefix(w.ClassName, "Chrome_WidgetWin_") && !(w.Width > 0 && w.Height > 0 && w.Width <= 360 && w.Height <= 180)
	}
	return !w.Popup || w.ClassName != "#32770"
}

const cmdTabTitle = "Kurumi CMD (cmd.exe)"

// Only route the system interactive shell through Terminal. In particular,
// do not reinterpret command strings or arbitrary program paths as wt options.
func interactiveCMD(p desktopParams) bool {
	if len(p.Args) > 0 && (len(p.Args) != 1 || !strings.EqualFold(p.Args[0], "/k")) {
		return false
	}
	if strings.EqualFold(p.Path, "cmd") || strings.EqualFold(p.Path, "cmd.exe") {
		return true
	}
	root := os.Getenv("SystemRoot")
	return filepath.IsAbs(root) && strings.EqualFold(filepath.Clean(p.Path), filepath.Join(root, "System32", "cmd.exe"))
}

func cmdHost(w agentctrl.WindowInfo) bool {
	return strings.EqualFold(w.Exe, "WindowsTerminal.exe") && w.ClassName == "CASCADIA_HOSTING_WINDOW_CLASS" && w.Title == cmdTabTitle && mainCandidate(w) && !w.Popup
}

func terminalRequest(p desktopParams) (agentctrl.AppLaunchParams, error) {
	base := os.Getenv("LOCALAPPDATA")
	if !filepath.IsAbs(base) {
		return agentctrl.AppLaunchParams{}, fmt.Errorf("无法确定 Windows Terminal 别名目录")
	}
	wt := filepath.Join(base, "Microsoft", "WindowsApps", "wt.exe")
	if _, err := exec.LookPath(wt); err != nil {
		return agentctrl.AppLaunchParams{}, fmt.Errorf("未找到 Windows Terminal，请安装或启用 wt.exe 应用执行别名: %w", err)
	}
	args := []string{"-w", "new", "new-tab", "--title", cmdTabTitle, "--suppressApplicationTitle"}
	if p.WorkDir != "" {
		if strings.Contains(p.WorkDir, ";") {
			return agentctrl.AppLaunchParams{}, fmt.Errorf("参数错误: 终端工作目录不支持分号")
		}
		args = append(args, "--startingDirectory", p.WorkDir)
	}
	args = append(args, filepath.Join(os.Getenv("SystemRoot"), "System32", "cmd.exe"))
	return agentctrl.AppLaunchParams{Path: wt, Args: append(args, p.Args...), WorkDir: p.WorkDir}, nil
}

func (p desktopParams) launchMatch(w agentctrl.WindowInfo, old map[uint64]agentctrl.WindowInfo, pid uint32) bool {
	if !(windowFilter{Title: p.Title}).matches(w) || (p.Title == "" && !mainCandidate(w)) {
		return false
	}
	same := strings.EqualFold(exeName(w.Exe), p.Exe)
	terminal := strings.EqualFold(p.Exe, "cmd.exe") && strings.EqualFold(w.Exe, "WindowsTerminal.exe") && (strings.Contains(strings.ToLower(w.Title), "cmd") || strings.Contains(w.Title, "命令提示符"))
	prev, exists := old[w.HWND]
	if !exists {
		return (pid != 0 && pid == w.PID) || same || terminal || p.Title != ""
	}
	// An unchanged host is not evidence that a new tab was created.
	if p.NewInstance || prev.PID != w.PID || !w.Focused || prev.Title == w.Title {
		return false
	}
	return same || terminal || (p.Title != "" && !(windowFilter{Title: p.Title}).matches(prev))
}

func (s *Server) openDesktop(ctx context.Context, name string, p desktopParams) (any, error) {
	browser := name != "app_open"
	if browser {
		if p.Browser == "" {
			p.Browser = "auto"
		}
		if p.Browser != "auto" && p.Browser != "chrome" && p.Browser != "edge" {
			return nil, fmt.Errorf("browser 仅支持 auto、chrome、edge")
		}
		if (name == "browser_navigate" || p.URL != "") && !validURL(p.URL) {
			return nil, fmt.Errorf("请提供不带账号密码的完整 HTTP(S) 网址")
		}
	} else {
		p.Path = strings.TrimSpace(p.Path)
		if p.Path == "" {
			return nil, fmt.Errorf("path 不能为空")
		}
		p.Exe = exeName(p.Path)
	}
	hostedCMD := !browser && interactiveCMD(p)
	if hostedCMD && p.Title != "" && !(windowFilter{Title: p.Title}).matches(agentctrl.WindowInfo{Title: cmdTabTitle}) {
		return nil, fmt.Errorf("参数错误: 交互式 CMD 标题为 %q", cmdTabTitle)
	}
	wins, err := s.windows(ctx)
	if err != nil {
		return nil, err
	}
	old := map[uint64]agentctrl.WindowInfo{}
	var target agentctrl.WindowInfo
	for _, w := range wins {
		old[w.HWND] = w
		if (browser || p.Title == "") && !mainCandidate(w) {
			continue
		}
		if browser {
			kind := browserExe(w.Exe)
			if kind == "" || !strings.HasPrefix(w.ClassName, "Chrome_WidgetWin_") || (p.Browser != "auto" && kind != p.Browser) || (p.HWND != 0 && p.HWND != w.HWND) {
				continue
			}
		} else if hostedCMD {
			if p.NewInstance || len(p.Args) > 0 || p.WorkDir != "" || !cmdHost(w) {
				continue
			}
		} else if p.NewInstance || len(p.Args) > 0 || !p.matches(w) {
			continue
		}
		if target.HWND == 0 || w.Focused {
			target = w
		}
	}
	reused := target.HWND != 0
	launched := !reused
	if !reused {
		if name == "browser_navigate" {
			if p.HWND != 0 {
				return nil, fmt.Errorf("HWND_NOT_FOUND: 未找到匹配的浏览器主窗口 %d", p.HWND)
			}
			return nil, fmt.Errorf("BROWSER_NOT_FOUND: 未找到匹配的浏览器窗口，请先用 browser_open")
		}
		if browser {
			path, kind, err := browserPath(p.Browser)
			if err != nil {
				return nil, err
			}
			base := os.Getenv("LOCALAPPDATA")
			if !filepath.IsAbs(base) {
				return nil, fmt.Errorf("无法确定浏览器隔离目录")
			}
			profile := filepath.Join(base, "Kurumi", "Browser", kind)
			p.AppLaunchParams = agentctrl.AppLaunchParams{Path: path, Args: []string{"--user-data-dir=" + profile, "--no-first-run", "--no-default-browser-check", "--start-maximized"}}
			if p.URL != "" {
				p.Args = append(p.Args, p.URL)
			}
			p.Exe = filepath.Base(path)
		}
		if hostedCMD {
			p.AppLaunchParams, err = terminalRequest(p)
			if err != nil {
				return nil, err
			}
		}
		var launch agentctrl.AppLaunchResult
		if err := s.mutate(ctx, agentctrl.MethodAppLaunch, p.AppLaunchParams, &launch); err != nil {
			return nil, err
		}
		target, err = s.waitWindow(ctx, func(w agentctrl.WindowInfo) bool {
			if browser {
				_, exists := old[w.HWND]
				return !exists && mainCandidate(w) && strings.EqualFold(w.Exe, p.Exe)
			}
			if hostedCMD {
				_, exists := old[w.HWND]
				return !exists && cmdHost(w)
			}
			return p.launchMatch(w, old, uint32(launch.PID))
		})
		if err != nil {
			return nil, fmt.Errorf("进程 %d 已启动，目标 exe=%q title=%q，启动前有 %d 个窗口，但 %w", launch.PID, p.Exe, p.Title, len(old), err)
		}
		_, reused = old[target.HWND]
	}
	if browser && (!target.Focused || target.Minimized) {
		target, err = s.focusBrowser(ctx, target)
		if err != nil {
			return nil, err
		}
	} else if !target.Focused || target.Minimized {
		if err := s.mutate(ctx, agentctrl.MethodWindowFocus, agentctrl.WindowFocusParams{HWND: target.HWND}, nil); err != nil {
			return nil, err
		}
		target, err = s.waitWindow(ctx, func(w agentctrl.WindowInfo) bool {
			return w.HWND == target.HWND && w.PID == target.PID && w.Focused && !w.Minimized
		})
		if err != nil {
			return nil, err
		}
	}
	if browser && reused && p.URL != "" {
		key := "l"
		if name == "browser_open" {
			key = "t"
		}
		if err := s.navigate(ctx, target, key, p.URL); err != nil {
			return nil, err
		}
	}
	if browser && p.WaitTitle != "" {
		filter := windowFilter{HWND: target.HWND, PID: target.PID, Title: p.WaitTitle}
		matched, waitErr := s.waitWindow(ctx, filter.matches)
		if waitErr != nil {
			if ctx.Err() == context.DeadlineExceeded {
				return nil, fmt.Errorf("TIMEOUT: 浏览器窗口 %d 标题未匹配 %q，url_submitted=%t，请先检查页面，不要重复导航", target.HWND, p.WaitTitle, p.URL != "")
			}
			return nil, waitErr
		}
		target = matched
	}
	// Startup UI (e.g. a translation bubble) may take focus after the title matches.
	if browser && (launched || p.WaitTitle != "") {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(150 * time.Millisecond):
		}
		target, err = s.verifyBrowserFocus(ctx, target)
		if err != nil {
			return nil, err
		}
		if p.WaitTitle != "" && !(windowFilter{Title: p.WaitTitle}).matches(target) {
			return nil, fmt.Errorf("浏览器标题已变化，请检查页面，不要重复导航")
		}
	}
	result := map[string]any{"window": target, "reused": reused, "window_verified": true, "launched": launched}
	if hostedCMD {
		result["match_strategy"] = "windows_terminal_cmd"
		result["content_verified"] = false
	}
	if launched {
		result["content_verified"] = false
		if reused {
			result["match_strategy"] = "focused_title_changed"
		}
	}
	if browser && p.WaitTitle != "" {
		result["title_matched"] = true
		result["page_verified"] = false
	}
	if browser && p.URL != "" {
		result["url_submitted"] = true
		result["page_verified"] = false
	}
	return result, nil
}

func (s *Server) verifyBrowserFocus(ctx context.Context, target agentctrl.WindowInfo) (agentctrl.WindowInfo, error) {
	wins, err := s.windows(ctx)
	if err != nil {
		return target, err
	}
	for _, w := range wins {
		if sameBrowserWindow(w, target) {
			if w.Focused && !w.Minimized {
				return w, nil
			}
			return s.focusBrowser(ctx, w)
		}
	}
	return target, fmt.Errorf("HWND_NOT_FOUND: 浏览器主窗口 %d 已关闭或发生变化", target.HWND)
}

func sameBrowserWindow(w, target agentctrl.WindowInfo) bool {
	return w.HWND == target.HWND && w.PID == target.PID && strings.EqualFold(w.Exe, target.Exe) && mainCandidate(w)
}

// Chrome can publish its main HWND before it accepts foreground requests.
// Retry only focus, never the launch or URL submission.
func (s *Server) focusBrowser(ctx context.Context, target agentctrl.WindowInfo) (agentctrl.WindowInfo, error) {
	for attempt := 0; ; attempt++ {
		if err := ctx.Err(); err != nil {
			return target, err
		}
		err := s.mutate(ctx, agentctrl.MethodWindowFocus, agentctrl.WindowFocusParams{HWND: target.HWND}, nil)
		if err != nil && !strings.HasPrefix(err.Error(), "FOCUS_NOT_ACQUIRED:") {
			return target, err
		}
		if err != nil && attempt < 2 {
			select {
			case <-ctx.Done():
				return target, ctx.Err()
			case <-time.After(time.Duration(attempt+1) * 100 * time.Millisecond):
			}
		}
		wins, err := s.windows(ctx)
		if err != nil {
			return target, err
		}
		found := false
		for _, w := range wins {
			if !sameBrowserWindow(w, target) {
				continue
			}
			found = true
			if w.Focused && !w.Minimized {
				return w, nil
			}
			break
		}
		if !found {
			return target, fmt.Errorf("HWND_NOT_FOUND: 浏览器主窗口 %d 已关闭或发生变化", target.HWND)
		}
		if attempt == 2 {
			return target, fmt.Errorf("FOCUS_NOT_ACQUIRED: 请求窗口 %d，实际前台 %d，请检查已有窗口，不要重复启动", target.HWND, activeWindow(wins).HWND)
		}
	}
}

func (s *Server) navigate(ctx context.Context, w agentctrl.WindowInfo, key, address string) error {
	for i, step := range []struct {
		method string
		params any
	}{
		{agentctrl.MethodKeyboardKey, agentctrl.KeyboardHotkeyParams{ExpectedHWND: w.HWND, Keys: []string{"ctrl", key}}},
		{agentctrl.MethodKeyboardType, agentctrl.KeyboardTypeParams{ExpectedHWND: w.HWND, Text: address}},
		{agentctrl.MethodKeyboardKey, agentctrl.KeyboardHotkeyParams{ExpectedHWND: w.HWND, Keys: []string{"enter"}}},
	} {
		if i > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(150 * time.Millisecond):
			}
		}
		wins, err := s.windows(ctx)
		if err != nil {
			return err
		}
		focused := false
		for _, current := range wins {
			if current.HWND == w.HWND && current.PID == w.PID && current.Focused && !current.Minimized {
				focused = true
				break
			}
		}
		if !focused {
			return fmt.Errorf("浏览器已失去焦点，已停止输入")
		}
		if err := s.mutate(ctx, step.method, step.params, nil); err != nil {
			return err
		}
	}
	return nil
}

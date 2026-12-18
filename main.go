//go:build windows

package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime/debug"
	"time"

	"golang.org/x/sys/windows"

	"kurumi/internal/agentctrl"
	"kurumi/internal/app"
	"kurumi/internal/childsession"
	"kurumi/internal/config"
	"kurumi/internal/inputbridge"
	"kurumi/internal/mcpserver"
)

func main() {
	defer func() {
		if r := recover(); r != nil {
			msg := fmt.Sprintf("[%s] FATAL PANIC: %v\n%s\n", time.Now().Format(time.RFC3339), r, string(debug.Stack()))
			fmt.Fprint(os.Stderr, msg)
			if dir, err := os.UserConfigDir(); err == nil {
				logDir := filepath.Join(dir, "Kurumi")
				_ = os.MkdirAll(logDir, 0o755)
				if f, err := os.OpenFile(filepath.Join(logDir, "crash.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644); err == nil {
					_, _ = f.WriteString(msg)
					_ = f.Close()
				}
			}
			os.Exit(2)
		}
	}()

	enableChild := flag.Bool("enable-child-session", false, "以管理员权限启用 Windows 子会话并写入防最小化冻结注册表后退出")
	rdpFrameLimit := flag.String("set-rdp-frame-limit", "", "以管理员权限设置 Windows RDP 帧率上限（60 或 default）后退出")
	inputAgent := flag.Bool("input-agent", false, "作为子会话 3D 鼠标与 AI MCP 控制代理运行")
	onlyChild := flag.Bool("only-child-session", false, "仅在 Windows 子会话中常驻（主桌面自动静默退出）")
	mcpStdio := flag.Bool("mcp", false, "作为 MCP stdio 桥接进程运行，转发到本地 Kurumi HTTP MCP 服务")
	mcpURL := flag.String("mcp-url", "", "指定本地 Kurumi MCP HTTP 地址（默认读取配置中的端口）")
	mcpToken := flag.String("mcp-token", "", "指定 MCP Bearer Token（默认读取配置中的令牌）")
	flag.Parse()

	if *rdpFrameLimit != "" {
		if err := childsession.SetRDPFrameLimit(*rdpFrameLimit); err != nil {
			fmt.Fprintf(os.Stderr, "Kurumi: %v\n", err)
			os.Exit(1)
		}
		return
	}

	if *enableChild {
		if err := childsession.EnsureChildSessionReady(); err != nil {
			fmt.Fprintf(os.Stderr, "Kurumi: %v\n", err)
			os.Exit(1)
		}
		os.Exit(0)
	}

	if *mcpStdio {
		cfg, _ := config.Load()
		url := *mcpURL
		if url == "" {
			url = fmt.Sprintf("http://127.0.0.1:%d/mcp", cfg.MCPPort)
		}
		tok := *mcpToken
		if tok == "" {
			tok = cfg.MCPAuthToken
		}
		if err := mcpserver.RunStdioBridge(url, tok, os.Stdin, os.Stdout); err != nil {
			fmt.Fprintf(os.Stderr, "Kurumi mcp bridge: %v\n", err)
			os.Exit(1)
		}
		os.Exit(0)
	}

	if *inputAgent {
		// MyGo dev builds use the console subsystem. Detach only this process;
		// never hide or close a terminal shared with the caller. GUI builds
		// normally have no console, so FreeConsole is a harmless no-op there.
		_, _, _ = windows.NewLazySystemDLL("kernel32.dll").NewProc("FreeConsole").Call()
		release, err := inputbridge.AcquireAgent()
		if err != nil {
			log.Fatal(err)
		}
		if release == nil {
			return
		}
		defer release()
		// Launch the bidirectional control agent alongside the low-latency 3D mouse agent
		// so a single child-session startup process powers both 3D gaming mouse and AI MCP control.
		go func() {
			_ = agentctrl.RunAgent(agentctrl.PipeName, *onlyChild)
		}()
		if err := inputbridge.RunAgent(inputbridge.PipeName, *onlyChild); err != nil {
			fmt.Fprintf(os.Stderr, "Kurumi input-agent: %v\n", err)
			os.Exit(1)
		}
		os.Exit(0)
	}

	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}

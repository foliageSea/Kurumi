<p align="center">
  <img src="resources/icon.png" width="128" height="128" alt="Kurumi 立体 KU 图标">
</p>

<h1 align="center">Kurumi</h1>

<p align="center">
  <img src="https://img.shields.io/badge/version-0.1.3-D11B41" alt="版本 0.1.3">
  <a href="#快速开始"><img src="https://img.shields.io/badge/platform-Windows-0078D4" alt="平台：Windows"></a>
  <a href="#构建与测试"><img src="https://img.shields.io/badge/Go-1.27.3-007D9C?logo=go&amp;logoColor=white" alt="Go 1.27.3"></a>
  <a href="#接入-ai-agent"><img src="https://img.shields.io/badge/MCP-supported-805719" alt="支持 MCP"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-MIT-238636" alt="MIT 许可证"></a>
</p>

Kurumi 是一个 Windows 子会话管理器。你可以在独立桌面中运行游戏、脚本或桌面应用，把窗口隐藏到后台，也可以通过本地 MCP 服务让 AI Agent 接着操作已经打开的窗口。

Kurumi 使用 Windows 自带的子会话和 RDP ActiveX 组件，不需要安装虚拟机。**独立桌面不是安全沙箱**：子会话中的程序仍可能访问当前用户的文件和其他系统资源。

[官网](https://foliagesea.github.io/Kurumi/) · [官网源码](website/) · [软件截图](#软件截图) · [快速开始](#快速开始) · [会话管理](#会话管理) · [输入代理](#输入代理) · [接入 AI Agent](#接入-ai-agent) · [常见问题](#常见问题) · [构建与测试](#构建与测试)

## 软件截图

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="website/ui-dark.png">
    <img src="website/ui.png" width="900" alt="Kurumi 控制台：子会话待机状态、快速配置和运行环境检查">
  </picture>
  <br>
  <a href="website/ui-dark.png">深色原图</a> · <a href="website/ui.png">浅色原图</a>
</p>

## 快速开始

**系统要求**：Windows 10 / 11 专业版、企业版或支持子会话的 Windows Server。家庭版不支持。首次开启系统子会话需要管理员授权。使用已编译的程序无需安装 Go；只有源码时请先看[构建与测试](#构建与测试)。

1. 运行 Kurumi，在「控制台 → 运行环境」检查 Windows 版本、子会话开关、防最小化冻结和 ActiveX 组件。
2. 如果子会话未开启，点击「一键开启子会话」并确认 UAC 提示。返回控制台，确认环境检查通过。
3. 在「快速配置」选择分辨率和音频。首次使用可保留默认的 **1280 × 720、静音**，点击「启动子会话」。
4. 在子会话窗口中打开应用。按 **Ctrl + Shift + H** 隐藏窗口，再按一次返回原来的桌面。

只需手动使用桌面时，不必启用 MCP。需要 AI 截图、键鼠操作或窗口管理时，再配置[输入代理](#输入代理)。

## 会话管理

### RDP 帧率上限

在「设置 → 子会话」打开「RDP 帧率上限设为 60 FPS」。这是 Windows 全局设置，可能需要管理员授权；修改后需重启电脑。60 FPS 是配置的上限，不保证实际帧率。关闭开关会恢复 Windows 默认设置；已有其他自定义帧率设置时，Kurumi 不会覆盖它。

### 精简启动

在「设置 → 子会话 → 精简启动」打开开关，再勾选要临时暂停的应用。默认关闭；只处理当前用户的 Run 和「启动」文件夹中选中的项目，不会停止已运行的进程，也不修改系统服务、计划任务或 Kurumi 输入代理。

只在创建新子会话时生效，重连已有会话不会重新暂停。RDP 连通后最多再保留 15 秒，整个暂停窗口最多 60 秒；断开、启动失败或退出时会恢复，异常退出后下次启动 Kurumi 会尝试恢复。自启设置由同一 Windows 用户的会话共享，请避免在此期间同时登录其他会话。某些程序用其他自启方式启动，不受此功能影响。

### 隐藏、断开还是注销？

| 目的 | 操作 | 结果 |
| --- | --- | --- |
| 暂时收起桌面 | 隐藏窗口，或点击运行中子会话窗口的 × | 保持连接，应用继续运行，之后可直接显示 |
| 收起控制台 | 点击控制台的 × | 默认最小化到系统托盘；可在「快捷键与托盘」中调整 |
| 结束当前连接，保留工作 | 点击「断开连接」 | 默认不注销。若启用了「断开时注销子会话」，则会同时注销 |
| 结束整个子会话 | 保存工作后点击「注销子会话」 | Windows 将结束该会话内的进程，未保存的内容可能丢失 |

看到「检测到残留会话」时，表示 Kurumi 没有运行中的桌面连接，但 Windows 仍报告存在子会话。若要继续之前的工作，先尝试「启动子会话」，不要先注销。

**注销期间**，控制台显示进度动画和已耗时间，暂时禁止重新启动或重复注销。超过 15 秒后，Kurumi 会改为每 2 秒检查一次。只有确认原会话已释放后，才会提示注销成功并恢复启动入口。

### 后台运行与进程管理

- **后台保活**：默认使用离屏保活，将窗口移出可见区域而不最小化。也可以改用标准隐藏，或按需开启防休眠。不同应用对后台渲染的支持不同。
- **进程**：查看会话 ID、PID、内存、线程数和运行时间，支持搜索、排序、刷新及结束进程树。结束进程前请核对会话 ID，尤其是在查看主会话时。
- **日志**：连接失败、代理离线或 MCP 服务无法启动时，先查看控制台的「日志」页。

### 默认快捷键

| Windows 快捷键 | 操作 |
| --- | --- |
| Ctrl + Shift + H | 显示或隐藏子会话窗口 |
| Ctrl + Shift + S | 显示或隐藏控制台 |
| Alt + G | 锁定或释放 3D 相对视角 |

## 输入代理

同一个输入代理进程同时提供 **3D 鼠标输入**和 **AI 桌面控制**两项能力。**代理运行在子会话中，Kurumi 控制台运行在主桌面**，且代理进程会自动脱离控制台窗口，不会弹出额外命令行黑框。

- **自动拉起与重连**：子会话连接后，只要启用了本地 MCP 服务、游戏鼠标或自动启动选项，Kurumi 会自动在子会话中启动输入代理并在离线时退避重连。控制台顶部会显示「AI 控制已就绪 / AI 代理未连接」与「3D 代理在线」状态。
- **手动重连或启动**：如果代理仍未连接，可在「设置 → AI MCP」点击「重新连接代理」；也可在「设置 → 游戏鼠标」点击「复制启动命令」，切到子会话按 `Win + R` 粘贴运行（使用当前程序完整路径和 `--input-agent` 参数）。
- **随子会话登录自启动**：开启「随子会话自动启动输入代理」会写入当前用户的登录启动项，并通过 `--only-child-session` 让代理在主桌面登录时自动静默退出。

使用 AI 控制前，确认「子会话控制代理」状态为已连接。若只需调整游戏视角，可在「设置 → 游戏鼠标」中配置 RDP 原生相对鼠标和灵敏度。

## 接入 AI Agent

### 1. 启用本地服务

在「设置 → AI MCP」中生成访问令牌，然后开启「启用本地 AI MCP 服务」。服务默认关闭，仅监听本机回环地址，默认端口为 `18960`。

> **安全提示**：令牌留空时，本机客户端无需认证即可调用服务。建议设置令牌，只连接可信客户端，不要公开配置文件。启动应用类工具（`app_open`、`app_launch`、`browser_open`、`browser_navigate`）和结束进程工具（`process_kill`）的授权默认关闭；注意这并不阻止客户端通过键鼠直接操作桌面。

### 2. 选择一种连接方式

**Streamable HTTP**：点击「复制 HTTP 地址」，填入客户端。默认地址为 `http://127.0.0.1:18960/mcp`。设置令牌后，客户端需发送 `Authorization: Bearer <令牌>` 请求头。

**stdio**：点击「复制 stdio 配置」获取带实际程序路径的配置。以下是使用 `mcpServers` 格式的示例，请替换为本机路径：

```json
{
  "mcpServers": {
    "kurumi": {
      "command": "C:\\Apps\\Kurumi\\Kurumi.exe",
      "args": ["--mcp"]
    }
  }
}
```

`--mcp` 只负责将标准输入输出转发到本地 HTTP 服务，**不会启动控制台或子会话**。请保持 Kurumi 和本地服务运行。桥接进程默认从当前用户配置读取端口和令牌，也可用 `--mcp-url` 和 `--mcp-token` 覆盖。避免把令牌明文写入共享命令或配置示例。

### 3. 验证连接并复用桌面

可以先给 Agent 发送一条只读任务：

> 检查 Kurumi 子会话状态。如果桌面正在运行且控制代理在线，列出当前窗口；否则只报告状态。不要启动应用、断开或注销会话。

正常操作时，先调用 `session_status`。若 `running=true`，直接复用当前连接；否则按需调用 `session_start`。启动请求成功不代表桌面已就绪，等 `control_agent_online=true` 后再操作。推荐使用 `desktop_inspect` 一次性获取截图和窗口列表，打开网页优先使用 `browser_open` / `browser_navigate`，打开图形应用优先使用 `app_open` 并配合 `window_wait` 等待窗口就绪，避免重复启动应用。任务结束后默认保留会话。

| 能力 | MCP 工具 |
| --- | --- |
| 会话 | `session_status`、`session_start`、`session_stop`、`session_set_visibility` |
| 桌面与窗口 | `desktop_inspect`、`screen_capture`、`window_list`、`window_focus`、`window_wait` |
| 浏览器 | `browser_open`、`browser_navigate` |
| 应用与进程 | `app_open`、`app_launch`、`process_list`、`process_kill` |
| 鼠标 | `mouse_move`、`mouse_click`、`mouse_drag`、`mouse_scroll` |
| 键盘与剪贴板 | `keyboard_type`、`keyboard_hotkey`、`clipboard_get`、`clipboard_set` |

- 鼠标坐标以原始屏幕尺寸 `screen_width × screen_height` 为准，不是缩放后截图的尺寸。
- 「暂停 AI」会阻止操作类工具，但仍允许查询状态、列出进程和窗口、截图（含 `desktop_inspect`）及读取剪贴板。需要停止所有访问时，请关闭 MCP 服务。
- `session_stop` 默认请求断开；若启用了「断开时注销子会话」，即使未传 `logoff=true` 也会注销。需要保留工作时，不要把它作为任务结束的清理步骤。

### 操作记录

在主窗口打开「操作记录」。默认的「本次运行」按调用开始时间展示所有客户端通过 Kurumi MCP 发起的最近 300 条操作，内存里的编码截图最多占用 24 MiB。选择日期、运行批次或「全部历史」查看更早的数据，用「较早 / 较新」翻页（每页 100 条）。历史视图可刷新，跟随最新可返回实时视图。回放只浏览记录，不重新执行工具。

在「设置 → 操作记录」管理本地历史。默认保存脱敏操作记录，保留 30 天、最多 50,000 条。关闭保存不会删除已有记录；也可以单独清理截图或清空历史。时间线清空以确认框所示的日期或批次为准，不限搜索结果或当前页。原有运行日志不受影响。

**历史截图默认关闭。** 开启后仅保存新调用返回的截图，默认保留 7 天、上限 512 MiB。时间线不保存键盘原文、剪贴板正文或网址参数，但图片可能包含隐私，且未额外加密。「操作前 / 操作后」使用同一运行批次、同一桌面连接内的相邻截图，不额外截屏，也不保证紧贴操作发生时刻。成功的鼠标点击在截图覆盖范围内用圆圈标记。

数据库和截图位于 `%LOCALAPPDATA%\Kurumi\history`。写入为异步批处理，异常断电可能丢失最近尚未提交的操作；下次启动时，已写入但未完成的操作标记为中断。存储初始化失败时仍可使用实时视图。

## 常见问题

| 现象 | 排查方式 |
| --- | --- |
| 环境检查未通过 | 检查 Windows 版本、子会话开关以及 `mstscax.dll` 和 `atl.dll` 组件。完成系统设置后刷新「运行环境」 |
| 隐藏后画面停止更新 | 优先选择离屏保活，检查「防最小化冻结」是否生效，并确认应用自身没有在失去焦点时暂停 |
| MCP 可以查状态，但无法截图或控制 | 确认子会话控制代理已连接（可在「设置 → AI MCP」点击「重新连接代理」）；若只能读取不能操作，检查「暂停 AI」和工具授权 |
| 客户端无法连接或返回 401 | 确认本地服务正在运行，核对端口和令牌。修改配置后重新连接客户端；stdio 模式下重启桥接进程 |
| 长时间显示「注销中」 | Windows 仍在清理，或 Kurumi 暂时无法确认释放。检查系统会话状态，不要重复启动或注销 |

配置保存在 `%APPDATA%\Kurumi\config.json`，文件不存在时使用默认值。程序发生未处理的异常时，可检查 `%APPDATA%\Kurumi\crash.log`。反馈问题前请移除令牌和个人路径等敏感信息。

## 构建与测试

在 Windows 上使用 PowerShell，从仓库根目录运行。项目使用 Go 模块 `kurumi` 和 MyGo Native UI，Go 版本要求见 [go.mod](go.mod)（当前为 1.27.3），打包元数据见 [mygo.json](mygo.json)。

```powershell
# 检查工具链；开发模式与正式构建任选其一
go tool mygo doctor
go tool mygo dev
```

```powershell
# 在当前 PowerShell 会话中使用原生 UI 构建
$env:GOFLAGS = "-tags=mygo_nowebview"

# 仅生成 Windows x64 可执行文件
go tool mygo build -platform windows/amd64 -skip-installer

# 或生成带安装程序的版本
go tool mygo build -platform windows/amd64
```

```powershell
# 直接编译为 Windows GUI 程序，避免子会话启动代理时创建终端
go build -tags=mygo_nowebview -ldflags="-H=windowsgui" -o Kurumi.exe .

# 常规测试，包括无头 UI 测试
go test ./... -count=1
```

真实子会话连接测试默认跳过。仅在允许创建实际连接的 Windows 测试环境中设置 `KURUMI_LIVE_RDP_TEST=1`，再运行 `go test ./internal/rdphost -run TestLiveChildSessionHost -count=1 -v`。

### 发版流程

本地未打包运行时的默认版本号为 `dev`；正式发布版本由 `go tool mygo build -version` 在构建阶段注入。发版前，将 Release Notes 保存到 `.github/release-notes/v<版本>.md`，并更新 [官网下载区](website/index.html#download)。使用 [scripts/release.ps1](scripts/release.ps1) 可自动同步 [mygo.json](mygo.json) 和 [README.md](README.md) 中的版本号、运行测试、创建 `v*` 标签并推送。随后 [release.yml](.github/workflows/release.yml) 构建便携版、安装程序与 `SHA256SUMS.txt`，并使用对应的 Release Notes 发布 GitHub Release（若未提供，则自动生成）：

```powershell
# 预览发版步骤（不修改文件、不提交）
.\scripts\release.ps1 0.1.2 -DryRun

# 正式同步版本号、打 tag 并推送触发 CI 发版
.\scripts\release.ps1 0.1.2
```

### 源码导航

| 位置 | 职责 |
| --- | --- |
| [main.go](main.go) | 控制台、系统授权辅助、输入代理及 stdio 桥接入口 |
| [internal/app](internal/app) | 控制台、子会话窗口、托盘、快捷键、代理自拉起与会话生命周期 |
| [internal/childsession](internal/childsession) | Windows WTS 接口、环境检测、会话与进程管理 |
| [internal/rdphost](internal/rdphost) | RDP ActiveX 宿主、窗口布局和鼠标处理 |
| [internal/inputbridge](internal/inputbridge) | 3D 相对鼠标输入、代理拉起与自启动 |
| [internal/agentctrl](internal/agentctrl) | 子会话内的截图、键鼠、窗口及剪贴板操作 |
| [internal/mcpserver](internal/mcpserver) | MCP 服务、工具定义、访问控制及 stdio 桥接 |
| [internal/config](internal/config) | 配置默认值、校验、加载与保存 |
| [scripts/release.ps1](scripts/release.ps1) | 版本号同步、测试校验、打标与推送脚本 |
| [.github/workflows/release.yml](.github/workflows/release.yml) | Windows 便携版与安装程序自动化构建发布流水线 |

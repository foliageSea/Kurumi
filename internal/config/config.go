package config

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
)

// AudioMode controls how audio from the child session is handled.
type AudioMode int

const (
	// AudioLocal plays child session audio on the local computer (RDP mode 0).
	AudioLocal AudioMode = 0
	// AudioRemote leaves audio inside the child session (RDP mode 1).
	AudioRemote AudioMode = 1
	// AudioMute disables audio playback completely (RDP mode 2), ideal for silent farming.
	AudioMute AudioMode = 2
)

// HideMode controls how the child session window behaves when sent to the background.
type HideMode string

const (
	// HideModeOffscreen moves the window off-screen as a tool window so Windows keeps
	// rendering DirectX/GDI frames for games and image-recognition scripts without pausing.
	HideModeOffscreen HideMode = "offscreen"
	// HideModeStandard calls ShowWindow(SW_HIDE) alongside RemoteDesktop_SuppressWhenMinimized=2.
	HideModeStandard HideMode = "standard"
)

// ThemeMode controls the Native UI appearance.
type ThemeMode string

const (
	ThemeSystem ThemeMode = "system"
	ThemeDark   ThemeMode = "dark"
	ThemeLight  ThemeMode = "light"
)

// ResolutionPreset defines a common virtual desktop resolution for the child session.
type ResolutionPreset struct {
	Label  string
	Width  int
	Height int
}

// ResolutionPresets lists standard resolutions for games and automation scripts.
var ResolutionPresets = []ResolutionPreset{
	{Label: "1280 × 720", Width: 1280, Height: 720},
	{Label: "1600 × 900", Width: 1600, Height: 900},
	{Label: "1920 × 1080", Width: 1920, Height: 1080},
	{Label: "1024 × 768", Width: 1024, Height: 768},
	{Label: "800 × 600", Width: 800, Height: 600},
}

// AudioModeLabels maps AudioMode values to user-facing labels.
var AudioModeLabels = []string{
	"本地播放",
	"子会话内播放",
	"静音",
}

// Config holds persistent application preferences for Kurumi.
type Config struct {
	// Child session display & RDP settings.
	DesktopWidth       int       `json:"desktop_width"`
	DesktopHeight      int       `json:"desktop_height"`
	ColorDepth         int       `json:"color_depth"`
	SmartSizing        bool      `json:"smart_sizing"`
	AudioMode          AudioMode `json:"audio_mode"`
	EnableHardwareMode bool      `json:"enable_hardware_mode"`
	RedirectClipboard  bool      `json:"redirect_clipboard"`
	DisableWallpaper   bool      `json:"disable_wallpaper"`
	LeanStartup        bool      `json:"lean_startup"`
	LeanStartupItems   string    `json:"lean_startup_items"` // newline-separated StartupItem IDs

	// Child session window behavior.
	AlwaysOnTop        bool     `json:"always_on_top"`
	StartHidden        bool     `json:"start_hidden"`
	HideMode           HideMode `json:"hide_mode"`
	AutoFixRegistry    bool     `json:"auto_fix_registry"`
	KeepRunning        bool     `json:"keep_running"`
	KeepAwake          bool     `json:"keep_awake"`
	DisconnectOnQuit   bool     `json:"disconnect_on_quit"`
	LogoffOnDisconnect bool     `json:"logoff_on_disconnect"`

	// Process monitor settings.
	ProcessAutoRefresh bool `json:"process_auto_refresh"`
	ProcessIntervalSec int  `json:"process_interval_sec"`

	// 3D relative mouse lock (gaming mouse) settings.
	GameMouseEnabled    bool    `json:"game_mouse_enabled"`
	RDPRelativeMouse    bool    `json:"rdp_relative_mouse"`
	MouseSensitivity    float64 `json:"mouse_sensitivity"`
	MouseLockShortcut   string  `json:"mouse_lock_shortcut"`
	AutoStartInputAgent bool    `json:"auto_start_input_agent"`

	// Tray & global hotkeys.
	MinimizeToTrayOnClose bool      `json:"minimize_to_tray_on_close"`
	EnableGlobalHotkeys   bool      `json:"enable_global_hotkeys"`
	BossKeyShortcut       string    `json:"boss_key_shortcut"`
	ShowConsoleShortcut   string    `json:"show_console_shortcut"`
	Theme                 ThemeMode `json:"theme"`

	// AI Agent MCP server (local loopback Streamable HTTP + --mcp stdio bridge).
	MCPEnabled          bool   `json:"mcp_enabled"`
	MCPPort             int    `json:"mcp_port"`
	MCPAuthToken        string `json:"mcp_auth_token"`
	MCPAllowProcessKill bool   `json:"mcp_allow_process_kill"`
	MCPAllowAppLaunch   bool   `json:"mcp_allow_app_launch"`

	// Local operation history. A zero age limit keeps records until the row cap.
	HistoryEnabled     bool `json:"history_enabled"`
	HistoryScreenshots bool `json:"history_screenshots"`
	HistoryDays        int  `json:"history_days"`
	HistoryMaxRows     int  `json:"history_max_rows"`
	HistoryImageDays   int  `json:"history_image_days"`
	HistoryImageMB     int  `json:"history_image_mb"`
}

// Default returns sensible defaults tailored for running background games & scripts.
func Default() Config {
	return Config{
		DesktopWidth:          1280,
		DesktopHeight:         720,
		ColorDepth:            32,
		SmartSizing:           true,
		AudioMode:             AudioMute,
		EnableHardwareMode:    true,
		RedirectClipboard:     true,
		DisableWallpaper:      true,
		AlwaysOnTop:           false,
		StartHidden:           false,
		HideMode:              HideModeOffscreen,
		AutoFixRegistry:       true,
		KeepRunning:           true,
		KeepAwake:             false,
		DisconnectOnQuit:      true,
		LogoffOnDisconnect:    false,
		ProcessAutoRefresh:    true,
		ProcessIntervalSec:    2,
		GameMouseEnabled:      true,
		RDPRelativeMouse:      true,
		MouseSensitivity:      1.0,
		MouseLockShortcut:     "Alt+G",
		AutoStartInputAgent:   false,
		MinimizeToTrayOnClose: true,
		EnableGlobalHotkeys:   true,
		BossKeyShortcut:       "CmdOrCtrl+Shift+H",
		ShowConsoleShortcut:   "CmdOrCtrl+Shift+S",
		Theme:                 ThemeSystem,
		MCPEnabled:            false,
		MCPPort:               18960,
		MCPAuthToken:          "",
		MCPAllowProcessKill:   false,
		MCPAllowAppLaunch:     false,
		HistoryEnabled:        true,
		HistoryScreenshots:    false,
		HistoryDays:           30,
		HistoryMaxRows:        50000,
		HistoryImageDays:      7,
		HistoryImageMB:        512,
	}
}

// ResolutionLabel returns the matching preset label or a formatted WxH label.
func (c Config) ResolutionLabel() string {
	for _, p := range ResolutionPresets {
		if p.Width == c.DesktopWidth && p.Height == c.DesktopHeight {
			return p.Label
		}
	}
	return ResolutionPresets[0].Label
}

// ApplyResolutionLabel updates DesktopWidth and DesktopHeight from a preset label.
func (c *Config) ApplyResolutionLabel(label string) bool {
	for _, p := range ResolutionPresets {
		if p.Label == label {
			c.DesktopWidth = p.Width
			c.DesktopHeight = p.Height
			return true
		}
	}
	return false
}

// AudioLabel returns the human-readable label for the configured audio mode.
func (c Config) AudioLabel() string {
	idx := int(c.AudioMode)
	if idx >= 0 && idx < len(AudioModeLabels) {
		return AudioModeLabels[idx]
	}
	return AudioModeLabels[2]
}

// ApplyAudioLabel sets AudioMode from its user-facing label.
func (c *Config) ApplyAudioLabel(label string) bool {
	for i, l := range AudioModeLabels {
		if l == label {
			c.AudioMode = AudioMode(i)
			return true
		}
	}
	return false
}

// Normalize clamps invalid or empty fields back to safe defaults.
func (c *Config) Normalize() {
	def := Default()
	if c.DesktopWidth < 640 || c.DesktopWidth > 7680 {
		c.DesktopWidth = def.DesktopWidth
	}
	if c.DesktopHeight < 480 || c.DesktopHeight > 4320 {
		c.DesktopHeight = def.DesktopHeight
	}
	if c.ColorDepth != 16 && c.ColorDepth != 24 && c.ColorDepth != 32 {
		c.ColorDepth = def.ColorDepth
	}
	if c.AudioMode < AudioLocal || c.AudioMode > AudioMute {
		c.AudioMode = def.AudioMode
	}
	if c.HideMode != HideModeOffscreen && c.HideMode != HideModeStandard {
		c.HideMode = def.HideMode
	}
	if c.ProcessIntervalSec < 1 || c.ProcessIntervalSec > 30 {
		c.ProcessIntervalSec = def.ProcessIntervalSec
	}
	if c.MouseSensitivity < 0.2 || c.MouseSensitivity > 3.0 {
		c.MouseSensitivity = def.MouseSensitivity
	}
	if c.MouseLockShortcut == "" {
		c.MouseLockShortcut = def.MouseLockShortcut
	}
	if c.BossKeyShortcut == "" {
		c.BossKeyShortcut = def.BossKeyShortcut
	}
	if c.ShowConsoleShortcut == "" {
		c.ShowConsoleShortcut = def.ShowConsoleShortcut
	}
	if c.Theme != ThemeSystem && c.Theme != ThemeDark && c.Theme != ThemeLight {
		c.Theme = def.Theme
	}
	if c.MCPPort < 1024 || c.MCPPort > 65535 {
		c.MCPPort = def.MCPPort
	}
	if c.HistoryDays < 0 || c.HistoryDays > 90 {
		c.HistoryDays = def.HistoryDays
	}
	if c.HistoryMaxRows < 1000 || c.HistoryMaxRows > 500000 {
		c.HistoryMaxRows = def.HistoryMaxRows
	}
	if c.HistoryImageDays < 1 || c.HistoryImageDays > 30 {
		c.HistoryImageDays = def.HistoryImageDays
	}
	if c.HistoryImageMB < 128 || c.HistoryImageMB > 5120 {
		c.HistoryImageMB = def.HistoryImageMB
	}
}

// FilePath returns the configuration file path under the user's AppData/Config directory.
func FilePath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "Kurumi", "config.json"), nil
}

// Load reads config from disk, returning Default() if the file does not yet exist.
func Load() (Config, error) {
	path, err := FilePath()
	if err != nil {
		return Default(), err
	}
	return LoadFrom(path)
}

// LoadFrom reads config from an explicit path.
func LoadFrom(path string) (Config, error) {
	cfg := Default()
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return cfg, nil
		}
		return cfg, err
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return Default(), err
	}
	cfg.Normalize()
	return cfg, nil
}

// Save writes the configuration to the default config path.
func Save(cfg Config) error {
	path, err := FilePath()
	if err != nil {
		return err
	}
	return SaveTo(path, cfg)
}

// SaveTo writes the configuration to an explicit path atomically.
func SaveTo(path string, cfg Config) error {
	cfg.Normalize()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

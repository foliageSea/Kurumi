package config

import (
	"path/filepath"
	"testing"
)

func TestLoadSaveRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "Kurumi", "config.json")

	// Non-existent file returns defaults without error.
	def, err := LoadFrom(path)
	if err != nil {
		t.Fatalf("LoadFrom missing file returned error: %v", err)
	}
	if def.DesktopWidth != 1280 || def.DesktopHeight != 720 {
		t.Fatalf("unexpected default resolution: %dx%d", def.DesktopWidth, def.DesktopHeight)
	}

	// Modify and save.
	def.DesktopWidth = 1920
	def.DesktopHeight = 1080
	def.AudioMode = AudioLocal
	def.HideMode = HideModeStandard
	def.AlwaysOnTop = true
	def.BossKeyShortcut = "CmdOrCtrl+Alt+B"
	def.MCPEnabled = true
	def.MCPPort = 19123
	def.MCPAuthToken = "secret-token"
	def.MCPAllowProcessKill = true
	def.MCPAllowAppLaunch = true

	if err := SaveTo(path, def); err != nil {
		t.Fatalf("SaveTo failed: %v", err)
	}

	loaded, err := LoadFrom(path)
	if err != nil {
		t.Fatalf("LoadFrom failed: %v", err)
	}
	if loaded.DesktopWidth != 1920 || loaded.DesktopHeight != 1080 {
		t.Fatalf("resolution mismatch: got %dx%d", loaded.DesktopWidth, loaded.DesktopHeight)
	}
	if loaded.AudioMode != AudioLocal || loaded.HideMode != HideModeStandard || !loaded.AlwaysOnTop {
		t.Fatalf("settings mismatch: %+v", loaded)
	}
	if loaded.BossKeyShortcut != "CmdOrCtrl+Alt+B" {
		t.Fatalf("shortcut mismatch: %q", loaded.BossKeyShortcut)
	}
	if !loaded.MCPEnabled || loaded.MCPPort != 19123 || loaded.MCPAuthToken != "secret-token" || !loaded.MCPAllowProcessKill || !loaded.MCPAllowAppLaunch {
		t.Fatalf("mcp settings mismatch: %+v", loaded)
	}
}

func TestNormalizeClampsInvalidValues(t *testing.T) {
	cfg := Config{
		DesktopWidth:       100,
		DesktopHeight:      50,
		ColorDepth:         8,
		AudioMode:          AudioMode(99),
		HideMode:           HideMode("invalid"),
		ProcessIntervalSec: 0,
		Theme:              ThemeMode("neon"),
	}
	cfg.Normalize()

	if cfg.DesktopWidth != 1280 || cfg.DesktopHeight != 720 {
		t.Fatalf("expected default resolution, got %dx%d", cfg.DesktopWidth, cfg.DesktopHeight)
	}
	if cfg.ColorDepth != 32 {
		t.Fatalf("expected 32-bit color depth, got %d", cfg.ColorDepth)
	}
	if cfg.AudioMode != AudioMute {
		t.Fatalf("expected AudioMute, got %v", cfg.AudioMode)
	}
	if cfg.HideMode != HideModeOffscreen {
		t.Fatalf("expected offscreen hide mode, got %q", cfg.HideMode)
	}
	if cfg.ProcessIntervalSec != 2 {
		t.Fatalf("expected 2s interval, got %d", cfg.ProcessIntervalSec)
	}
	if cfg.Theme != ThemeSystem {
		t.Fatalf("expected system theme, got %q", cfg.Theme)
	}
	if cfg.MCPPort != 18960 {
		t.Fatalf("expected default MCPPort 18960, got %d", cfg.MCPPort)
	}
}

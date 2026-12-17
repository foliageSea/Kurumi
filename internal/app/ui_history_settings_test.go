//go:build windows

package app

import (
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"

	"kurumi/internal/config"
)

func TestHistorySettingsPane(t *testing.T) {
	a := newMockApp()
	tt := ui.NewTester(a.viewSettingsWindow, settingsWindowWidth, settingsWindowHeight)
	if err := tt.Click("操作记录"); err != nil {
		t.Fatal(err)
	}
	if a.settingsTab != settingsTabHistory {
		t.Fatal("history tab was not selected")
	}
	for _, dark := range []bool{false, true} {
		tt.SetDark(dark)
		tt.Frame()
		for _, label := range []string{"保存操作历史", "30 天", "50000 条", "保存历史截图", "7 天", "512 MB", "打开目录", "清理截图", "清空全部历史"} {
			r, ok := tt.Find(label)
			if !ok || r.W <= 0 || r.H <= 0 || r.X+r.W > settingsWindowWidth || r.Y+r.H > settingsWindowHeight {
				t.Errorf("%q not in viewport: %+v, labels %v", label, r, tt.Texts())
			}
		}
	}
}

func TestHistorySettingsRetention(t *testing.T) {
	root := t.TempDir()
	t.Setenv("APPDATA", root)
	if path, err := config.FilePath(); err != nil || path != filepath.Join(root, "Kurumi", "config.json") {
		t.Fatalf("cannot isolate test preferences: %s: %v", path, err)
	}
	a := newMockApp()
	a.settingsTab = settingsTabHistory
	tt := ui.NewTester(a.viewSettingsWindow, settingsWindowWidth, settingsWindowHeight)
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatalf("%s: %v %v", label, err, tt.Texts())
		}
		tt.Frame()
	}
	click("30 天")
	click("3 天")
	if !tt.HasText("缩减记录保留时间？") || a.cfg.HistoryDays != 30 {
		t.Fatalf("new limit applied without confirmation: %v", tt.Texts())
	}
	click("取消")
	if a.cfg.HistoryDays != 30 {
		t.Fatal("cancel should preserve retention")
	}
	click("30 天")
	click("3 天")
	click("确认调整")
	saved, err := config.Load()
	if err != nil || saved.HistoryDays != 3 {
		t.Fatalf("retention was not saved: %d %v", saved.HistoryDays, err)
	}
}

func TestHistoryConfirmation(t *testing.T) {
	var d historyConfirmation
	count := 0
	ask := func() { d.ask("清理？", "此操作无法撤销。", "确认清理", func() { count++ }) }
	ask()
	tt := ui.NewTester(func(c *ui.Context) { d.show(c) }, settingsWindowWidth, settingsWindowHeight)
	if err := tt.Click("取消"); err != nil {
		t.Fatal(err)
	}
	if count != 0 || d.open {
		t.Fatal("cancel did not discard destructive action")
	}
	tt.Frame()
	ask()
	tt.Frame()
	if err := tt.Click("确认清理"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if count != 1 || d.open {
		t.Fatal("expected exactly one confirmed action")
	}
}

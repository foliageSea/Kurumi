//go:build windows

package app

import (
	"bytes"
	"flag"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
)

var updateScreenshots = flag.Bool("update-screenshots", false, "regenerate the Kurumi dashboard images in website")

func TestBrandDashboard(t *testing.T) {
	for _, tc := range []struct {
		file      string
		dark      bool
		fill, ink ui.Color
	}{
		{"ui.png", false, brandCrimson, ui.Hex("#FFFFFF")},
		{"ui-dark.png", true, brandFlare, brandMidnight},
	} {
		t.Run(tc.file, func(t *testing.T) {
			a := newMockApp()
			a.env.HasActiveChildSession = false
			a.env.ChildSessionID = 0
			a.agentConnected, a.ctrlConnected = false, false
			a.procs, a.logs = nil, nil
			var theme *ui.Theme
			tt := ui.NewTesterWith(func(c *ui.Context) {
				a.view(c)
				theme = c.Theme()
			}, mainWindowWidth, mainWindowHeight, ui.TesterOptions{Dark: tc.dark})
			if theme.Accent != tc.fill || theme.AccentText != tc.ink || theme.InactiveAccent != tc.fill {
				t.Fatal("unexpected primary button or inactive control colors")
			}
			if !*updateScreenshots {
				return
			}
			tt.SetScale(2)
			tt.Frame()
			var buf bytes.Buffer
			if err := png.Encode(&buf, tt.Image()); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join("..", "..", "website", tc.file), buf.Bytes(), 0644); err != nil {
				t.Fatal(err)
			}
		})
	}
}

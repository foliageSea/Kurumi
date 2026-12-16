//go:build windows

package rdphost

import (
	"os"
	"testing"
	"time"
	"unsafe"

	"kurumi/internal/childsession"
	"kurumi/internal/config"
)

func TestRawInputStructSizes64Bit(t *testing.T) {
	if unsafe.Sizeof(uintptr(0)) == 8 {
		if got := unsafe.Sizeof(rawInputHeader{}); got != 24 {
			t.Fatalf("expected rawInputHeader size 24, got %d", got)
		}
		if got := unsafe.Sizeof(rawMouse{}); got != 24 {
			t.Fatalf("expected rawMouse size 24, got %d", got)
		}
		if got := unsafe.Sizeof(rawInputMouse{}); got != 48 {
			t.Fatalf("expected rawInputMouse size 48, got %d", got)
		}
	}
}

func TestEmbeddedBounds(t *testing.T) {
	lay := calcAspectFitLayout(1584, 890, 1600, 900, true, false)
	pre := embeddedBounds(lay, 1584, 890, false)
	if pre.X != -1 || pre.Y != -1 || pre.W != 1586 || pre.H != 892 {
		t.Fatal(pre)
	}
	if got := embeddedBounds(lay, 1584, 890, true); got != lay {
		t.Fatal(got)
	}
}

func TestCalcAspectFitLayout(t *testing.T) {
	// 1. Maximized 1920x1040 viewport with 1280x720 desktop (connected + SmartSizing):
	// scale = 1040/720 = 1.4444 -> 144%, 1843x1037 centered horizontally.
	up := calcAspectFitLayout(1920, 1040, 1280, 720, true, true)
	if up.WantZoom != 144 || up.ScalePct != 144 {
		t.Fatalf("expected 144%% upscale, got %+v", up)
	}
	if up.W != 1843 || up.H != 1037 || up.X != (1920-1843)/2 || up.Y != (1040-1037)/2 {
		t.Fatalf("unexpected upscaled bounds: %+v", up)
	}

	// 2. Same viewport before connection is established: 1:1 centered on dark canvas (no pre-connect zoom).
	pre := calcAspectFitLayout(1920, 1040, 1280, 720, true, false)
	if pre.WantZoom != 100 || pre.W != 1280 || pre.H != 720 || pre.X != 320 || pre.Y != 160 {
		t.Fatalf("unexpected pre-connect bounds: %+v", pre)
	}

	// 3. Smaller non-16:9 viewport (800x600) with 1280x720 desktop:
	// width-constrained 800x450 centered vertically with dark letterboxing.
	down := calcAspectFitLayout(800, 600, 1280, 720, true, true)
	if down.WantZoom != 100 || down.W != 800 || down.H != 450 || down.X != 0 || down.Y != 75 {
		t.Fatalf("unexpected downscaled bounds: %+v", down)
	}

	// 4. SmartSizing disabled on larger viewport: 1:1 centered without scaling.
	native := calcAspectFitLayout(1920, 1040, 1280, 720, false, true)
	if native.WantZoom != 100 || native.W != 1280 || native.H != 720 || native.X != 320 || native.Y != 160 {
		t.Fatalf("unexpected 1:1 bounds: %+v", native)
	}
}

func TestLiveChildSessionHost(t *testing.T) {
	if os.Getenv("KURUMI_LIVE_RDP_TEST") != "1" {
		t.Skip("set KURUMI_LIVE_RDP_TEST=1 to run live child session connection test")
	}

	enabled, err := childsession.IsChildSessionsEnabled()
	if err != nil || !enabled {
		t.Skipf("child sessions not enabled: enabled=%v err=%v", enabled, err)
	}

	connectedCh := make(chan struct{}, 1)
	host := New(Callbacks{
		OnStateChange: func(snap Snapshot) {
			t.Logf("Host state: %s visible=%v err=%q", snap.State, snap.Visible, snap.LastError)
			if snap.State == StateConnected {
				select {
				case connectedCh <- struct{}{}:
				default:
				}
			}
		},
		OnLog: func(level, msg string) {
			t.Logf("[%s] %s", level, msg)
		},
	})

	err = host.Start(Options{
		Title:              "Kurumi Live Test",
		DesktopWidth:       1024,
		DesktopHeight:      768,
		ColorDepth:         32,
		SmartSizing:        true,
		AudioMode:          config.AudioMute,
		EnableHardwareMode: true,
		RedirectClipboard:  true,
		DisableWallpaper:   true,
		StartHidden:        false,
		HideMode:           config.HideModeOffscreen,
	})
	if err != nil {
		t.Fatalf("Host.Start failed: %v", err)
	}
	defer host.Stop()

	select {
	case <-connectedCh:
		cid, active, err := childsession.GetChildSessionID()
		t.Logf("CONNECTED! WTSGetChildSessionId => id=%d active=%v err=%v", cid, active, err)
		if active && cid > 0 {
			procs, _ := childsession.ListSessionProcesses(cid)
			t.Logf("Processes inside child session #%d: %d", cid, len(procs))
			for i := 0; i < min(5, len(procs)); i++ {
				t.Logf("  proc[%d]: %s (PID %d, %s)", i, procs[i].Name, procs[i].PID, childsession.FormatBytes(procs[i].MemoryBytes))
			}
		}
	case <-time.After(15 * time.Second):
		cid, active, _ := childsession.GetChildSessionID()
		t.Fatalf("timed out waiting for child session Connected state; snap=%+v childSID=%d(active=%v)", host.Snapshot(), cid, active)
	}
}

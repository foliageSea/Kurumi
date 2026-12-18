//go:build windows

package childsession

import (
	"fmt"
	"os"
	"testing"
	"time"

	"golang.org/x/sys/windows/registry"
)

func TestRDPFrameLimitRegistry(t *testing.T) {
	// Exercise the value logic without changing the real machine-wide setting.
	path := fmt.Sprintf(`Software\KurumiFrameLimitTest-%d-%d`, os.Getpid(), time.Now().UnixNano())
	k, _, err := registry.CreateKey(registry.CURRENT_USER, path, registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = k.Close()
		if err := registry.DeleteKey(registry.CURRENT_USER, path); err != nil {
			t.Error(err)
		}
	})
	check := func(want RDPFrameLimit) {
		t.Helper()
		got, err := readRDPFrameLimitValue(k)
		if err != nil || got != want {
			t.Fatalf("readRDPFrameLimitValue() = %v, %v; want %v", got, err, want)
		}
	}
	check(RDPFrameDefault)
	for _, enable := range []bool{true, true, false, false} {
		if err := setRDPFrameLimitValue(k, enable); err != nil {
			t.Fatal(err)
		}
		if enable {
			check(RDPFrame60FPS)
			if value, kind, err := k.GetIntegerValue(rdpFrameIntervalValue); err != nil || kind != registry.DWORD || value != 15 {
				t.Fatalf("expected DWORD 15, got %d (kind %d), err %v", value, kind, err)
			}
		} else {
			check(RDPFrameDefault)
		}
	}
	if err := k.SetDWordValue(rdpFrameIntervalValue, 20); err != nil {
		t.Fatal(err)
	}
	check(RDPFrameCustom)
	for _, enable := range []bool{true, false} {
		if err := setRDPFrameLimitValue(k, enable); err == nil {
			t.Fatalf("modified custom value with enable=%v", enable)
		}
	}
	if value, _, err := k.GetIntegerValue(rdpFrameIntervalValue); err != nil || value != 20 {
		t.Fatalf("custom value changed: %d, %v", value, err)
	}
}

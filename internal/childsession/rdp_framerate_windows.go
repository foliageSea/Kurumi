//go:build windows

package childsession

import (
	"errors"
	"fmt"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const (
	rdpHostRegPath        = `SYSTEM\CurrentControlSet\Control\Terminal Server\WinStations`
	rdpFrameIntervalValue = "DWMFRAMEINTERVAL"
	rdpInterval60FPS      = 15 // Microsoft-documented DWORD for a 60 FPS maximum.
)

type RDPFrameLimit uint8

const (
	RDPFrameDefault RDPFrameLimit = iota
	RDPFrame60FPS
	RDPFrameCustom
)

// ReadRDPFrameLimit reports the configured Windows setting, not the current FPS.
func ReadRDPFrameLimit() (RDPFrameLimit, error) {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, rdpHostRegPath, registry.QUERY_VALUE)
	if err != nil {
		return RDPFrameDefault, fmt.Errorf("读取 Windows RDP 帧率设置失败: %w", err)
	}
	defer k.Close()
	return readRDPFrameLimitValue(k)
}

func readRDPFrameLimitValue(k registry.Key) (RDPFrameLimit, error) {
	value, kind, err := k.GetIntegerValue(rdpFrameIntervalValue)
	switch {
	case errors.Is(err, registry.ErrNotExist):
		return RDPFrameDefault, nil
	case errors.Is(err, registry.ErrUnexpectedType):
		return RDPFrameCustom, nil
	case err != nil:
		return RDPFrameDefault, fmt.Errorf("读取 %s 失败: %w", rdpFrameIntervalValue, err)
	case kind == registry.DWORD && value == rdpInterval60FPS:
		return RDPFrame60FPS, nil
	default:
		return RDPFrameCustom, nil
	}
}

// ApplyRDPFrameLimit writes the machine-wide setting, requesting UAC only if needed.
func ApplyRDPFrameLimit(mode string) error {
	err := SetRDPFrameLimit(mode)
	if !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		return err
	}
	return runElevatedHelper("--set-rdp-frame-limit=" + mode)
}

// SetRDPFrameLimit is also the entry point for the elevated helper.
func SetRDPFrameLimit(mode string) error {
	if mode != "60" && mode != "default" {
		return fmt.Errorf("无效的 RDP 帧率模式: %q", mode)
	}
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, rdpHostRegPath, registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		return fmt.Errorf("打开 Windows RDP 帧率设置失败: %w", err)
	}
	defer k.Close()
	return setRDPFrameLimitValue(k, mode == "60")
}

func setRDPFrameLimitValue(k registry.Key, enable bool) error {
	current, err := readRDPFrameLimitValue(k)
	if err != nil {
		return err
	}
	if current == RDPFrameCustom {
		return errors.New("检测到自定义 RDP 帧率设置，Kurumi 不会覆盖或移除它")
	}
	if enable && current == RDPFrameDefault {
		return k.SetDWordValue(rdpFrameIntervalValue, rdpInterval60FPS)
	}
	if !enable && current == RDPFrame60FPS {
		if err := k.DeleteValue(rdpFrameIntervalValue); !errors.Is(err, registry.ErrNotExist) {
			return err
		}
	}
	return nil
}

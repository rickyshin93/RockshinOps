package devices

import (
	"fmt"
	"runtime"

	"github.com/egoist/mygo"
	"rockshinops/internal/displays"
)

// Service exposes the Devices & external Displays MyGo IPC namespace.
type Service struct {
	monitor           *Monitor
	displays          *displays.Controller
	openAccessibility func() error
}

// NewService creates the Devices IPC service backed by monitor and displays.
func NewService(monitor *Monitor, disp *displays.Controller, openAccessibility func() error) *Service {
	return &Service{
		monitor:           monitor,
		displays:          disp,
		openAccessibility: openAccessibility,
	}
}

func (s *Service) Devices() DeviceState             { return s.monitor.Snapshot() }
func (s *Service) RefreshDevices() DeviceState      { s.monitor.Start(); return s.monitor.Refresh() }
func (s *Service) ScanWiFi() ([]WiFiNetwork, error) { return s.monitor.Scan() }
func (s *Service) DeviceAction(action, id string, value float64) (DeviceState, error) {
	return s.monitor.Act(action, id, value)
}
func (s *Service) DisplayControls(force bool) displays.DisplayControls {
	return s.displays.Snapshot(force)
}
func (s *Service) SetDisplayLevel(id, control string, percent int) (displays.DisplayControls, error) {
	return s.displays.Set(id, control, percent)
}
func (s *Service) OpenDeviceSettings(section string) error {
	if runtime.GOOS != "darwin" {
		return fmt.Errorf("device settings are available on macOS only")
	}
	if section == "accessibility" {
		if s.openAccessibility == nil {
			return fmt.Errorf("accessibility settings unavailable")
		}
		return s.openAccessibility()
	}
	urls := map[string]string{
		"wifi":             "x-apple.systempreferences:com.apple.wifi-settings-extension",
		"bluetooth":        "x-apple.systempreferences:com.apple.BluetoothSettings",
		"audio":            "x-apple.systempreferences:com.apple.Sound-Settings.extension",
		"location":         "x-apple.systempreferences:com.apple.settings.PrivacySecurity.extension?Privacy_LocationServices",
		"bluetoothPrivacy": "x-apple.systempreferences:com.apple.settings.PrivacySecurity.extension?Privacy_Bluetooth",
	}
	url, ok := urls[section]
	if !ok {
		return fmt.Errorf("unknown device settings section %q", section)
	}
	return mygo.Shell.OpenExternal(url)
}

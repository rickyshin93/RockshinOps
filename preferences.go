package main

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/egoist/mygo"
	"rockshinops/internal/localization"
	"rockshinops/internal/metrics"
	"rockshinops/internal/storage"
	"rockshinops/internal/trayimage"
)

type BatteryIconPreferences struct {
	Style         string `json:"style"`
	ShowPercent   bool   `json:"showPercent"`
	LowPowerColor bool   `json:"lowPowerColor"`
}

func (p BatteryIconPreferences) hidden() bool {
	return p.Style == "none" && !p.ShowPercent
}

type Preferences struct {
	ChargeManagement     bool                   `json:"chargeManagement"`
	EnergyThreshold      int                    `json:"energyThreshold"`
	BatteryIcon          BatteryIconPreferences `json:"batteryIcon"`
	Alerts               AlertPreferences       `json:"alerts"`
	DisplayKeys          bool                   `json:"displayKeys"`
	UpdateUseSystemProxy bool                   `json:"updateUseSystemProxy"`
	Language             string                 `json:"language"`
	MenuBarItems         []string               `json:"menuBarItems"`
	SidebarTools         SidebarTools           `json:"sidebarTools"`
}

type SidebarTools struct {
	Calculator bool `json:"calculator"`
	Clipboard  bool `json:"clipboard"`
}

// Copy only the two settings files from the former app directory. Keep the
// originals for older installations and never replace newer saved settings.
func migrateConfigDirectory(root string) (string, error) {
	directory := filepath.Join(root, "RockshinOps")
	for _, name := range []string{"preferences.json", "menu-bar.json"} {
		target := filepath.Join(directory, name)
		if _, err := os.Stat(target); err == nil {
			continue
		} else if !errors.Is(err, os.ErrNotExist) {
			return "", fmt.Errorf("inspect settings %s: %w", name, err)
		}
		data, err := os.ReadFile(filepath.Join(root, "LocalOps", name))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return "", fmt.Errorf("read legacy settings %s: %w", name, err)
		}
		if !json.Valid(data) {
			return "", fmt.Errorf("migrate settings %s: invalid JSON", name)
		}
		if err := os.MkdirAll(directory, 0700); err != nil {
			return "", fmt.Errorf("create settings directory: %w", err)
		}
		if err := os.WriteFile(target+".tmp", data, 0600); err != nil {
			return "", fmt.Errorf("copy settings %s: %w", name, err)
		}
		if err := os.Rename(target+".tmp", target); err != nil {
			return "", fmt.Errorf("install settings %s: %w", name, err)
		}
	}
	return directory, nil
}

func validatePreferences(p Preferences) error {
	if p.EnergyThreshold < 0 || p.EnergyThreshold >= energyLevels {
		return fmt.Errorf("unknown energy threshold: %d", p.EnergyThreshold)
	}
	switch p.Language {
	case "system", "en", "zh":
	default:
		return fmt.Errorf("unknown language: %q", p.Language)
	}
	switch p.BatteryIcon.Style {
	case "none", "rockshin", "status", "macos", "color", "ios":
	default:
		return fmt.Errorf("unknown battery icon style: %q", p.BatteryIcon.Style)
	}
	if p.MenuBarItems == nil {
		return fmt.Errorf("menuBarItems must be an array")
	}
	seen := map[string]bool{}
	for _, item := range p.MenuBarItems {
		switch item {
		case "disk", "cpu", "memory", "gpu", "network", "battery":
		default:
			return fmt.Errorf("unknown menu-bar item: %q", item)
		}
		if seen[item] {
			return fmt.Errorf("duplicate menu-bar item: %s", item)
		}
		seen[item] = true
	}
	return nil
}

func readPreferences(path string, defaults Preferences) (Preferences, error) {
	data, err := os.ReadFile(path)
	p := defaults
	if errors.Is(err, os.ErrNotExist) {
		p.MenuBarItems = append([]string{}, defaults.MenuBarItems...)
		return p, nil
	}
	if err != nil {
		return Preferences{}, fmt.Errorf("read preferences: %w", err)
	}
	p.MenuBarItems = nil
	if err = json.Unmarshal(data, &p); err == nil {
		err = validatePreferences(p)
	}
	if err != nil {
		return Preferences{}, fmt.Errorf("invalid preferences: %w", err)
	}
	return p, nil
}

func (s *System) savePreferences(p Preferences) error {
	path := s.preferencesPath
	if err := validatePreferences(p); err != nil {
		return err
	}
	data, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return fmt.Errorf("create preferences directory: %w", err)
	}
	if err := os.WriteFile(path+".tmp", append(data, '\n'), 0600); err != nil {
		return fmt.Errorf("write preferences: %w", err)
	}
	if !p.ChargeManagement && s.charge.original != 0 {
		if err := s.charge.endSession(nil, true); err != nil {
			if cleanup := os.Remove(path + ".tmp"); cleanup != nil {
				err = errors.Join(err, cleanup)
			}
			return fmt.Errorf("%s: %w", localization.T("未能恢复原充电上限"), err)
		}
	}
	if err := os.Rename(path+".tmp", path); err != nil {
		return fmt.Errorf("save preferences: %w", err)
	}
	return nil
}

func (s *System) Preferences() Preferences {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.preferences
	p.MenuBarItems = append([]string{}, p.MenuBarItems...)
	return p
}

func (s *System) SavePreferences(p Preferences) (Preferences, error) {
	// Serialize the restore and preference commit with panel actions and sampling.
	// Do not hold the monitor lock while a restore is waiting for authorization.
	s.charge.mu.Lock()
	changed := s.charge.enabled != p.ChargeManagement
	if err := s.savePreferences(p); err != nil {
		s.charge.mu.Unlock()
		return Preferences{}, err
	}
	s.charge.enabled = p.ChargeManagement
	s.mu.Lock()
	if p.DisplayKeys != s.preferences.DisplayKeys {
		s.displays.Enable(p.DisplayKeys)
	}
	if p.Alerts != s.preferences.Alerts {
		s.monitor.SetBackgroundProcesses(p.Alerts.CPU)
		s.alerts.resetDisabled(p.Alerts)
	}
	s.preferences = p
	s.preferences.MenuBarItems = append([]string{}, p.MenuBarItems...)
	frame, publish := s.trayFrameLocked(s.monitor.Current())
	s.mu.Unlock()
	s.charge.mu.Unlock()
	if publish != nil {
		publish(frame)
	}
	if changed {
		notifyChargePolicyChanged()
	}
	return p, nil
}

type menuBarReading struct{ label, value, symbol string }

// menuBarReadings is shared by the text title and the macOS icon image, which omits labels.
func menuBarReadings(items []string, s metrics.Snapshot) []menuBarReading {
	readings := make([]menuBarReading, 0, len(items))
	for _, item := range items {
		r := menuBarReading{value: "—"}
		switch item {
		case "disk":
			r.symbol = "internaldrive"
			if s.Disk.CapacityError == "" && s.Disk.Volume.Total > 0 {
				r.value = storage.FormatCapacity(s.Disk.Volume.Available)
			}
			if len(items) > 1 {
				r.label = localization.T("磁盘 ")
			}
		case "cpu":
			r.symbol, r.label = "cpu", "CPU "
			if s.CPU.Ready && s.CPU.Error == "" {
				r.value = fmt.Sprintf("%.0f%%", s.CPU.Usage)
			}
		case "memory":
			r.symbol, r.label = "memorychip", localization.T("内存 ")
			if s.Memory.Error == "" && s.Memory.Total > 0 {
				r.value = fmt.Sprintf("%.0f%%", float64(s.Memory.Used)/float64(s.Memory.Total)*100)
			}
		case "gpu":
			r.symbol, r.label = "cube", "GPU "
			if s.GPU.Available && s.GPU.Error == "" {
				r.value = fmt.Sprintf("%.0f%%", s.GPU.Usage)
			}
		case "network":
			r.symbol, r.label = "network", localization.T("网速 ")
			if s.Network.Ready && s.Network.Error == "" {
				r.value = "↓" + menuBarRate(s.Network.Download) + " ↑" + menuBarRate(s.Network.Upload)
			}
		case "battery":
			r.symbol, r.label = batterySymbol(s.Battery), localization.T("电池 ")
			if s.Battery.Present && s.Battery.Error == "" {
				r.value = fmt.Sprintf("%.0f%%", s.Battery.Percent)
			}
		}
		readings = append(readings, r)
	}
	return readings
}

func batterySymbol(b metrics.Battery) string {
	if b.Present && b.Error == "" && b.Charging {
		return "battery.100percent.bolt"
	}
	return "battery.0percent"
}

func menuBarTitle(p Preferences, s metrics.Snapshot) string {
	parts := make([]string, 0, len(p.MenuBarItems))
	for _, r := range menuBarReadings(p.MenuBarItems, s) {
		parts = append(parts, r.label+r.value)
	}
	return strings.Join(parts, " · ")
}

func batteryAppearance(p BatteryIconPreferences, b metrics.Battery) trayimage.Battery {
	return trayimage.Battery{
		Style: p.Style, HidePercent: !p.ShowPercent,
		Plugged:  b.Present && b.Error == "" && b.ExternalPower && !b.Charging,
		LowPower: p.LowPowerColor && trayimage.LowPowerMode(),
	}
}

func menuBarImage(items []string, s metrics.Snapshot, awake bool, appearance trayimage.Battery) []byte {
	readings := menuBarReadings(items, s)
	tray := make([]trayimage.Item, len(readings))
	for i, r := range readings {
		tray[i] = trayimage.Item{Symbol: r.symbol, Text: r.value}
		if items[i] == "battery" {
			tray[i].Battery = appearance
		}
	}
	if awake {
		tray = append(tray, trayimage.Item{Symbol: "cup.and.saucer.fill"})
	}
	png, err := trayimage.Render(tray)
	if err != nil {
		return nil
	}
	return png
}

// MenuBarPreview is what the menu bar would show for the latest sample.
type MenuBarPreview struct {
	Image string `json:"image"`
	Text  string `json:"text"`
}

// MenuBarPreview renders items against the latest snapshot without saving them.
func (s *System) MenuBarPreview(items []string, battery BatteryIconPreferences) MenuBarPreview {
	snapshot := s.monitor.Current()
	var appearance trayimage.Battery
	if i := slices.Index(items, "battery"); i >= 0 && runtime.GOOS == "darwin" {
		if battery.hidden() {
			items = slices.Delete(slices.Clone(items), i, i+1)
		} else {
			appearance = batteryAppearance(battery, snapshot.Battery)
		}
	}
	preview := MenuBarPreview{Text: menuBarTitle(Preferences{MenuBarItems: items}, snapshot)}
	if png := menuBarImage(items, snapshot, false, appearance); png != nil {
		preview.Image = "data:image/png;base64," + base64.StdEncoding.EncodeToString(png)
	}
	return preview
}

func menuBarRate(v float64) string {
	if v >= 1e9 {
		return fmt.Sprintf("%.1fGB/s", v/1e9)
	}
	if v >= 1e6 {
		return fmt.Sprintf("%.1fMB/s", v/1e6)
	}
	if v >= 1e3 {
		return fmt.Sprintf("%.0fKB/s", v/1e3)
	}
	return fmt.Sprintf("%.0fB/s", v)
}

func applyLanguage(language string) {
	if language == "system" {
		language = ""
	}
	mygo.App.SetLocale(language)
}

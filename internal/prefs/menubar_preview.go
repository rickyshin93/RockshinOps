package prefs

import (
	"encoding/base64"
	"fmt"
	"runtime"
	"slices"
	"strings"

	"rockshinops/internal/localization"
	"rockshinops/internal/metrics"
	"rockshinops/internal/storage"
	"rockshinops/internal/trayimage"
)

type MenuBarReading struct {
	Label   string
	Value   string
	Symbol  string
	battery bool
}

type Readings []MenuBarReading

// MenuBarReadings is shared by the text title and the macOS icon image, which omits labels.
func MenuBarReadings(items []string, s metrics.Snapshot) Readings {
	readings := make(Readings, 0, len(items))
	for _, item := range items {
		r := MenuBarReading{Value: "—"}
		switch item {
		case "disk":
			r.Symbol = "internaldrive"
			if s.Disk.CapacityError == "" && s.Disk.Volume.Total > 0 {
				r.Value = storage.FormatCapacity(s.Disk.Volume.Available)
			}
			if len(items) > 1 {
				r.Label = localization.T("磁盘 ")
			}
		case "cpu":
			r.Symbol, r.Label = "cpu", "CPU "
			if s.CPU.Ready && s.CPU.Error == "" {
				r.Value = fmt.Sprintf("%.0f%%", s.CPU.Usage)
			}
		case "memory":
			r.Symbol, r.Label = "memorychip", localization.T("内存 ")
			if s.Memory.Error == "" && s.Memory.Total > 0 {
				r.Value = fmt.Sprintf("%.0f%%", float64(s.Memory.Used)/float64(s.Memory.Total)*100)
			}
		case "gpu":
			r.Symbol, r.Label = "cube", "GPU "
			if s.GPU.Available && s.GPU.Error == "" {
				r.Value = fmt.Sprintf("%.0f%%", s.GPU.Usage)
			}
		case "network":
			r.Symbol, r.Label = "network", localization.T("网速 ")
			if s.Network.Ready && s.Network.Error == "" {
				r.Value = "↓" + MenuBarRate(s.Network.Download) + " ↑" + MenuBarRate(s.Network.Upload)
			}
		case "battery":
			r.battery = true
			r.Symbol, r.Label = BatterySymbol(s.Battery), localization.T("电池 ")
			if s.Battery.Present && s.Battery.Error == "" {
				r.Value = fmt.Sprintf("%.0f%%", s.Battery.Percent)
			}
		}
		readings = append(readings, r)
	}
	return readings
}

func BatterySymbol(b metrics.Battery) string {
	if b.Present && b.Error == "" && b.Charging {
		return "battery.100percent.bolt"
	}
	return "battery.0percent"
}

func (readings Readings) Title() string {
	if len(readings) == 1 {
		return readings[0].Label + readings[0].Value
	}
	const separator = " · "
	size := max(len(readings)-1, 0) * len(separator)
	for _, r := range readings {
		size += len(r.Label) + len(r.Value)
	}
	var title strings.Builder
	title.Grow(size)
	for i, r := range readings {
		if i > 0 {
			title.WriteString(separator)
		}
		title.WriteString(r.Label)
		title.WriteString(r.Value)
	}
	return title.String()
}

func BatteryAppearance(p BatteryIconPreferences, b metrics.Battery) trayimage.Battery {
	return trayimage.Battery{
		Style: p.Style, HidePercent: !p.ShowPercent,
		Plugged:  b.Present && b.Error == "" && b.ExternalPower && !b.Charging,
		LowPower: p.LowPowerColor && trayimage.LowPowerMode(),
	}
}

func (readings Readings) Image(awake bool, appearance trayimage.Battery) []byte {
	tray := make([]trayimage.Item, len(readings))
	for i, r := range readings {
		tray[i] = trayimage.Item{Symbol: r.Symbol, Text: r.Value}
		if r.battery {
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
func (s *Store) MenuBarPreview(items []string, batteryIcon BatteryIconPreferences) MenuBarPreview {
	var snapshot metrics.Snapshot
	if s.hooks.CurrentSnapshot != nil {
		snapshot = s.hooks.CurrentSnapshot()
	}
	var appearance trayimage.Battery
	if i := slices.Index(items, "battery"); i >= 0 && runtime.GOOS == "darwin" {
		if batteryIcon.Hidden() {
			items = slices.Delete(slices.Clone(items), i, i+1)
		} else {
			appearance = BatteryAppearance(batteryIcon, snapshot.Battery)
		}
	}
	readings := MenuBarReadings(items, snapshot)
	preview := MenuBarPreview{Text: readings.Title()}
	if png := readings.Image(false, appearance); png != nil {
		preview.Image = "data:image/png;base64," + base64.StdEncoding.EncodeToString(png)
	}
	return preview
}

func MenuBarRate(v float64) string {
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

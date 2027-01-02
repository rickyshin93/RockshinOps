package main

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"

	"rockshinops/internal/battery"
	"rockshinops/internal/calculator"
	"rockshinops/internal/clipboard"
	"rockshinops/internal/launcher"
	"rockshinops/internal/menubar"
	"rockshinops/internal/metrics"
	"rockshinops/internal/prefs"
	"rockshinops/internal/screenshot"
)

//go:embed rockshinops.json
var configJSON []byte

type Config struct {
	Screenshot                      screenshot.Config               `json:"screenshot"`
	DefaultAlerts                   prefs.AlertPreferences          `json:"defaultAlerts"`
	AlertRules                      AlertRules                      `json:"alertRules"`
	AppEnergy                       battery.AppEnergyConfig         `json:"appEnergy"`
	BatteryHealthIntervalSeconds    int                             `json:"batteryHealthIntervalSeconds"`
	ChargeHelperIdleSeconds         int                             `json:"chargeHelperIdleSeconds"`
	ChargeConfirmationSeconds       int                             `json:"chargeConfirmationSeconds"`
	CustomChargeMinimum             int                             `json:"customChargeMinimum"`
	DefaultChargeManagement         bool                            `json:"defaultChargeManagement"`
	DefaultDisplayKeys              bool                            `json:"defaultDisplayKeys"`
	DisplayStepPercent              int                             `json:"displayStepPercent"`
	DeviceRefreshSeconds            int                             `json:"deviceRefreshSeconds"`
	DefaultOpenAtLogin              bool                            `json:"defaultOpenAtLogin"`
	ConnectionSampleIntervalSeconds int                             `json:"connectionSampleIntervalSeconds"`
	MenuBarManager                  menubar.Settings                `json:"menuBarManager"`
	DefaultUpdateUseSystemProxy     bool                            `json:"defaultUpdateUseSystemProxy"`
	DefaultLanguage                 string                          `json:"defaultLanguage"`
	UpdateIntervalSeconds           int                             `json:"updateIntervalSeconds"`
	DefaultBatteryIcon              prefs.BatteryIconPreferences    `json:"defaultBatteryIcon"`
	DefaultMenuBarItems             []string                        `json:"defaultMenuBarItems"`
	DefaultSidebarTools             prefs.SidebarTools              `json:"defaultSidebarTools"`
	SampleIntervalSeconds           int                             `json:"sampleIntervalSeconds"`
	MetricsIntervalSeconds          int                             `json:"metricsIntervalSeconds"`
	ProcessIntervalSeconds          int                             `json:"processIntervalSeconds"`
	HistorySeconds                  int                             `json:"historySeconds"`
	ConnectionTimeoutSeconds        int                             `json:"connectionTimeoutSeconds"`
	MachineInfoTimeoutSeconds       int                             `json:"machineInfoTimeoutSeconds"`
	MenuBarQuitTimeoutSeconds       int                             `json:"menuBarQuitTimeoutSeconds"`
	PowerAssertionIntervalSeconds   int                             `json:"powerAssertionIntervalSeconds"`
	DefaultAwakeRules               awakeRules                      `json:"defaultAwakeRules"`
	KeepAwakeMinutes                []int                           `json:"keepAwakeMinutes"`
	KeepAwakeExtendMinutes          int                             `json:"keepAwakeExtendMinutes"`
	ClipboardHistory                clipboard.Config                `json:"clipboardHistory"`
	CleanupIdleDays                 int                             `json:"cleanupIdleDays"`
	CleanupDownloadMinBytes         int64                           `json:"cleanupDownloadMinBytes"`
	ScanTargets                     map[string][]metrics.ScanTarget `json:"scanTargets"`
	Launcher                        launcher.Config                 `json:"launcher"`
	CalculatorFormat                calculator.CalculatorFormat     `json:"calculatorFormat"`
}

func (c Config) defaultPreferences() prefs.Preferences {
	return prefs.Preferences{
		Alerts:               c.DefaultAlerts,
		ChargeManagement:     c.DefaultChargeManagement,
		EnergyThreshold:      c.AppEnergy.DefaultLevel,
		DisplayKeys:          c.DefaultDisplayKeys,
		UpdateUseSystemProxy: c.DefaultUpdateUseSystemProxy,
		Language:             c.DefaultLanguage,
		MenuBarItems:         c.DefaultMenuBarItems,
		BatteryIcon:          c.DefaultBatteryIcon,
		SidebarTools:         c.DefaultSidebarTools,
	}
}

func (c Config) batteryConfig() battery.Config {
	return battery.Config{
		CustomMin:                 c.CustomChargeMinimum,
		ConfirmationSeconds:       c.ChargeConfirmationSeconds,
		HelperCheckSeconds:        c.PowerAssertionIntervalSeconds,
		MetricsIntervalSeconds:    c.MetricsIntervalSeconds,
		MachineInfoTimeoutSeconds: c.MachineInfoTimeoutSeconds,
		HealthIntervalSeconds:     c.BatteryHealthIntervalSeconds,
		AppEnergy:                 c.AppEnergy,
	}
}

func parseConfig(data []byte) (Config, error) {
	var c Config
	if err := json.Unmarshal(data, &c); err != nil {
		return c, fmt.Errorf("invalid rockshinops.json: %w", err)
	}
	if err := c.Screenshot.Validate(); err != nil {
		return c, fmt.Errorf("rockshinops.json: screenshot: %w", err)
	}
	if err := c.MenuBarManager.Validate(); err != nil {
		return c, fmt.Errorf("rockshinops.json: %w", err)
	}
	if !c.AppEnergy.Valid() {
		return c, fmt.Errorf("rockshinops.json: invalid appEnergy settings")
	}
	if err := c.CalculatorFormat.Validate(); err != nil {
		return c, fmt.Errorf("rockshinops.json: calculatorFormat: %w", err)
	}
	if c.ConnectionSampleIntervalSeconds <= 0 || c.ConnectionSampleIntervalSeconds >= c.ConnectionTimeoutSeconds {
		return c, fmt.Errorf("rockshinops.json: connectionSampleIntervalSeconds must be positive and less than connectionTimeoutSeconds")
	}
	if c.DisplayStepPercent < 1 || c.DisplayStepPercent > 100 {
		return c, fmt.Errorf("rockshinops.json: displayStepPercent must be between 1 and 100")
	}
	if c.DeviceRefreshSeconds <= 0 {
		return c, fmt.Errorf("rockshinops.json: deviceRefreshSeconds must be positive")
	}
	if c.SampleIntervalSeconds <= 0 {
		return c, fmt.Errorf("rockshinops.json: sampleIntervalSeconds must be positive")
	}
	if c.UpdateIntervalSeconds <= 0 {
		return c, fmt.Errorf("rockshinops.json: updateIntervalSeconds must be positive")
	}
	if c.MachineInfoTimeoutSeconds <= 0 {
		return c, fmt.Errorf("rockshinops.json: machineInfoTimeoutSeconds must be positive")
	}
	if c.MenuBarQuitTimeoutSeconds <= 0 {
		return c, fmt.Errorf("rockshinops.json: menuBarQuitTimeoutSeconds must be positive")
	}
	if c.MetricsIntervalSeconds <= 0 || c.ProcessIntervalSeconds <= 0 || c.HistorySeconds < 3600 || c.ConnectionTimeoutSeconds <= 0 {
		return c, fmt.Errorf("rockshinops.json: monitoring parameters must be positive; historySeconds must be at least 3600")
	}
	if c.PowerAssertionIntervalSeconds <= 0 {
		return c, fmt.Errorf("rockshinops.json: powerAssertionIntervalSeconds must be positive")
	}
	r := c.AlertRules
	if c.CustomChargeMinimum < 10 || c.CustomChargeMinimum > 79 {
		return c, fmt.Errorf("rockshinops.json: customChargeMinimum must be between 10 and 79")
	}
	if c.ChargeHelperIdleSeconds < 1 || c.ChargeHelperIdleSeconds > 300 {
		return c, fmt.Errorf("rockshinops.json: chargeHelperIdleSeconds must be between 1 and 300")
	}
	if c.ChargeConfirmationSeconds <= c.MetricsIntervalSeconds {
		return c, fmt.Errorf("rockshinops.json: chargeConfirmationSeconds must exceed metricsIntervalSeconds")
	}
	if c.BatteryHealthIntervalSeconds <= 0 {
		return c, fmt.Errorf("rockshinops.json: batteryHealthIntervalSeconds must be positive")
	}
	if r.CPUPercent <= 0 || r.CPUSeconds <= 0 || r.DiskGB <= 0 || r.DiskSeconds <= 0 || r.PowerWatts <= 0 || r.PowerSeconds <= 0 || r.RecoverySeconds <= 0 || r.BatteryCelsius <= 0 || r.BatterySeconds <= 0 {
		return c, fmt.Errorf("rockshinops.json: alertRules thresholds and durations must be positive")
	}
	if err := c.DefaultAwakeRules.validate(); err != nil {
		return c, fmt.Errorf("rockshinops.json: defaultAwakeRules: %w", err)
	}
	if len(c.KeepAwakeMinutes) == 0 {
		return c, fmt.Errorf("rockshinops.json: keepAwakeMinutes is required")
	}
	previous := 0
	for _, minutes := range c.KeepAwakeMinutes {
		if minutes <= previous || minutes > 24*60 {
			return c, fmt.Errorf("rockshinops.json: keepAwakeMinutes must be increasing positive durations up to 24 hours")
		}
		previous = minutes
	}
	if c.KeepAwakeExtendMinutes <= 0 || c.KeepAwakeExtendMinutes > 24*60 {
		return c, fmt.Errorf("rockshinops.json: keepAwakeExtendMinutes must be positive and at most 24 hours")
	}
	clipboard := c.ClipboardHistory
	if clipboard.PasteFocusTimeoutMilliseconds <= 0 || clipboard.PollMilliseconds <= 0 || clipboard.MaxEntries <= 0 || clipboard.MaxSnippets <= 0 || clipboard.MaxItemBytes <= 0 || clipboard.MaxImageBytes <= 0 ||
		int64(max(clipboard.MaxItemBytes, clipboard.MaxImageBytes)) > clipboard.MaxHistoryBytes || max(clipboard.MaxImageBytes, clipboard.MaxItemBytes) > 1<<31-1 {
		return c, fmt.Errorf("rockshinops.json: clipboard history requires positive limits and room for an individual entry")
	}
	if c.Launcher.UsageLimit <= 0 || c.Launcher.UsageHalfLifeDays <= 0 {
		return c, fmt.Errorf("rockshinops.json: launcher usage limits must be positive")
	}
	if c.Launcher.FileRebuildMinutes <= 0 {
		return c, fmt.Errorf("rockshinops.json: launcher.fileRebuildMinutes must be positive")
	}
	if len(c.Launcher.FileWatchRetrySeconds) == 0 {
		return c, fmt.Errorf("rockshinops.json: launcher.fileWatchRetrySeconds is required")
	}
	previous = 0
	for _, seconds := range c.Launcher.FileWatchRetrySeconds {
		if seconds <= previous || seconds > 24*60*60 {
			return c, fmt.Errorf("rockshinops.json: launcher.fileWatchRetrySeconds must increase from a positive delay up to 24 hours")
		}
		previous = seconds
	}
	for _, dir := range c.Launcher.FileResumePaths {
		if !filepath.IsLocal(dir) || dir == "." {
			return c, fmt.Errorf("rockshinops.json: launcher.fileResumePaths must be below the home directory")
		}
	}
	if err := c.Launcher.DefaultAppearance.Validate(); err != nil {
		return c, fmt.Errorf("rockshinops.json: launcher.defaultAppearance: %w", err)
	}
	if len(c.ScanTargets) == 0 {
		return c, fmt.Errorf("rockshinops.json: scanTargets is required")
	}
	if c.CleanupIdleDays < 1 || c.CleanupIdleDays > 3650 || c.CleanupDownloadMinBytes < 1 {
		return c, fmt.Errorf("rockshinops.json: invalid quick cleanup thresholds")
	}
	if err := prefs.Validate(c.defaultPreferences()); err != nil {
		return c, fmt.Errorf("rockshinops.json: %w", err)
	}
	for _, platform := range []string{"darwin", "windows", "linux"} {
		if c.Launcher.DefaultShortcut[platform] == "" {
			return c, fmt.Errorf("rockshinops.json: launcher.defaultShortcut.%s is required", platform)
		}
		if _, ok := c.Launcher.Files[platform]; !ok {
			return c, fmt.Errorf("rockshinops.json: launcher.files.%s is required", platform)
		}
		targets := c.ScanTargets[platform]
		if len(targets) == 0 {
			return c, fmt.Errorf("rockshinops.json: scanTargets.%s is required", platform)
		}
		for _, target := range targets {
			if target.Name == "" || !(filepath.IsAbs(target.Path) || strings.HasPrefix(target.Path, "~/")) {
				return c, fmt.Errorf("rockshinops.json: each scan target requires a name and an absolute or ~/ path")
			}
			switch target.Cleanup {
			case "":
			case "idle", "downloads", "review":
				if !strings.HasPrefix(target.Path, "~/") || !filepath.IsLocal(strings.TrimPrefix(target.Path, "~/")) || strings.TrimPrefix(target.Path, "~/") == "." {
					return c, fmt.Errorf("rockshinops.json: quick cleanup targets must be below the home directory")
				}
			default:
				return c, fmt.Errorf("rockshinops.json: unknown quick cleanup mode %q", target.Cleanup)
			}
		}
	}

	return c, nil
}

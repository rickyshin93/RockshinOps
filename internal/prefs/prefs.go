package prefs

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/egoist/mygo"
	"rockshinops/internal/battery"
	"rockshinops/internal/localization"
	"rockshinops/internal/localjson"
	"rockshinops/internal/metrics"
)

type AlertPreferences struct {
	CPU         bool `json:"cpu"`
	Disk        bool `json:"disk"`
	Power       bool `json:"power"`
	BatteryHeat bool `json:"batteryHeat"`
	Charged     bool `json:"charged"`
}

type BatteryIconPreferences struct {
	Style         string `json:"style"`
	ShowPercent   bool   `json:"showPercent"`
	LowPowerColor bool   `json:"lowPowerColor"`
}

func (p BatteryIconPreferences) Hidden() bool {
	return p.Style == "none" && !p.ShowPercent
}

type SidebarTools struct {
	Calculator bool `json:"calculator"`
	Clipboard  bool `json:"clipboard"`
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

// ChargeRestorer is the lock-free seam Preferences uses to disable charge
// management and restore hardware limits before committing preferences to disk.
type ChargeRestorer interface {
	Enabled() bool
	BeginDisableAndRestore() (changed bool, rollback func() error, err error)
	SetEnabled(bool) bool
}

// Hooks lets the application shell observe committed preference changes
// without sharing internal locks across modules.
type Hooks struct {
	CurrentSnapshot       func() metrics.Snapshot
	OnChanged             func(prev, next Preferences)
	OnChargePolicyChanged func()
}

// Store owns validated preference persistence, startup login-item state, and
// lock-free coordination with battery restoration.
type Store struct {
	path    string
	charge  ChargeRestorer
	startup *Startup
	hooks   Hooks

	writeMu sync.Mutex
	mu      sync.Mutex
	current Preferences
}

func NewStore(path string, initial Preferences, startup *Startup, charge ChargeRestorer, hooks Hooks) *Store {
	copyInitial := clonePreferences(initial)
	return &Store{
		path:    path,
		charge:  charge,
		startup: startup,
		hooks:   hooks,
		current: copyInitial,
	}
}

func clonePreferences(p Preferences) Preferences {
	p.MenuBarItems = append([]string{}, p.MenuBarItems...)
	return p
}

func (s *Store) Current() Preferences {
	s.mu.Lock()
	defer s.mu.Unlock()
	return clonePreferences(s.current)
}

func (s *Store) Save(p Preferences) (Preferences, error) {
	// Serialize preference writes and downstream side effects in strict commit order
	// without holding Store.mu or Battery's mutex across the seam.
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	changed, err := s.writeAndSyncCharge(p)
	if err != nil {
		return Preferences{}, err
	}
	s.mu.Lock()
	prev := clonePreferences(s.current)
	s.current = clonePreferences(p)
	s.mu.Unlock()

	if s.hooks.OnChanged != nil {
		s.hooks.OnChanged(prev, clonePreferences(p))
	}
	if changed {
		if s.hooks.OnChargePolicyChanged != nil {
			s.hooks.OnChargePolicyChanged()
		} else {
			battery.NotifyPolicyChanged()
		}
	}
	return clonePreferences(p), nil
}

func (s *Store) writeAndSyncCharge(p Preferences) (bool, error) {
	if err := Validate(p); err != nil {
		return false, err
	}
	data, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return false, err
	}
	tmp, err := localjson.Stage(s.path, append(data, '\n'))
	if err != nil {
		return false, fmt.Errorf("write preferences: %w", err)
	}
	changed := false
	var rollbackCharge func() error
	// Restore hardware limits via the lock-free Battery seam before committing disk preferences.
	if !p.ChargeManagement && s.charge != nil && s.charge.Enabled() {
		restored, rb, err := s.charge.BeginDisableAndRestore()
		if err != nil {
			return false, fmt.Errorf("%s: %w", localization.T("未能恢复原充电上限"), errors.Join(err, os.Remove(tmp)))
		}
		changed = restored
		rollbackCharge = rb
	}
	if err := localjson.Commit(tmp, s.path); err != nil {
		if rollbackCharge != nil {
			if rbErr := rollbackCharge(); rbErr != nil {
				err = errors.Join(err, rbErr)
			}
		}
		return false, fmt.Errorf("save preferences: %w", err)
	}
	if p.ChargeManagement && s.charge != nil {
		changed = s.charge.SetEnabled(true)
	}
	return changed, nil
}

func (s *Store) StartupSettings() StartupSettings {
	if s.startup == nil {
		return StartupSettings{}
	}
	return s.startup.Settings()
}

func (s *Store) SetOpenAtLogin(enabled bool) StartupSettings {
	if s.startup == nil {
		return StartupSettings{}
	}
	return s.startup.SetOpenAtLogin(enabled)
}

func (s *Store) IPC() *Service { return &Service{store: s} }

// Copy only the two settings files from the former app directory. Keep the
// originals for older installations and never replace newer saved settings.
func MigrateConfigDirectory(root string) (string, error) {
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
		if err := localjson.WriteBytes(target, data); err != nil {
			return "", fmt.Errorf("copy settings %s: %w", name, err)
		}
	}
	return directory, nil
}

func Validate(p Preferences) error {
	if p.EnergyThreshold < 0 || p.EnergyThreshold >= battery.EnergyLevels {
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

func Read(path string, defaults Preferences) (Preferences, error) {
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
		err = Validate(p)
	}
	if err != nil {
		return Preferences{}, fmt.Errorf("invalid preferences: %w", err)
	}
	return p, nil
}

func ApplyLanguage(language string) {
	if language == "system" {
		language = ""
	}
	mygo.App.SetLocale(language)
}

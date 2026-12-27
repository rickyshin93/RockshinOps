package battery

import (
	"cmp"
	"slices"
	"sync"
	"time"
)

const EnergyLevels = 3

// AppEnergyConfig configures macOS SystemStats energy coalition sampling.
type AppEnergyConfig struct {
	WindowSeconds  int       `json:"windowSeconds"`
	RefreshSeconds int       `json:"refreshSeconds"`
	MaxGroups      int       `json:"maxGroups"`
	Thresholds     []float64 `json:"thresholds"`
	DefaultLevel   int       `json:"defaultLevel"`
}

// Valid reports whether all energy config fields satisfy their invariants.
func (c AppEnergyConfig) Valid() bool {
	t := c.Thresholds
	return c.RefreshSeconds > 0 && c.WindowSeconds >= c.RefreshSeconds && c.MaxGroups > 0 &&
		c.DefaultLevel >= 0 && c.DefaultLevel < EnergyLevels &&
		len(t) == EnergyLevels && t[0] > 0 && t[0] < t[1] && t[1] < t[2]
}

// EnergyApp describes a running application's recent energy impact.
type EnergyApp struct {
	Name   string  `json:"name"`
	Path   string  `json:"path"`
	Impact float64 `json:"impact"`
}

// AppEnergyReport is the cached SystemStats energy ranking snapshot.
type AppEnergyReport struct {
	Source string      `json:"source"`
	Apps   []EnergyApp `json:"apps"`
	Error  string      `json:"error"`
}

// AppEnergyCache serves on-demand app energy queries without blocking paint or sampling.
type AppEnergyCache struct {
	mu      sync.Mutex
	reading bool
	at      time.Time
	report  AppEnergyReport
}

// Seed injects a fresh report (primarily for deterministic testing).
func (c *AppEnergyCache) Seed(report AppEnergyReport) {
	c.mu.Lock()
	c.at = time.Now()
	c.report = report
	c.reading = false
	c.mu.Unlock()
}

// Current returns the cached energy report filtered to threshold level, refreshing asynchronously when stale.
func (c *AppEnergyCache) Current(cfg AppEnergyConfig, level int, read func(AppEnergyConfig) ([]EnergyApp, error), ready func()) *AppEnergyReport {
	if !cfg.Valid() {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	age := time.Since(c.at)
	if !c.reading && age >= time.Duration(cfg.RefreshSeconds)*time.Second {
		c.reading = true
		go func() {
			apps, err := read(cfg)
			report := AppEnergyReport{Source: "macOS SystemStats", Apps: []EnergyApp{}}
			if err != nil {
				report.Error = err.Error()
			} else {
				report.Apps = RankEnergyApps(apps)
			}
			c.mu.Lock()
			c.at, c.report, c.reading = time.Now(), report, false
			c.mu.Unlock()
			if ready != nil {
				ready()
			}
		}()
	}
	if age >= time.Duration(cfg.WindowSeconds)*time.Second {
		return nil
	}
	if level < 0 || level >= len(cfg.Thresholds) {
		level = cfg.DefaultLevel
	}
	report := c.report
	if i := slices.IndexFunc(report.Apps, func(a EnergyApp) bool { return a.Impact <= cfg.Thresholds[level] }); i >= 0 {
		report.Apps = report.Apps[:i]
	}
	return &report
}

// RankEnergyApps sorts apps by descending energy impact and removes duplicate bundle paths.
func RankEnergyApps(apps []EnergyApp) []EnergyApp {
	slices.SortStableFunc(apps, func(a, b EnergyApp) int { return cmp.Compare(b.Impact, a.Impact) })
	seen := make(map[string]bool)
	return slices.DeleteFunc(apps, func(a EnergyApp) bool {
		duplicate := seen[a.Path]
		seen[a.Path] = true
		return duplicate
	})
}

package main

import (
	"cmp"
	"slices"
	"sync"
	"time"
)

const energyLevels = 3

type appEnergyConfig struct {
	WindowSeconds  int       `json:"windowSeconds"`
	RefreshSeconds int       `json:"refreshSeconds"`
	MaxGroups      int       `json:"maxGroups"`
	Thresholds     []float64 `json:"thresholds"`
	DefaultLevel   int       `json:"defaultLevel"`
}

func (c appEnergyConfig) valid() bool {
	t := c.Thresholds
	return c.RefreshSeconds > 0 && c.WindowSeconds >= c.RefreshSeconds && c.MaxGroups > 0 &&
		c.DefaultLevel >= 0 && c.DefaultLevel < energyLevels &&
		len(t) == energyLevels && t[0] > 0 && t[0] < t[1] && t[1] < t[2]
}

type EnergyApp struct {
	Name   string  `json:"name"`
	Path   string  `json:"path"`
	Impact float64 `json:"impact"`
}

type AppEnergyReport struct {
	Source string      `json:"source"`
	Apps   []EnergyApp `json:"apps"`
	Error  string      `json:"error"`
}

type appEnergyCache struct {
	mu      sync.Mutex
	reading bool
	at      time.Time
	report  AppEnergyReport
}

// Both battery views share one on-demand SystemStats query. Never hold up
// the first paint, battery writes, or the system sampler while it runs.
func (c *appEnergyCache) current(cfg appEnergyConfig, level int, read func(appEnergyConfig) ([]EnergyApp, error), ready func()) *AppEnergyReport {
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
				report.Apps = rankEnergyApps(apps)
			}
			c.mu.Lock()
			c.at, c.report, c.reading = time.Now(), report, false
			c.mu.Unlock()
			ready()
		}()
	}
	if age >= time.Duration(cfg.WindowSeconds)*time.Second {
		return nil
	}
	// Query at the lowest cutoff so preference changes take effect immediately.
	report := c.report
	if i := slices.IndexFunc(report.Apps, func(a EnergyApp) bool { return a.Impact <= cfg.Thresholds[level] }); i >= 0 {
		report.Apps = report.Apps[:i]
	}
	return &report
}

func rankEnergyApps(apps []EnergyApp) []EnergyApp {
	slices.SortStableFunc(apps, func(a, b EnergyApp) int { return cmp.Compare(b.Impact, a.Impact) })
	// A coalition is already a group of processes. Don't add scores together.
	seen := make(map[string]bool)
	return slices.DeleteFunc(apps, func(a EnergyApp) bool {
		duplicate := seen[a.Path]
		seen[a.Path] = true
		return duplicate
	})
}

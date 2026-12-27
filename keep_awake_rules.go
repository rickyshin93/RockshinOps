package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"rockshinops/internal/localization"
	"rockshinops/internal/localjson"
	"rockshinops/internal/metrics"
)

// Times are minutes since local midnight. A range ending earlier spans midnight.
type awakeRules struct {
	Daily      bool   `json:"daily"`
	From       int    `json:"from"`
	To         int    `json:"to"`
	OnPower    bool   `json:"onPower"`
	WhileApp   bool   `json:"whileApp"`
	BundleID   string `json:"bundleId"`
	AppName    string `json:"appName"`
	RequireAll bool   `json:"requireAll"`
	Display    bool   `json:"display"`
}

func (r awakeRules) validate() error {
	if r.From < 0 || r.From >= 1440 || r.To < 0 || r.To >= 1440 || (r.Daily && r.From == r.To) {
		return errors.New(localization.T("请选择不同的开始和结束时间"))
	}
	if r.WhileApp && (strings.TrimSpace(r.BundleID) == "" || strings.TrimSpace(r.AppName) == "") {
		return errors.New(localization.T("请选择一个应用"))
	}
	return nil
}

func readAwakeRules(path string, defaults awakeRules) (awakeRules, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return defaults, nil
	}
	var r awakeRules
	if err == nil {
		err = json.Unmarshal(data, &r)
	}
	if err == nil {
		err = r.validate()
	}
	if err != nil {
		return awakeRules{}, fmt.Errorf("keep-awake.json: %w", err)
	}
	return r, nil
}

type awakeMatch uint8

const (
	matchTime awakeMatch = 1 << iota
	matchPower
	matchApp
)

func (r awakeRules) enabled() bool { return r.Daily || r.OnPower || r.WhileApp }

func (r awakeRules) match(now time.Time, battery metrics.Battery, running bool, paused awakeMatch) awakeMatch {
	var enabled, matched awakeMatch
	if r.Daily {
		enabled |= matchTime
		minute := now.Hour()*60 + now.Minute()
		if (minute-r.From+1440)%1440 < (r.To-r.From+1440)%1440 {
			matched |= matchTime
		}
	}
	if r.OnPower {
		enabled |= matchPower
		onPower := battery.Present && battery.ExternalPower
		if battery.Error != "" {
			// A failed read cannot lift a manual pause or start a new session.
			onPower = paused&matchPower != 0
		}
		if onPower {
			matched |= matchPower
		}
	}
	if r.WhileApp {
		enabled |= matchApp
		if running {
			matched |= matchApp
		}
	}
	if r.RequireAll && enabled != matched {
		return 0
	}
	return matched
}

func (r awakeRules) reasons(m awakeMatch) string {
	var reasons []string
	if m&matchTime != 0 {
		reasons = append(reasons, fmt.Sprintf("%02d:%02d–%02d:%02d", r.From/60, r.From%60, r.To/60, r.To%60))
	}
	if m&matchPower != 0 {
		reasons = append(reasons, localization.T("已接通电源"))
	}
	if m&matchApp != 0 {
		reasons = append(reasons, r.AppName)
	}
	return strings.Join(reasons, " · ")
}

func (a *keepAwake) configure() error {
	rules, ok, err := editAwakeRules(a.rules, a.battery.Present && a.battery.Error == "")
	if err != nil || !ok {
		return err
	}
	if err := rules.validate(); err != nil {
		return err
	}
	if err := localjson.Write(a.path, rules); err != nil {
		return err
	}
	a.rules = rules
	a.syncWatching()
	a.resume()
	if a.automatic && rules.Display != a.displayAwake {
		return a.replace(0, rules.Display, true)
	}
	return nil
}

func (a *keepAwake) syncWatching() {
	a.watching.Store(a.rules.enabled() || a.matched != 0 || a.automatic)
}

func (a *keepAwake) resume() {
	a.paused = 0
	a.evaluate(a.battery)
	a.syncActions()
	a.refresh()
}

// Reuse the native tray sample even when the WebView is hidden or reclaimed.
func (a *keepAwake) evaluate(battery metrics.Battery) {
	a.battery = battery
	r := a.rules
	if !r.enabled() && a.matched == 0 && !a.automatic {
		a.watching.Store(false)
		return
	}
	m := r.match(time.Now(), battery, r.WhileApp && awakeAppRunning(r.BundleID), a.paused)
	a.applyMatch(m)
	a.syncWatching()
}

func (a *keepAwake) applyMatch(m awakeMatch) {
	previous := a.matched
	a.matched = m
	// Stopping suppresses only the matching conditions, until they cease.
	a.paused &= m
	eligible := m &^ a.paused
	switch {
	case a.assertion != 0 && !a.automatic:
		// Manual sessions take precedence until stopped or expired.
	case eligible == 0 && a.automatic && previous != m:
		awakeMenuError("无法结束保持唤醒", a.stop())
	case eligible != 0 && !a.automatic:
		if err := a.replace(0, a.rules.Display, true); err != nil {
			a.paused |= m
			awakeMenuError("无法保持唤醒", err)
			a.syncActions()
		}
	case previous != m:
		a.syncActions()
		a.refresh()
	}
}

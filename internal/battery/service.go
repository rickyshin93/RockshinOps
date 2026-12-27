package battery

import (
	"context"
	"errors"
	"log"
	"runtime"

	"github.com/egoist/mygo"
	"rockshinops/internal/localization"
	"rockshinops/internal/metrics"
)

const (
	PanelWidth     = 404
	PanelMaxHeight = 490
)

// The panel owns no sampler. A hidden main window can be reclaimed while
// this small page subscribes to updates from the existing monitor.
var ChargePanelChanged = mygo.NewEvent[bool]("chargePanelChanged")
var ChargePolicyChanged = mygo.NewEvent[bool]("chargePolicyChanged")

// NotifyPolicyChanged broadcasts a battery charge-policy refresh event to WebViews.
func NotifyPolicyChanged() {
	if err := ChargePolicyChanged.Broadcast(true); err != nil {
		log.Printf("refresh charge policy: %v", err)
	}
}

// ChargePanelSnapshot is the data model for the macOS battery tray flyout.
type ChargePanelSnapshot struct {
	Battery  metrics.Battery `json:"battery"`
	Care     Care            `json:"care"`
	LowPower *bool           `json:"lowPower"`
}

// ServiceDeps injects read-only desktop callbacks required by the Battery IPC service.
type ServiceDeps struct {
	CurrentBattery     func() metrics.Battery
	EnergyThreshold    func() int
	TriggerRefresh     func()
	OpenChargeSettings func()
}

// Service exposes the Battery MyGo IPC namespace.
type Service struct {
	ctrl *Controller
	deps ServiceDeps
}

// NewService constructs the Battery IPC service.
func NewService(ctrl *Controller, deps ServiceDeps) *Service {
	return &Service{ctrl: ctrl, deps: deps}
}

func (s *Service) currentBattery() metrics.Battery {
	if s.deps.CurrentBattery == nil {
		return metrics.Battery{}
	}
	return s.deps.CurrentBattery()
}

func (s *Service) energyThreshold() int {
	if s.deps.EnergyThreshold == nil {
		return 0
	}
	return s.deps.EnergyThreshold()
}

func (s *Service) BatteryCare() Care {
	if s.ctrl == nil {
		return Care{}
	}
	return s.ctrl.Care(s.currentBattery(), s.energyThreshold(), NotifyPolicyChanged)
}

func (s *Service) ControlCharge(action string, limit, expected int) error {
	if s.ctrl == nil {
		return errors.New(localization.T("充电管理已关闭。"))
	}
	if err := s.ctrl.ControlCharge(action, limit, expected, s.currentBattery()); err != nil {
		return err
	}
	NotifyPolicyChanged()
	return nil
}

func (s *Service) ConfigureChargeHelper(enable bool) error {
	if s.ctrl == nil {
		return errors.New(localization.T("当前系统不支持充电控制。"))
	}
	if err := s.ctrl.ConfigureHelper(enable, s.currentBattery()); err != nil {
		return err
	}
	NotifyPolicyChanged()
	return nil
}

func (s *Service) SetBatteryLowPower(enable bool) (string, error) {
	if s.ctrl == nil {
		return "", errors.New(localization.T("此设备不支持低电量模式。"))
	}
	status, err := s.ctrl.SetLowPower(enable, s.currentBattery())
	if err == nil && status == "" && s.deps.TriggerRefresh != nil {
		go s.deps.TriggerRefresh()
	}
	return status, err
}

func (s *Service) OpenBatterySettings() error {
	if runtime.GOOS != "darwin" {
		return errors.New(localization.T("电池暂不可用"))
	}
	return mygo.Shell.OpenExternal("x-apple.systempreferences:com.apple.Battery-Settings.extension")
}

func (s *Service) ChargePanel() ChargePanelSnapshot {
	b := s.currentBattery()
	var care Care
	if s.ctrl != nil {
		care = s.ctrl.Policy(b, s.energyThreshold(), NotifyPolicyChanged)
	}
	panel := ChargePanelSnapshot{Battery: b, Care: care}
	if runtime.GOOS == "darwin" && s.ctrl != nil && panel.Battery.Present && !panel.Battery.ExternalPower && panel.Battery.Error == "" {
		active := s.ctrl.ObserveLowPower(panel.Battery)
		panel.LowPower = &active
	}
	return panel
}

// DOM ready precedes the first battery reading. Size the calling flyout to
// its first populated layout before showing it. FitContent follows edits.
func (s *Service) PresentChargePanel(ctx context.Context, height int) {
	panel := mygo.CallerWindow(ctx)
	if panel == nil || !panel.IsFlyout() {
		return
	}
	mygo.RunOnMain(func() {
		if ctx.Err() != nil || panel.IsDestroyed() || panel.IsVisible() {
			return
		}
		panel.SetSize(PanelWidth, min(max(height, 1), PanelMaxHeight))
		panel.Show()
	})
}

func (s *Service) OpenChargeSettings(ctx context.Context) {
	panel := mygo.CallerWindow(ctx)
	mygo.RunOnMain(func() {
		if panel != nil && panel.IsFlyout() && !panel.IsDestroyed() {
			panel.Close()
		}
		if s.deps.OpenChargeSettings != nil {
			s.deps.OpenChargeSettings()
		}
	})
}

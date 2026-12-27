//go:build !darwin

package menubar

import (
	"fmt"
	"sync"
	"time"
)

var (
	activeEngineMu sync.RWMutex
	activeEngine   *Engine
)

func setActiveEngine(e *Engine) {
	activeEngineMu.Lock()
	activeEngine = e
	activeEngineMu.Unlock()
}

func getActiveEngine() *Engine {
	activeEngineMu.RLock()
	defer activeEngineMu.RUnlock()
	return activeEngine
}

type unsupportedDriver struct{}

func newPlatformDriver() (Driver, LayoutStore) {
	return unsupportedDriver{}, noopLayoutStore{}
}

type noopLayoutStore struct{}

func (noopLayoutStore) Load() LayoutData { return LayoutData{Sections: map[string]string{}} }
func (noopLayoutStore) Save(LayoutData)  {}

func (unsupportedDriver) Capabilities() Capabilities                         { return Capabilities{} }
func (unsupportedDriver) ApplyUI(Settings, map[string]string, UIToken) error { return fmt.Errorf("menu bar management is only available on macOS") }
func (unsupportedDriver) RevokeInput(uint64, uint64, bool)                   {}
func (unsupportedDriver) StopUI(uint64)                                      {}
func (unsupportedDriver) LocalizeUI(map[string]string)                       {}
func (unsupportedDriver) RequestPermission(string) error                     { return fmt.Errorf("menu bar management is only available on macOS") }
func (unsupportedDriver) SetMenusHidden(bool, UIToken)                                  {}
func (unsupportedDriver) CollapseUI(UIToken)                                            {}
func (unsupportedDriver) ShowPanel(bool, []Item, string, uint64, uint64, UIToken)       {}
func (unsupportedDriver) ReconcilePanel([]Item, string, uint64, uint64, uint64)         {}
func (unsupportedDriver) DismissPanel(UIToken)                                          {}
func (unsupportedDriver) ArmRehide(UIToken)                                             {}
func (unsupportedDriver) CancelRehide(UIToken)                                          {}
func (unsupportedDriver) ScheduleTemporaryCheck(time.Duration, uint64, uint64)          {}
func (unsupportedDriver) CancelTemporaryCheck(uint64)                                   {}
func (unsupportedDriver) SetToggleTooltip(string)                                       {}
func (unsupportedDriver) ShowAlert(string, uint64)                                      {}
func (unsupportedDriver) PressedMouseButtons() bool                         { return false }
func (unsupportedDriver) VisibleWindowIDs(int) map[uint32]bool              { return nil }
func (unsupportedDriver) TemporaryMenuVisible(int, Rect, map[uint32]bool, bool, bool) bool { return false }
func (unsupportedDriver) UpdatePanelButtonImage(uint32, int, string, uint64, uint64) {}
func (unsupportedDriver) PruneCachedImages([]ItemIdentity, uint64)          {}
func (unsupportedDriver) WindowServer() WindowServerPort                    { return nil }
func (unsupportedDriver) Agent() AgentPort                                  { return nil }

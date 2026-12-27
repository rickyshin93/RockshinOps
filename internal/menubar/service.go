package menubar

import (
	"log"
	"path/filepath"

	"github.com/egoist/mygo"
	"rockshinops/internal/localization"
)

// MenuBarConfiguration bundles persisted menu bar settings with live runtime state.
type MenuBarConfiguration struct {
	Settings Settings `json:"settings"`
	State    State    `json:"state"`
}

// ImageChanged notifies WebViews when an asynchronous menu-bar item capture finishes.
var ImageChanged = mygo.NewEvent[ImageUpdate]("menuBarImageChanged")

type mygoHotkeyRegistrar struct{}

// MyGoHotkeyRegistrar returns the production MyGo global shortcut registrar used by Engine.
func MyGoHotkeyRegistrar() HotkeyRegistrar {
	return mygoHotkeyRegistrar{}
}

func (mygoHotkeyRegistrar) Register(key string, fn func()) error {
	return mygo.GlobalShortcut.Register(key, fn)
}

func (mygoHotkeyRegistrar) Unregister(key string) {
	mygo.GlobalShortcut.Unregister(key)
}

// Manager owns the platform menu-bar Engine and exposes its MyGo IPC service.
type Manager struct {
	engine *Engine
}

// NewManager constructs a menu-bar Manager backed by dir/menu-bar.json and the host OS adapter.
func NewManager(defaults Settings, dir string) *Manager {
	driver, layoutStore := newPlatformDriver()
	engine := NewEngine(defaults, filepath.Join(dir, "menu-bar.json"), driver, layoutStore, mygoHotkeyRegistrar{})
	setActiveEngine(engine)
	return &Manager{engine: engine}
}

// IPC returns the bound MyGo MenuBar service whose exported methods match the WebView RPC contract.
func (m *Manager) IPC() *Service {
	return &Service{engine: m.engine}
}

// Start loads saved menu bar preferences, applies them to macOS, and registers global hotkeys.
func (m *Manager) Start(defaults Settings) {
	SetImageHandler(func(image ImageUpdate) {
		if m.engine.Stopped() {
			return
		}
		if err := ImageChanged.Broadcast(image); err != nil {
			log.Printf("publish menu bar image: %v", err)
		}
	})
	m.engine.Start(defaults)
}

// RefreshOwnItems informs the macOS menu-bar subsystem that RockshinOps' own status items changed.
func (m *Manager) RefreshOwnItems() {
	m.engine.RefreshOwnItems()
}

// Localize updates macOS menu-bar native labels after a language change.
func (m *Manager) Localize() {
	m.engine.Localize()
}

// Stop releases native macOS menu-bar resources during shutdown.
func (m *Manager) Stop() {
	SetImageHandler(nil)
	m.engine.Stop()
}

// Stopped reports whether the menu-bar engine is currently stopped.
func (m *Manager) Stopped() bool {
	return m.engine.Stopped()
}

// StopForQuit seals image broadcasts immediately and coordinates terminal menu-bar teardown
// for app quit. On ordinary quit (!sessionEnding) when a WindowServer temporary-icon move is
// in flight off the main thread, it returns pending=true without blocking AppKit and invokes
// onDone once the background transaction finishes restoring the icon and tearing down UI.
func (m *Manager) StopForQuit(sessionEnding bool, onDone func(restoreErr string)) (bool, string) {
	SetImageHandler(nil)
	return m.engine.StopForQuit(sessionEnding, onDone)
}

// Service exposes the MenuBar MyGo IPC namespace.
type Service struct {
	engine *Engine
}

func (s *Service) MenuBarConfiguration() (MenuBarConfiguration, error) {
	return s.engine.Configuration()
}

func (s *Service) SaveMenuBarSettings(next Settings) error {
	return s.engine.SaveSettings(next)
}

func (s *Service) MenuBarAction(action string) (State, error) {
	return s.engine.Action(action)
}

func (s *Service) MenuBarPermission(permission string) (State, error) {
	return s.engine.Permission(permission)
}

func (s *Service) ActivateMenuBarItem(id uint32, pid int) (State, error) {
	return s.engine.ActivateItem(id, pid)
}

func (s *Service) MoveMenuBarItem(id uint32, pid int, section string, before uint32, beforePID int, atEnd bool) (State, error) {
	return s.engine.MoveItem(MoveRequest{
		ID:        id,
		PID:       pid,
		Section:   section,
		Before:    before,
		BeforePID: beforePID,
		AtEnd:     atEnd,
	})
}

func menuBarStrings() map[string]string {
	keys := []string{
		"电池", "蓝牙", "时钟", "显示器", "输入源", "声音", "Wi-Fi", "屏幕镜像", "控制中心", "系统",
		"无法打开辅助功能设置，请在系统设置的隐私与安全性中打开。",
		"打开 RockshinOps", "菜单栏设置…", "应用设置…", "刷新图标", "退出 RockshinOps",
		"请先关闭当前图标菜单，再操作其他图标。", "正在调整菜单栏图标，请稍后重试。",
		"系统未确认移动事件，请检查辅助功能权限后重试。", "打开展开栏", "请先启用始终隐藏分区。",
		"图标或目标位置被遮挡。请先把其他图标移到「隐藏」，再试一次。", "移动菜单栏图标前请松开鼠标。",
		"macOS 未将图标移入目标分区，请在菜单栏中按住 Command 拖动。", "展开或收起隐藏图标",
		"展开按钮只能在可见区内移动。", "分区边界", "按住 Command 拖动图标到分区边界左侧以隐藏",
		"搜索菜单栏图标", "显示全部分区", "可见", "隐藏", "始终隐藏", "没有匹配图标",
		"请先退出 Ice，避免两个菜单栏管理器同时运行。", "请先启用菜单栏管理",
		"展开栏需要屏幕录制权限以显示真实菜单栏图标。", "此分区没有图标",
		"当前系统不支持菜单栏窗口捕获。",
		"macOS 默认打开的是另一份 RockshinOps。为保留菜单栏按钮，当前副本已暂停隐藏图标。",
		"当前 macOS 版本拒绝了菜单栏隐藏请求，暂无法自动隐藏图标。",
		"无法捕获菜单栏图标：", "部分菜单栏图标捕获超时，可点击刷新重试。",
		"需要辅助功能权限以操作菜单栏图标。", "此图标已不在当前菜单栏中，请重新选择。",
		"目标位置已变化，请重新选择。", "无法识别图标所属的应用，只能在「可见」区内移动。",
		"此系统图标位置固定，无法移动。", "无法将图标移动到固定系统图标之后。",
		"无法读取系统菜单栏图标列表，请稍后刷新。", "菜单栏分区边界暂不可用，请稍后重试。",
		"当前菜单栏未能确认图标的新位置，请刷新后查看。",
		"此应用未提供可操作的菜单栏辅助功能，请在菜单栏中手动打开。",
		"无法打开此图标，请展开分区后从系统菜单栏点击。",
	}
	out := make(map[string]string, len(keys))
	for _, key := range keys {
		out[key] = localization.T(key)
	}
	return out
}

func menuBarHotkeys(s Settings) map[string]string {
	return map[string]string{
		"toggle": s.ToggleHotkey,
		"search": s.SearchHotkey,
		"panel":  s.PanelHotkey,
		"menus":  s.MenusHotkey,
	}
}

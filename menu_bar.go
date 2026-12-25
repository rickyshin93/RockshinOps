package main

import (
	"fmt"
	"log"
	"maps"
	"path/filepath"
	"runtime"
	"sync"

	"github.com/egoist/mygo"
	"rockshinops/internal/localization"
	"rockshinops/internal/menubar"
)

type MenuBarConfiguration struct {
	Settings menubar.Settings `json:"settings"`
	State    menubar.State    `json:"state"`
}
type menuBarService struct {
	mu                sync.Mutex
	settings          menubar.Settings
	path              string
	startupError      string
	hotkeysRegistered bool
}

var menuBar menuBarService

var MenuBarImageChanged = mygo.NewEvent[menubar.ImageUpdate]("menuBarImageChanged")

func refreshOwnMenuBarItems() {
	if runtime.GOOS == "darwin" {
		if _, err := menubar.Native("own-items", nil); err != nil {
			log.Printf("refresh own menu bar items: %v", err)
		}
	}
}

func menuBarStrings() map[string]string {
	keys := []string{
		"电池", "蓝牙", "时钟", "显示器", "输入源", "声音", "Wi-Fi", "屏幕镜像", "控制中心", "系统",
		"无法打开辅助功能设置，请在系统设置的隐私与安全性中打开。",
		"打开 RockshinOps", "菜单栏设置…", "应用设置…", "刷新图标", "退出 RockshinOps", "请先关闭当前图标菜单，再操作其他图标。", "正在调整菜单栏图标，请稍后重试。", "系统未确认移动事件，请检查辅助功能权限后重试。", "打开展开栏", "请先启用始终隐藏分区。", "图标或目标位置被遮挡。请先把其他图标移到「隐藏」，再试一次。", "移动菜单栏图标前请松开鼠标。", "macOS 未将图标移入目标分区，请在菜单栏中按住 Command 拖动。", "展开或收起隐藏图标", "展开按钮只能在可见区内移动。", "分区边界", "按住 Command 拖动图标到分区边界左侧以隐藏", "搜索菜单栏图标", "显示全部分区", "可见", "隐藏", "始终隐藏", "没有匹配图标", "请先退出 Ice，避免两个菜单栏管理器同时运行。", "请先启用菜单栏管理", "展开栏需要屏幕录制权限以显示真实菜单栏图标。", "此分区没有图标", "当前系统不支持菜单栏窗口捕获。", "macOS 默认打开的是另一份 RockshinOps。为保留菜单栏按钮，当前副本已暂停隐藏图标。", "当前 macOS 版本拒绝了菜单栏隐藏请求，暂无法自动隐藏图标。", "无法捕获菜单栏图标：", "部分菜单栏图标捕获超时，可点击刷新重试。", "需要辅助功能权限以操作菜单栏图标。", "此图标已不在当前菜单栏中，请重新选择。", "目标位置已变化，请重新选择。", "无法识别图标所属的应用，只能在「可见」区内移动。", "此系统图标位置固定，无法移动。", "无法将图标移动到固定系统图标之后。", "无法读取系统菜单栏图标列表，请稍后刷新。", "菜单栏分区边界暂不可用，请稍后重试。", "当前菜单栏未能确认图标的新位置，请刷新后查看。", "此应用未提供可操作的菜单栏辅助功能，请在菜单栏中手动打开。", "无法打开此图标，请展开分区后从系统菜单栏点击。",
	}
	out := map[string]string{}
	for _, key := range keys {
		out[key] = localization.T(key)
	}
	return out
}
func applyMenuBar(s menubar.Settings) (menubar.State, error) {
	return menubar.Native("apply", map[string]any{"settings": s, "strings": menuBarStrings()})
}
func menuBarHotkeys(s menubar.Settings) map[string]string {
	return map[string]string{"toggle": s.ToggleHotkey, "search": s.SearchHotkey, "panel": s.PanelHotkey, "menus": s.MenusHotkey}
}
func registerMenuBarHotkeys(s menubar.Settings) error {
	if !s.Enabled {
		return nil
	}
	var registered []string
	for action, key := range menuBarHotkeys(s) {
		if key == "" {
			continue
		}
		action := action
		if err := mygo.GlobalShortcut.Register(key, func() {
			go func() {
				if _, err := menubar.Native(action, nil); err != nil {
					log.Printf("menu bar shortcut: %v", err)
				}
			}()
		}); err != nil {
			for _, claimed := range registered {
				mygo.GlobalShortcut.Unregister(claimed)
			}
			return fmt.Errorf("%s: %w", key, err)
		}
		registered = append(registered, key)
	}
	return nil
}
func unregisterMenuBarHotkeys(s menubar.Settings) {
	if s.Enabled {
		for _, key := range menuBarHotkeys(s) {
			if key != "" {
				mygo.GlobalShortcut.Unregister(key)
			}
		}
	}
}
func startMenuBar(defaults menubar.Settings, dir string) {
	menubar.SetImageHandler(func(image menubar.ImageUpdate) {
		if err := MenuBarImageChanged.Broadcast(image); err != nil {
			log.Printf("publish menu bar image: %v", err)
		}
	})
	menuBar.path = filepath.Join(dir, "menu-bar.json")
	saved, err := menubar.Load(menuBar.path, defaults)
	if err != nil {
		menuBar.startupError = err.Error()
		menuBar.settings = defaults
		menuBar.settings.Enabled = false
		return
	}
	menuBar.settings = saved
	if runtime.GOOS != "darwin" {
		return
	}
	if state, err := applyMenuBar(saved); err != nil {
		menuBar.settings.Enabled = false
		// The live Ice indicator clears as soon as the conflict disappears.
		if !state.IceRunning {
			menuBar.startupError = err.Error()
		}
		return
	}
	if err = registerMenuBarHotkeys(saved); err != nil {
		menuBar.startupError = err.Error()
		return
	}
	menuBar.hotkeysRegistered = saved.Enabled
}
func (m *menuBarService) readStateLocked(action string) (menubar.State, error) {
	state, err := menubar.Native(action, nil)
	if m.startupError != "" && err == nil {
		state.Error = m.startupError
	}
	return state, err
}
func (s *System) MenuBarConfiguration() (MenuBarConfiguration, error) {
	menuBar.mu.Lock()
	defer menuBar.mu.Unlock()
	state, err := menuBar.readStateLocked("state")
	return MenuBarConfiguration{Settings: menuBar.settings, State: state}, err
}
func (s *System) SaveMenuBarSettings(next menubar.Settings) error {
	if err := next.Validate(); err != nil {
		return err
	}
	menuBar.mu.Lock()
	defer menuBar.mu.Unlock()
	old := menuBar.settings
	if runtime.GOOS != "darwin" {
		return fmt.Errorf("menu bar management is only available on macOS")
	}
	if _, err := applyMenuBar(next); err != nil {
		return err
	}
	// A failed startup registration owns no shortcuts, even if the saved
	// accelerator has since been claimed by Launcher.
	registered := menuBar.hotkeysRegistered
	changeKeys := registered != next.Enabled || (registered && !maps.Equal(menuBarHotkeys(old), menuBarHotkeys(next)))
	var err error
	if changeKeys {
		if registered {
			unregisterMenuBarHotkeys(old)
		}
		err = registerMenuBarHotkeys(next)
	}
	if err == nil {
		err = menubar.Save(menuBar.path, next)
		if err != nil && changeKeys {
			unregisterMenuBarHotkeys(next)
		}
	}
	if err != nil {
		if _, rollback := applyMenuBar(old); rollback != nil {
			err = fmt.Errorf("%w; restore runtime: %v", err, rollback)
		}
		if changeKeys && registered {
			if rollback := registerMenuBarHotkeys(old); rollback != nil {
				menuBar.hotkeysRegistered = false
				err = fmt.Errorf("%w; restore shortcuts: %v", err, rollback)
			}
		}
		return err
	}
	menuBar.settings = next
	menuBar.hotkeysRegistered = next.Enabled
	menuBar.startupError = ""
	return nil
}
func (s *System) MenuBarAction(action string) (menubar.State, error) {
	switch action {
	case "state", "refresh":
		menuBar.mu.Lock()
		defer menuBar.mu.Unlock()
		return menuBar.readStateLocked(action)
	case "toggle", "expand", "collapse", "all", "panel", "search", "menus":
		return menubar.Native(action, nil)
	}
	return menubar.State{}, fmt.Errorf("unknown menu bar action: %s", action)
}
func (s *System) MenuBarPermission(permission string) (menubar.State, error) {
	if permission != "accessibility" && permission != "screenRecording" {
		return menubar.State{}, fmt.Errorf("unknown permission")
	}
	return menubar.Native("permission", permission)
}
func (s *System) ActivateMenuBarItem(id uint32, pid int) (menubar.State, error) {
	return menubar.Native("activate", map[string]any{"id": id, "pid": pid})
}
func (s *System) MoveMenuBarItem(id uint32, pid int, section string, before uint32, beforePID int, atEnd bool) (menubar.State, error) {
	if section != "visible" && section != "hidden" && section != "alwaysHidden" {
		return menubar.State{}, fmt.Errorf("invalid menu bar section")
	}
	return menubar.Native("move", map[string]any{"id": id, "pid": pid, "section": section, "before": before, "beforePID": beforePID, "atEnd": atEnd})
}

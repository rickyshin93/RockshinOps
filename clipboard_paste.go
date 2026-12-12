package main

import (
	"context"
	"errors"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"rockshinops/internal/localization"
)

type PasteTarget struct {
	Version    int    `json:"version"`
	Name       string `json:"name"`
	Accessible bool   `json:"accessible"`
}

var pasteInProgress atomic.Bool

// Reopening the nonactivating panel can leave the same app in front.
func (l *launcher) guardPaste(version int) func(*PasteTarget) bool {
	invocation := l.panelVersion.Load()
	return func(target *PasteTarget) bool {
		return version != 0 && target.Version == version && invocation == l.panelVersion.Load()
	}
}

func (s *System) PasteClipboardHistory(ctx context.Context, id string, plain bool, version int) error {
	if s.clipboard == nil {
		return errors.ErrUnsupported
	}
	if !pasteInProgress.CompareAndSwap(false, true) {
		return errors.New(localization.T("正在粘贴。"))
	}
	defer pasteInProgress.Store(false)
	current := s.launcher.guardPaste(version)
	entry, err := s.clipboard.store.copyEntry(id)
	if err != nil {
		return errors.New(localization.T("无法读取剪贴板历史。"))
	}
	if plain {
		entry, err = entry.plainText()
		if err != nil {
			return errors.New(localization.T("只有文本可以去除格式。"))
		}
	}
	caller := mygo.CallerWindow(ctx)
	timeout := time.Duration(s.clipboard.store.config.PasteFocusTimeoutMilliseconds) * time.Millisecond
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	changed := errors.New(localization.T("目标应用已变化，请返回编辑位置后重新打开剪贴板。"))
	err = changed
	mygo.RunOnMain(func() {
		target := currentPasteTarget()
		switch {
		case !target.Accessible:
			err = errors.New(localization.T("请允许辅助功能权限后再粘贴。"))
		case !current(target) || !caller.IsFocused() || !activatePasteTarget(version):
			err = changed
		default:
			err = nil
		}
	})
	if err != nil {
		return err
	}
	// Activation is asynchronous. Never block the AppKit loop or post globally.
	tick := time.NewTicker(time.Second / 60)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return changed
		case <-tick.C:
			var sent bool
			mygo.RunOnMain(func() {
				if ctx.Err() != nil || !current(currentPasteTarget()) {
					err = changed
					return
				}
				if !pasteTargetActive(version) {
					return
				}
				panel := caller == s.launcher.panel.Load()
				if panel && !caller.IsFocused() {
					err = changed
					return
				}
				if writeClipboardContent(entry) != nil {
					err = errors.New(localization.T("无法复制这条记录，请重新搜索。"))
					return
				}
				if !sendPaste(version) {
					err = changed
					return
				}
				if panel {
					caller.Hide()
				}
				sent = true
			})
			if err != nil || sent {
				return err
			}
		}
	}
}

package main

import (
	"context"
	"errors"
	"sync"

	"github.com/egoist/mygo"
	"rockshinops/internal/localization"
)

// A lid override belongs only to the current session. Neither rules nor saved
// preferences can start it. Authorization runs off the AppKit thread.
type lidSession struct {
	cancel   context.CancelFunc
	mu       sync.Mutex
	canceled bool // set by releaseLid before cancel()
	engaged  bool // set atomically BEFORE privileged helper is authorized to run pmset disablesleep 1
	active   bool // main-thread only: UI active state
	reported bool // main-thread only: releaseLid already waited for and returned lid.err
	done     chan struct{}
	err      error // read only after done closes
}

// tryEngage commits to running pmset disablesleep 1 unless releaseLid has already canceled
// this session. Holding mu linearizes engagement against releaseLid so no pmset mutation can
// slip into the gap between authorization and ready().
func (l *lidSession) tryEngage() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.canceled {
		return false
	}
	l.engaged = true
	return true
}

func (l *lidSession) isEngaged() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.engaged
}

func (a *keepAwake) syncLidItem(active bool) {
	pending := a.lid != nil && !a.lid.active
	a.lidItem.SetVisible(active && a.hasLid)
	a.lidItem.SetEnabled(!pending)
	a.lidItem.SetChecked(a.lid != nil && a.lid.active)
	label := "合盖时保持唤醒…"
	if pending {
		label = "正在请求合盖唤醒授权…"
	} else if a.lid != nil {
		label = "合盖时保持唤醒"
	}
	a.lidItem.SetLabel(localization.T(label))
}

func (a *keepAwake) toggleLid() error {
	a.refresh()
	// MyGo checks the item before invoking Click. Show only verified state.
	a.syncLidItem(a.assertion != 0)
	if a.lid != nil {
		err := a.releaseLid()
		a.syncActions()
		return err
	}
	if a.assertion == 0 || !a.hasLid {
		return nil
	}
	a.requestLid(authorizeLid)
	return nil
}

func authorizeLid(ctx context.Context, engage func() bool, ready func()) error {
	t := localization.T
	answer, err := mygo.Dialog.Message(mygo.MessageOptions{
		Type: mygo.MessageWarning, Message: t("合盖后继续保持唤醒？"),
		Detail:  t("需要管理员授权。本次会话期间将禁用整台 Mac 的睡眠，关闭此选项或结束会话时恢复。合盖运行会耗电并产生热量，请勿放入包内。"),
		Buttons: []string{t("授权并开启"), t("取消")}, DefaultButton: 1, CancelButton: 1,
	})
	if err != nil || answer.Button != 0 || ctx.Err() != nil {
		return err
	}
	return holdLid(ctx, engage, ready)
}

func (a *keepAwake) requestLid(run func(context.Context, func() bool, func()) error) {
	ctx, cancel := context.WithCancel(context.Background())
	lid := &lidSession{cancel: cancel, done: make(chan struct{})}
	a.lid = lid
	a.syncActions()
	dispatch := a.dispatch
	go func() {
		lid.err = run(ctx, lid.tryEngage, func() {
			// R18-P1: Never block the lid worker synchronously on mygo.RunOnMain inside ready().
			// If the main thread enters releaseLid() (or a.refresh() expires the session inside
			// this callback), blocking ready() on RunOnMain would deadlock against <-lid.done.
			go dispatch(func() {
				a.refresh()
				if a.lid == lid {
					lid.active = true
					a.lidReleasedForQuit = false
					a.syncActions()
				}
			})
		})
		close(lid.done)
		dispatch(func() {
			if a.lid == lid {
				cancel()
				a.lid = nil
				a.syncActions()
				err := lid.err
				if (lid.active || lid.isEngaged()) && err == nil {
					err = errors.New(localization.T("合盖唤醒进程意外结束"))
				}
				awakeMenuError("无法更改合盖唤醒状态", err)
			} else if !lid.reported && lid.err != nil {
				// A pending request can complete while its session is ending.
				awakeMenuError("无法更改合盖唤醒状态", lid.err)
			}
		})
	}()
}

func (a *keepAwake) releaseLid() error {
	lid := a.lid
	if lid == nil {
		return nil
	}
	a.lid = nil
	lid.mu.Lock()
	lid.canceled = true
	mustWait := lid.active || lid.engaged
	lid.mu.Unlock()
	lid.cancel()
	// Never wait for an unanswered password prompt. Any session that passed the
	// pre-pmset engage barrier (or is active) has authorized restoration and MUST
	// be awaited so sleep restoration failures can prevent Quit and alert the user.
	if !mustWait {
		return nil
	}
	<-lid.done
	lid.reported = true
	return lid.err
}

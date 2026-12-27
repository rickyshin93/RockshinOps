package main

import (
	"errors"
	"fmt"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"rockshinops/internal/localization"
	"rockshinops/internal/metrics"
)

// The menu and session are owned by the main thread. An active session with
// a zero deadline is indefinite.
type keepAwake struct {
	menu          *mygo.MenuItem
	extendItem    *mygo.MenuItem
	displayItem   *mygo.MenuItem
	stopItem      *mygo.MenuItem
	endItem       *mygo.MenuItem
	lidItem       *mygo.MenuItem
	lid           *lidSession
	hasLid        bool
	rulesItem     *mygo.MenuItem
	resumeItem    *mygo.MenuItem
	presets       []*mygo.MenuItem
	durations     []int
	extendMinutes int
	awakeLease
	path               string
	rules              awakeRules
	battery            metrics.Battery
	matched            awakeMatch
	paused             awakeMatch
	automatic          bool
	watching           atomic.Bool
	onChange           func()
	deadline           time.Duration
	deadlineNanos      atomic.Int64
	displayAwake       bool
	lastStatus         string
	dispatch           func(func())
	menuOpen           func() bool
	menuActive         func() bool
	stopTick           chan struct{}
	lidReleasedForQuit bool
}

func newKeepAwake(minutes []int, extendMinutes int) *keepAwake {
	a := &keepAwake{menu: &mygo.MenuItem{}, durations: minutes, extendMinutes: extendMinutes}
	a.extendItem = &mygo.MenuItem{Hidden: true, Click: func(*mygo.MenuItem, *mygo.Window) {
		awakeMenuError("无法延长唤醒会话", a.extend())
	}}
	a.displayItem = &mygo.MenuItem{Label: "保持屏幕亮起", Type: mygo.MenuItemCheckbox, KeepOpen: true, Click: func(*mygo.MenuItem, *mygo.Window) {
		awakeMenuError("无法更改屏幕唤醒状态", a.toggleDisplay())
	}}
	a.hasLid = macHasLid()
	a.lidItem = &mygo.MenuItem{Type: mygo.MenuItemCheckbox, Hidden: true, Click: func(*mygo.MenuItem, *mygo.Window) {
		awakeMenuError("无法更改合盖唤醒状态", a.toggleLid())
	}}
	end := func(*mygo.MenuItem, *mygo.Window) {
		awakeMenuError("无法结束保持唤醒", a.endSession())
	}
	a.stopItem = &mygo.MenuItem{Label: "结束当前会话", Hidden: true, Click: end}
	a.endItem = &mygo.MenuItem{Label: "结束当前会话", Hidden: true, Click: end, Accelerator: "CmdOrCtrl+X"}
	a.rulesItem = &mygo.MenuItem{Label: "自动唤醒设置…", Click: func(*mygo.MenuItem, *mygo.Window) {
		awakeMenuError("无法设置自动唤醒", a.configure())
	}}
	a.resumeItem = &mygo.MenuItem{Label: "恢复自动唤醒", Hidden: true, Click: func(*mygo.MenuItem, *mygo.Window) {
		a.resume()
	}}
	startItem := func(label string, duration time.Duration) *mygo.MenuItem {
		return &mygo.MenuItem{Label: label, Click: func(*mygo.MenuItem, *mygo.Window) {
			awakeMenuError("无法保持唤醒", a.start(duration))
		}}
	}
	a.menu.Submenu = []*mygo.MenuItem{a.extendItem, a.displayItem, a.lidItem, a.endItem, mygo.Separator(), startItem("无限期", 0)}
	for _, durationMinutes := range minutes {
		item := startItem("", time.Duration(durationMinutes)*time.Minute)
		a.presets = append(a.presets, item)
		a.menu.Submenu = append(a.menu.Submenu, item)
	}
	custom := &mygo.MenuItem{Label: "自定义时间…", Click: func(*mygo.MenuItem, *mygo.Window) {
		duration, err := pickAwakeDuration(a.durations[0])
		if err == nil && duration > 0 {
			err = a.start(duration)
		}
		awakeMenuError("无法保持唤醒", err)
	}}
	a.menu.Submenu = append(a.menu.Submenu, custom, mygo.Separator(), a.resumeItem, a.rulesItem)
	return a
}

func awakeMenuError(message string, err error) {
	if err != nil {
		go mygo.Dialog.Error(localization.T(message), err.Error())
	}
}

func (a *keepAwake) localize() {
	for i, minutes := range a.durations {
		a.presets[i].SetLabel(awakeDurationLabel(minutes))
	}
	a.extendItem.SetLabel(fmt.Sprintf(localization.T("延长 %d 分钟"), a.extendMinutes))
	a.syncActions()
	a.refresh()
}

func awakeDurationLabel(minutes int) string {
	switch {
	case minutes == 60:
		return localization.T("1 小时")
	case minutes%60 == 0:
		return fmt.Sprintf(localization.T("%d 小时"), minutes/60)
	default:
		return fmt.Sprintf(localization.T("%d 分钟"), minutes)
	}
}

func (a *keepAwake) start(duration time.Duration) error {
	a.refresh()
	var deadline time.Duration
	if duration > 0 {
		deadline = awakeClock() + duration
	}
	return a.replace(deadline, a.displayAwake, false)
}

func (a *keepAwake) extend() error {
	a.refresh()
	if a.assertion == 0 || a.deadline == 0 {
		return nil
	}
	return a.replace(a.deadline+time.Duration(a.extendMinutes)*time.Minute, a.displayAwake, false)
}

func (a *keepAwake) toggleDisplay() error {
	a.refresh()
	if a.assertion == 0 {
		a.displayAwake = !a.displayAwake
		a.displayItem.SetChecked(a.displayAwake)
		return nil
	}
	err := a.replace(a.deadline, !a.displayAwake, a.automatic)
	if err != nil {
		// MyGo toggles the menu check before calling this handler.
		a.displayItem.SetChecked(a.displayAwake)
	}
	return err
}

var (
	awakeTakeAssertion    = takeIdleSleepAssertion
	awakeReleaseAssertion = releaseIdleSleepAssertion
)

// Keep the system protected independently of display power and lock state.
type awakeLease struct {
	assertion, displayID uint32
}

func (l *awakeLease) release() error {
	if l.displayID != 0 {
		if err := awakeReleaseAssertion(l.displayID); err != nil {
			return err
		}
		l.displayID = 0
	}
	if l.assertion != 0 {
		if err := awakeReleaseAssertion(l.assertion); err != nil {
			return err
		}
		l.assertion = 0
	}
	return nil
}

func (a *keepAwake) replace(deadline time.Duration, displayAwake, automatic bool) error {
	var remaining time.Duration
	if deadline != 0 {
		remaining = deadline - awakeClock()
		if remaining <= 0 {
			return a.stop()
		}
	}
	id, err := awakeTakeAssertion(remaining, false)
	if err != nil {
		return err
	}
	next := awakeLease{assertion: id}
	if displayAwake {
		if next.displayID, err = awakeTakeAssertion(remaining, true); err != nil {
			return errors.Join(err, next.release())
		}
	}
	if err := a.awakeLease.release(); err != nil {
		return errors.Join(err, next.release())
	}
	a.awakeLease, a.deadline, a.displayAwake, a.automatic = next, deadline, displayAwake, automatic
	a.deadlineNanos.Store(int64(deadline))
	a.syncActions()
	a.syncTicker()
	a.refresh()
	return nil
}

func (a *keepAwake) verify() error {
	a.refresh()
	if a.assertion == 0 {
		return nil
	}
	if awakeAssertionActive(a.assertion) && (!a.displayAwake || awakeAssertionActive(a.displayID)) {
		return nil
	}
	if err := a.replace(a.deadline, a.displayAwake, a.automatic); err != nil {
		// A failed repair must not leave a stale “awake” indicator.
		return errors.Join(err, a.endSession())
	}
	return nil
}

func (a *keepAwake) endSession() error {
	paused := a.paused
	a.paused = a.matched
	err := a.stop()
	if a.assertion != 0 {
		a.paused = paused
	}
	return err
}

// releaseLidForQuit releases only the system-wide elevated lid override during cancelable
// OnBeforeQuit so that a failure to restore `pmset disablesleep 0` can prevent Quit and alert the
// user. Per-process idle/display assertions, deadline, automatic rules, and paused state stay
// completely untouched until irreversible OnQuit, avoiding rollback gaps or races if Quit cancels.
func (a *keepAwake) releaseLidForQuit() error {
	lid := a.lid
	if lid == nil {
		return nil
	}
	err := a.releaseLid()
	a.syncActions()
	if err != nil {
		return err
	}
	if lid.active || lid.isEngaged() {
		a.lidReleasedForQuit = true
	}
	return nil
}

// consumeCanceledQuitNotice returns an explicit user-facing notice if an active lid override was
// stopped before Quit was canceled (lid override requires explicit administrator re-authorization).
// Idempotent: subsequent calls return nil.
func (a *keepAwake) consumeCanceledQuitNotice() error {
	if !a.lidReleasedForQuit {
		return nil
	}
	a.lidReleasedForQuit = false
	return errors.New(localization.T("退出已取消，合盖保持唤醒已停止；如需继续请在菜单中重新开启。"))
}

// endSessionOnFinalQuit tears down all Keep Awake assertions during irreversible OnQuit.
func (a *keepAwake) endSessionOnFinalQuit() error {
	a.lidReleasedForQuit = false
	if a.assertion == 0 && a.displayID == 0 && a.lid == nil {
		return nil
	}
	return a.endSession()
}

func (a *keepAwake) stop() error {
	lidErr := a.releaseLid()
	if err := a.awakeLease.release(); err != nil {
		a.syncActions()
		return errors.Join(lidErr, err)
	}
	a.clearSession()
	return lidErr
}

func (a *keepAwake) clearSession() {
	a.awakeLease, a.deadline, a.displayAwake, a.automatic = awakeLease{}, 0, false, false
	a.deadlineNanos.Store(0)
	a.syncTicker()
	a.setStatus("")
	a.syncActions()
}

func (a *keepAwake) syncTicker() {
	a.deadlineNanos.Store(int64(a.deadline))
	need := a.assertion != 0 && a.deadline != 0 && a.dispatch != nil
	if need && a.stopTick == nil {
		stop := make(chan struct{})
		a.stopTick = stop
		dispatch := a.dispatch
		menuActive := a.menuActive
		go func() {
			ticker := time.NewTicker(time.Second)
			defer ticker.Stop()
			for {
				select {
				case <-stop:
					return
				case <-ticker.C:
					if menuActive != nil && menuActive() {
						if deadline := time.Duration(a.deadlineNanos.Load()); deadline > 0 && awakeClock() < deadline {
							continue
						}
					}
					dispatch(a.tick)
				}
			}
		}()
	} else if !need {
		a.stopTicker()
	}
}

func (a *keepAwake) stopTicker() {
	if a.stopTick != nil {
		close(a.stopTick)
		a.stopTick = nil
	}
}

func (a *keepAwake) syncActions() {
	active := a.assertion != 0
	title := "保持唤醒"
	if active {
		title = "系统保持唤醒"
		if a.displayAwake {
			title = "系统与屏幕保持唤醒"
		}
	}
	label := localization.T(title)
	if a.lid != nil && a.lid.active {
		label += localization.T(" · 合盖唤醒已开启")
	}
	a.menu.SetLabel(label)
	a.extendItem.SetVisible(active && a.deadline != 0)
	a.displayItem.SetChecked(a.displayAwake)
	a.syncLidItem(active)
	a.stopItem.SetVisible(active)
	a.endItem.SetVisible(active)
	a.resumeItem.SetVisible(a.paused != 0 && (!active || a.automatic))
	status := "按时间、应用或电源条件"
	switch {
	case a.paused != 0:
		status = "当前条件已暂停"
	case a.automatic:
		status = "自动唤醒中"
	case a.rules.enabled():
		status = "自动唤醒已启用"
	}
	a.rulesItem.SetSubtitle(localization.T(status))
	if a.onChange != nil {
		a.onChange()
	}
}

func (a *keepAwake) refresh() {
	a.refreshAt(time.Now(), awakeClock())
}

func (a *keepAwake) tick() {
	a.refreshWith(time.Now(), awakeClock(), a.menuOpen != nil && a.menuOpen())
}

func (a *keepAwake) refreshAt(now time.Time, elapsed time.Duration) {
	a.refreshWith(now, elapsed, false)
}

func (a *keepAwake) refreshWith(now time.Time, elapsed time.Duration, deferStatus bool) {
	if a.assertion == 0 {
		return
	}
	if a.automatic {
		a.setStatus(fmt.Sprintf(localization.T("自动 · %s"), a.rules.reasons(a.matched&^a.paused)))
		return
	}
	if a.deadline == 0 {
		a.setStatus(localization.T("无限期"))
		return
	}
	remaining := a.deadline - elapsed
	if remaining <= 0 {
		if err := a.stop(); err != nil {
			awakeMenuError("无法结束保持唤醒", err)
			if a.assertion != 0 {
				// The timed IOKit requests have already expired.
				a.clearSession()
			}
		}
		return
	}
	if deferStatus {
		return
	}
	a.setStatus(awakeCountdownLabel(now, now.Add(remaining)))
}

func awakeCountdownLabel(now, deadline time.Time) string {
	totalSeconds := int((deadline.Sub(now) + time.Second - 1) / time.Second)
	hours, minutes, seconds := totalSeconds/3600, totalSeconds/60%60, totalSeconds%60
	countdown := fmt.Sprintf("%02d:%02d:%02d", hours, minutes, seconds)
	now, deadline = now.Local(), deadline.Local()
	end := deadline.Format("15:04")
	if now.Year() != deadline.Year() || now.YearDay() != deadline.YearDay() {
		end = deadline.Format(localization.T("唤醒结束日期格式"))
	}
	return fmt.Sprintf(localization.T("剩余 %s · %s 结束"), countdown, end)
}

func (a *keepAwake) setStatus(status string) {
	if a.lastStatus != status {
		a.menu.SetSubtitle(status)
		a.lastStatus = status
	}
}

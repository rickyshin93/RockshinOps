package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo"
	"rockshinops/internal/battery"
	"rockshinops/internal/localjson"
)

const chargeHandoffArgPrefix = "--charge-handoff="

func newChargeHandoffToken() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("handoff-%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b[:])
}

func parseChargeHandoffToken(args []string) string {
	for _, arg := range args {
		if tok, ok := strings.CutPrefix(arg, chargeHandoffArgPrefix); ok && tok != "" {
			return tok
		}
	}
	return ""
}

const (
	updateFirstCheckDelay = 10 * time.Second
	updateCheckInterval   = 24 * time.Hour
	updateRetryInterval   = time.Hour
)

const (
	updateButtonInstall = iota
	updateButtonLater
	updateButtonSkip
)

type updateState struct {
	AutomaticChecks    *bool            `json:"automaticChecks,omitempty"`
	AutomaticDownloads bool             `json:"automaticDownloads,omitzero"`
	SkippedVersion     string           `json:"skippedVersion,omitzero"`
	LastCheck          time.Time        `json:"lastCheck,omitzero"`
	Charge             *battery.Handoff `json:"charge,omitempty"`
}

type availableUpdate struct {
	Version string
	Notes   string
	install func(ctx context.Context, progress func(downloaded, total int64)) error
}

func checkAvailableUpdate(ctx context.Context) (*availableUpdate, error) {
	up, err := mygo.Updater.Check(ctx)
	if err != nil || up == nil {
		return nil, err
	}
	return &availableUpdate{Version: up.Version, Notes: up.Notes, install: up.Install}, nil
}

type updateProgressUI interface {
	Set(title, message string, progress float64)
	Close()
}

type updateManager struct {
	parent   func() *mygo.Window
	relaunch func()
	file     string

	loadOnce      sync.Once
	mu            sync.Mutex
	state         updateState
	checking      bool
	asked         bool
	installed     *availableUpdate
	relaunchToken string
	launchToken   string
	timer         *time.Timer

	enabled     func() bool
	check       func(context.Context) (*availableUpdate, error)
	version     func() string
	dialog      func(mygo.MessageOptions) (mygo.MessageResult, error)
	newProgress func(title string, cancel context.CancelFunc) updateProgressUI
	isActive    func() bool
	onActive    func(func()) func()
	now         func() time.Time
	checkEvery  time.Duration
}

func newUpdateManager(file string, parent func() *mygo.Window, relaunch func()) *updateManager {
	return &updateManager{
		parent:      parent,
		relaunch:    relaunch,
		file:        file,
		launchToken: parseChargeHandoffToken(os.Args[1:]),
		enabled:     mygo.Updater.Enabled,
		check:       checkAvailableUpdate,
		version:     mygo.App.Version,
		dialog:      mygo.Dialog.Message,
		newProgress: newUpdateProgressWindow,
		isActive:    mygo.App.IsActive,
		onActive:    mygo.App.OnDidBecomeActive,
		now:         time.Now,
		checkEvery:  updateCheckInterval,
	}
}

func (u *updateManager) start() {
	u.load()
	if !u.enabled() {
		return
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.automaticChecksLocked() {
		u.scheduleLocked(initialUpdateDelay(u.state.LastCheck, u.now(), u.checkInterval()))
	}
}

func (u *updateManager) checkInterval() time.Duration {
	if u.checkEvery > 0 {
		return u.checkEvery
	}
	return updateCheckInterval
}

func initialUpdateDelay(last, now time.Time, interval time.Duration) time.Duration {
	if last.After(now) {
		last = now
	}
	return max(updateFirstCheckDelay, last.Add(interval).Sub(now))
}

// setCheckInterval keeps an app-configured automatic check interval. It is
// set before start while the manager is still single-threaded.
func (u *updateManager) setCheckInterval(interval time.Duration) {
	if interval > 0 {
		u.checkEvery = interval
	}
}

func (u *updateManager) stop() {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.timer != nil {
		u.timer.Stop()
		u.timer = nil
	}
}

func (u *updateManager) automaticChecksLocked() bool {
	return u.state.AutomaticChecks == nil || *u.state.AutomaticChecks
}

func (u *updateManager) scheduleLocked(delay time.Duration) {
	if u.timer != nil {
		u.timer.Stop()
	}
	u.timer = time.AfterFunc(delay, func() { u.begin(false) })
}

func (u *updateManager) load() {
	u.loadOnce.Do(func() {
		data, err := os.ReadFile(u.file)
		if err != nil {
			if !errors.Is(err, fs.ErrNotExist) {
				log.Printf("Load updater state: %v", err)
			}
			return
		}
		var state updateState
		if err := json.Unmarshal(data, &state); err != nil {
			log.Printf("Parse updater state: %v", err)
			return
		}
		u.mu.Lock()
		u.state = state
		u.mu.Unlock()
	})
}

func (u *updateManager) updateState(fn func(*updateState)) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	state := u.state
	fn(&state)
	if err := localjson.Write(u.file, state); err != nil {
		log.Printf("Save updater state: %v", err)
		return err
	}
	u.state = state
	return nil
}

// Consume once, before sampling starts. The controller checks the live policy
// on its next read and relinquishes ownership if anything changed externally.
func (u *updateManager) resumeCharge(c *battery.Controller, activate func() error) {
	u.load()
	u.mu.Lock()
	h := u.state.Charge
	u.mu.Unlock()
	if h == nil {
		return
	}
	if h.Version == "" || h.Version != u.version() {
		_ = u.updateState(func(s *updateState) { s.Charge = nil })
		return
	}
	// N-P1-07 & R11-P1-5: Tokenized handoffs are cryptographically bound to the exact relaunched
	// process via --charge-handoff=<token>. If consumption failed on launch #1, any later manual
	// restart lacks the token and immediately discards the stale handoff. Legacy pre-token handoffs
	// (h.Token == "", e.g. upgrading from <=v0.5.20) remain accepted once after on-disk consumption.
	if h.Token != "" && h.Token != u.launchToken {
		_ = u.updateState(func(s *updateState) { s.Charge = nil })
		return
	}
	if h.Original < 1 || h.Original > 100 || h.Applied < 1 || h.Applied > 100 ||
		h.TopUpFrom < 0 || h.TopUpFrom >= 100 || (h.TopUpFrom != 0 && h.Applied != 100) {
		log.Print("Ignoring invalid charge limit in updater state")
		_ = u.updateState(func(s *updateState) { s.Charge = nil })
		return
	}
	if !c.Enabled() {
		if activate == nil {
			return
		}
		if err := activate(); err != nil {
			log.Printf("Preserve charge session after update: %v", err)
			return
		}
	}
	// N-P1-07: Consume the one-shot handoff on disk BEFORE claiming cross-process ownership.
	// If clearing updater state fails, refuse to claim ownership so the stale handoff cannot
	// be re-claimed on a subsequent launch of the same version after quit + external override.
	if err := u.updateState(func(s *updateState) { s.Charge = nil }); err != nil {
		log.Printf("Consume charge limit handoff: %v", err)
		return
	}
	c.ResumeHandoff(*h, func() error { return nil })
}

func (u *updateManager) relaunchArgs() []string {
	if u == nil {
		return nil
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.relaunchToken == "" {
		return nil
	}
	return []string{chargeHandoffArgPrefix + u.relaunchToken}
}

func (u *updateManager) clearRelaunchToken() {
	if u == nil {
		return
	}
	u.mu.Lock()
	u.relaunchToken = ""
	u.mu.Unlock()
}

// cancelRelaunch clears the pending relaunch token and deletes any one-shot charge handoff
// written for the canceled relaunch so a subsequent manual Quit restores hardware cleanly.
func (u *updateManager) cancelRelaunch() {
	if u == nil {
		return
	}
	u.mu.Lock()
	hadToken := u.relaunchToken != ""
	u.relaunchToken = ""
	u.mu.Unlock()
	if hadToken {
		if err := u.updateState(func(s *updateState) { s.Charge = nil }); err != nil {
			log.Printf("Clear canceled relaunch charge handoff: %v", err)
		}
	}
}

func (u *updateManager) isRelaunching() bool {
	if u == nil {
		return false
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.installed != nil && u.relaunchToken != ""
}

func (u *updateManager) ensureRelaunchToken() string {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.relaunchToken == "" {
		u.relaunchToken = newChargeHandoffToken()
	}
	return u.relaunchToken
}

func (u *updateManager) chargeHandoff() func(battery.Handoff) error {
	if u == nil {
		return nil
	}
	u.mu.Lock()
	up := u.installed
	token := u.relaunchToken
	u.mu.Unlock()
	// R11-P1-6: Only hand off hardware ownership during an actual update Relaunch (where
	// mygo.App.Relaunch passes --charge-handoff=<token>). If the user clicked "Later" and later
	// manually quits, return nil so Finish restores the original baseline cleanly instead of
	// writing a tokenized handoff that a later manual launch without CLI args would discard!
	if up == nil || token == "" {
		return nil
	}
	return func(h battery.Handoff) error {
		h.Version = up.Version
		h.Token = token
		return u.updateState(func(state *updateState) {
			state.Charge = &h
		})
	}
}

func (u *updateManager) begin(user bool) {
	u.load()
	u.mu.Lock()
	if u.checking {
		if user {
			u.asked = true
		}
		u.mu.Unlock()
		return
	}
	u.checking = true
	u.mu.Unlock()
	go u.run(user)
}

func (u *updateManager) takeAsked() bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	asked := u.asked
	u.asked = false
	return asked
}

func (u *updateManager) finish(failed bool) {
	u.mu.Lock()
	u.checking = false
	asked := u.asked
	u.asked = false
	installed := u.installed != nil
	automatic := u.automaticChecksLocked()
	u.mu.Unlock()
	if installed {
		return
	}
	if asked {
		u.begin(true)
		return
	}
	if !automatic || !u.enabled() {
		return
	}
	delay := u.checkInterval()
	if failed {
		delay = updateRetryInterval
	}
	u.mu.Lock()
	u.scheduleLocked(delay)
	u.mu.Unlock()
}

func (u *updateManager) run(user bool) {
	failed := false
	defer func() { u.finish(failed) }()
	if !u.enabled() {
		if user {
			u.show(updateUnavailableOptions(u.parentWindow()))
		}
		return
	}
	if up := u.installedUpdate(); up != nil {
		u.present(user, func() { u.offerRelaunch(up) })
		return
	}

	ctx, cancel := context.WithCancel(context.Background())
	var progress updateProgressUI
	if user {
		progress = u.newProgress(updateText().Checking, cancel)
	}
	up, err := u.check(ctx)
	canceled := errors.Is(ctx.Err(), context.Canceled)
	if progress != nil {
		progress.Close()
	}
	cancel()
	if canceled {
		return
	}
	if u.takeAsked() {
		user = true
	}
	if err != nil {
		failed = true
		if user && !errors.Is(err, context.Canceled) {
			u.show(updateErrorOptions(u.parentWindow(), true, err))
		}
		return
	}
	u.updateState(func(s *updateState) { s.LastCheck = u.now() })
	if up == nil {
		if user {
			u.show(updateUpToDateOptions(u.parentWindow(), u.version()))
		}
		return
	}

	u.mu.Lock()
	skipped := u.state.SkippedVersion == up.Version
	automatic := u.state.AutomaticDownloads
	u.mu.Unlock()
	if !user {
		if skipped {
			return
		}
		if automatic {
			u.install(up, false)
			return
		}
	}

	var result mygo.MessageResult
	var dialogErr error
	u.present(user, func() {
		result, dialogErr = u.dialog(u.availableOptions(up))
	})
	if dialogErr != nil {
		log.Printf("Update available dialog: %v", dialogErr)
		return
	}
	u.updateState(func(s *updateState) { s.AutomaticDownloads = result.CheckboxChecked })
	switch result.Button {
	case updateButtonSkip:
		u.updateState(func(s *updateState) { s.SkippedVersion = up.Version })
	case updateButtonInstall:
		u.install(up, true)
	}
}

func (u *updateManager) parentWindow() *mygo.Window {
	if u.parent == nil {
		return nil
	}
	return u.parent()
}

func (u *updateManager) requestRelaunch() {
	u.ensureRelaunchToken()
	if u.relaunch != nil {
		u.relaunch()
		return
	}
	mygo.App.Relaunch(u.relaunchArgs()...)
}

func (u *updateManager) installedUpdate() *availableUpdate {
	if u == nil {
		return nil
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.installed
}

func (u *updateManager) install(up *availableUpdate, user bool) {
	ctx, cancel := context.WithCancel(context.Background())
	var progress updateProgressUI
	if user {
		progress = u.newProgress(updateText().Downloading, cancel)
	}
	err := up.install(ctx, func(downloaded, total int64) {
		if progress == nil {
			return
		}
		if downloaded < total || total <= 0 {
			progress.Set(updateText().Downloading, updateProgressMessage(downloaded, total), updateProgressValue(downloaded, total))
		} else {
			progress.Set(updateText().Installing, "", -1)
		}
	})
	canceled := errors.Is(ctx.Err(), context.Canceled)
	if progress != nil {
		progress.Close()
	}
	cancel()
	if canceled {
		return
	}
	if err != nil {
		u.present(user, func() { u.show(updateErrorOptions(u.parentWindow(), false, err)) })
		return
	}
	u.mu.Lock()
	u.installed = up
	u.mu.Unlock()
	u.present(user, func() { u.offerRelaunch(up) })
}

func (u *updateManager) offerRelaunch(up *availableUpdate) {
	result, err := u.dialog(updateReadyOptions(u.parentWindow(), up.Version))
	if err != nil {
		log.Printf("Update relaunch dialog: %v", err)
		return
	}
	if result.Button == 0 {
		u.requestRelaunch()
	}
}

func (u *updateManager) show(opts mygo.MessageOptions) {
	if _, err := u.dialog(opts); err != nil {
		log.Printf("Update dialog: %v", err)
	}
}

func (u *updateManager) present(user bool, fn func()) {
	if user || u.isActive() {
		fn()
		return
	}
	done := make(chan struct{})
	var mu sync.Mutex
	var off func()
	fired := false
	fire := func() {
		mu.Lock()
		if fired {
			mu.Unlock()
			return
		}
		fired = true
		remove := off
		mu.Unlock()
		if remove != nil {
			remove()
		}
		fn()
		close(done)
	}
	registered := u.onActive(fire)
	mu.Lock()
	off = registered
	alreadyFired := fired
	mu.Unlock()
	if alreadyFired {
		registered()
	}
	if u.isActive() {
		fire()
	}
	<-done
}

func (u *updateManager) availableOptions(up *availableUpdate) mygo.MessageOptions {
	u.mu.Lock()
	automatic := u.state.AutomaticDownloads
	u.mu.Unlock()
	detail := updateText().availableDetail(mygo.App.Name(), up.Version, u.version())
	if notes := updateNotesSummary(up.Notes); notes != "" {
		detail += "\n\n" + updateText().ReleaseNotes + "\n" + notes
	}
	return mygo.MessageOptions{
		Parent:          u.parentWindow(),
		Type:            mygo.MessageInfo,
		Title:           updateText().availableTitle(mygo.App.Name()),
		Message:         updateText().availableTitle(mygo.App.Name()),
		Detail:          detail,
		Buttons:         []string{updateText().Install, updateText().RemindLater, updateText().Skip},
		DefaultButton:   updateButtonInstall,
		CancelButton:    updateButtonLater,
		CheckboxLabel:   updateText().AutomaticDownloads,
		CheckboxChecked: automatic,
	}
}

func updateReadyOptions(parent *mygo.Window, version string) mygo.MessageOptions {
	return mygo.MessageOptions{
		Parent:        parent,
		Type:          mygo.MessageWarning,
		Title:         updateText().Ready,
		Message:       updateText().Ready,
		Detail:        updateText().readyDetail(mygo.App.Name(), version),
		Buttons:       []string{updateText().Relaunch, updateText().Later},
		DefaultButton: 0,
		CancelButton:  1,
	}
}

func updateUpToDateOptions(parent *mygo.Window, version string) mygo.MessageOptions {
	return mygo.MessageOptions{
		Parent:        parent,
		Type:          mygo.MessageInfo,
		Title:         updateText().UpToDate,
		Message:       updateText().UpToDate,
		Detail:        updateText().upToDateDetail(mygo.App.Name(), version),
		Buttons:       []string{updateText().OK},
		DefaultButton: 0,
		CancelButton:  0,
	}
}

func updateUnavailableOptions(parent *mygo.Window) mygo.MessageOptions {
	return mygo.MessageOptions{
		Parent:        parent,
		Type:          mygo.MessageInfo,
		Title:         updateText().Unavailable,
		Message:       updateText().Unavailable,
		Detail:        updateText().unavailableDetail(mygo.App.Name()),
		Buttons:       []string{updateText().OK},
		DefaultButton: 0,
		CancelButton:  0,
	}
}

func updateErrorOptions(parent *mygo.Window, checking bool, err error) mygo.MessageOptions {
	detail := updateText().installErrorDetail(err)
	if checking {
		detail = updateText().checkErrorDetail(err)
	}
	return mygo.MessageOptions{
		Parent:        parent,
		Type:          mygo.MessageError,
		Title:         updateText().Error,
		Message:       updateText().Error,
		Detail:        detail,
		Buttons:       []string{updateText().OK},
		DefaultButton: 0,
		CancelButton:  0,
	}
}

func updateProgressValue(downloaded, total int64) float64 {
	if total <= 0 {
		return -1
	}
	return float64(downloaded) / float64(total)
}

func updateProgressMessage(downloaded, total int64) string {
	if total <= 0 {
		return ""
	}
	return updateText().progress(updateMegabytes(downloaded), updateMegabytes(total))
}

func updateMegabytes(bytes int64) string {
	return fmt.Sprintf("%.1f MB", float64(bytes)/1e6)
}

func updateNotesSummary(notes string) string {
	notes = strings.TrimSpace(notes)
	if notes == "" {
		return ""
	}
	const maxLines, maxRunes = 8, 900
	lines := strings.Split(notes, "\n")
	truncated := false
	if len(lines) > maxLines {
		lines = lines[:maxLines]
		truncated = true
	}
	notes = strings.TrimSpace(strings.Join(lines, "\n"))
	if utf8.RuneCountInString(notes) > maxRunes {
		runes := []rune(notes)
		notes = strings.TrimSpace(string(runes[:maxRunes]))
		truncated = true
	}
	if truncated {
		notes += "\n…"
	}
	return notes
}

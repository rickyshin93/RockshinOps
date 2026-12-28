//go:build darwin

package menubar

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework Cocoa -framework ApplicationServices -framework Carbon
#include <stdlib.h>
#include "platform_darwin.h"
*/
import "C"

import (
	"encoding/json"
	"errors"
	"sync"
	"time"
	"unsafe"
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

//export rockshin_menubar_action
func rockshin_menubar_action(action *C.char) {
	command := C.GoString(action)
	go emitAction(command)
}

//export rockshin_menubar_ui_event
func rockshin_menubar_ui_event(kind *C.char, wid C.uint, pid C.int, openMenu C.int, lifecycleGen C.uint64_t, actionGen C.uint64_t) {
	ev := UIEvent{
		Kind:      C.GoString(kind),
		ID:        uint32(wid),
		PID:       int(pid),
		OpenMenu:  openMenu != 0,
		Lifecycle: uint64(lifecycleGen),
		Action:    uint64(actionGen),
	}
	go func() {
		if eng := getActiveEngine(); eng != nil {
			eng.HandleUIEvent(ev)
		}
	}()
}

//export rockshin_menubar_assessment_result
func rockshin_menubar_assessment_result(generation C.uint64_t, ok C.int) {
	gen := uint64(generation)
	accepted := ok != 0
	go func() {
		if eng := getActiveEngine(); eng != nil {
			eng.HandleAssessmentResult(gen, accepted)
		}
	}()
}

func newPlatformDriver() (Driver, LayoutStore) {
	C.rockshin_mb_seed_storage_item_position()
	d := &darwinDriver{}
	return d, darwinLayoutStore{}
}

func cGoStringFree(p *C.char) (string, bool) {
	if p == nil {
		return "", false
	}
	defer C.free(unsafe.Pointer(p))
	return C.GoString(p), true
}

func marshalCString(v any) (*C.char, func()) {
	raw, _ := json.Marshal(v)
	cs := C.CString(string(raw))
	return cs, func() { C.free(unsafe.Pointer(cs)) }
}

type darwinLayoutStore struct{}

func (darwinLayoutStore) Load() LayoutData {
	raw, ok := cGoStringFree(C.rockshin_mb_load_layout())
	out := LayoutData{Sections: map[string]string{}}
	if !ok {
		return out
	}
	_ = json.Unmarshal([]byte(raw), &out)
	if out.Sections == nil {
		out.Sections = map[string]string{}
	}
	return out
}

func (darwinLayoutStore) Save(l LayoutData) {
	cs, free := marshalCString(l)
	defer free()
	C.rockshin_mb_save_layout(cs)
}

type darwinDriver struct {
	ws    darwinWindowServerPort
	agent darwinAgentPort
}

func (d *darwinDriver) Capabilities() Capabilities {
	raw, ok := cGoStringFree(C.rockshin_mb_capabilities())
	if !ok {
		return Capabilities{}
	}
	var caps Capabilities
	_ = json.Unmarshal([]byte(raw), &caps)
	return caps
}

func (d *darwinDriver) ApplyUI(settings Settings, stringsMap map[string]string, tok UIToken) error {
	cs, free := marshalCString(map[string]any{"settings": settings, "strings": stringsMap})
	defer free()
	if errText, ok := cGoStringFree(C.rockshin_mb_apply_ui(cs, C.uint64_t(tok.Lifecycle), C.uint64_t(tok.Action))); ok && errText != "" {
		return errors.New(errText)
	}
	return nil
}

func (d *darwinDriver) RevokeInput(lifecycleGen uint64, restoreToken uint64, terminal bool) {
	term := C.int(0)
	if terminal {
		term = 1
	}
	C.rockshin_mb_revoke_input(C.uint64_t(lifecycleGen), C.uint64_t(restoreToken), term)
}

func (d *darwinDriver) StopUI(lifecycleGen uint64) {
	// Wait until every admitted background AX press / capture / gesture op finishes before
	// tearing down AppKit UI (drainTimeoutMs=-1 never drops an in-flight op after 1s).
	C.rockshin_mb_stop_ui(C.uint64_t(lifecycleGen), -1)
}

func (d *darwinDriver) LocalizeUI(stringsMap map[string]string) {
	cs, free := marshalCString(stringsMap)
	defer free()
	C.rockshin_mb_localize_ui(cs)
}

func (d *darwinDriver) RequestPermission(permission string) error {
	cs := C.CString(permission)
	defer C.free(unsafe.Pointer(cs))
	if errText, ok := cGoStringFree(C.rockshin_mb_request_permission(cs)); ok && errText != "" {
		return errors.New(errText)
	}
	return nil
}

func (d *darwinDriver) SetMenusHidden(hidden bool, tok UIToken) {
	v := C.int(0)
	if hidden {
		v = 1
	}
	C.rockshin_mb_set_menus_hidden(v, C.uint64_t(tok.Lifecycle), C.uint64_t(tok.Action))
}

func (d *darwinDriver) CollapseUI(tok UIToken) {
	C.rockshin_mb_collapse_ui(C.uint64_t(tok.Lifecycle), C.uint64_t(tok.Action))
}

func (d *darwinDriver) ShowPanel(search bool, items []Item, notice string, imageVersion uint64, snapshotVersion uint64, tok UIToken) {
	s := C.int(0)
	if search {
		s = 1
	}
	itemsCS, freeItems := marshalCString(items)
	defer freeItems()
	noticeCS := C.CString(notice)
	defer C.free(unsafe.Pointer(noticeCS))
	C.rockshin_mb_show_panel(s, itemsCS, noticeCS, C.uint64_t(imageVersion), C.uint64_t(snapshotVersion), C.uint64_t(tok.Lifecycle), C.uint64_t(tok.Action))
}

func (d *darwinDriver) ReconcilePanel(items []Item, notice string, imageVersion uint64, snapshotVersion uint64, lifecycleGen uint64) {
	itemsCS, freeItems := marshalCString(items)
	defer freeItems()
	noticeCS := C.CString(notice)
	defer C.free(unsafe.Pointer(noticeCS))
	C.rockshin_mb_reconcile_panel(itemsCS, noticeCS, C.uint64_t(imageVersion), C.uint64_t(snapshotVersion), C.uint64_t(lifecycleGen))
}

func (d *darwinDriver) DismissPanel(tok UIToken) {
	C.rockshin_mb_dismiss_panel(C.uint64_t(tok.Lifecycle), C.uint64_t(tok.Action))
}
func (d *darwinDriver) ArmRehide(tok UIToken) {
	C.rockshin_mb_arm_rehide(C.uint64_t(tok.Lifecycle), C.uint64_t(tok.Action))
}
func (d *darwinDriver) CancelRehide(tok UIToken) {
	C.rockshin_mb_cancel_rehide(C.uint64_t(tok.Lifecycle), C.uint64_t(tok.Action))
}

func (d *darwinDriver) ScheduleTemporaryCheck(interval time.Duration, lifecycleGen uint64, tempToken uint64) {
	C.rockshin_mb_schedule_temp_check(C.double(interval.Seconds()), C.uint64_t(lifecycleGen), C.uint64_t(tempToken))
}

func (d *darwinDriver) CancelTemporaryCheck(tempToken uint64) {
	C.rockshin_mb_cancel_temp_check(C.uint64_t(tempToken))
}

func (d *darwinDriver) SetToggleTooltip(tip string) {
	cs := C.CString(tip)
	defer C.free(unsafe.Pointer(cs))
	C.rockshin_mb_set_toggle_tooltip(cs)
}

func (d *darwinDriver) ShowAlert(message string, lifecycleGen uint64) {
	cs := C.CString(message)
	defer C.free(unsafe.Pointer(cs))
	C.rockshin_mb_show_alert(cs, C.uint64_t(lifecycleGen))
}

func (d *darwinDriver) PressedMouseButtons() bool {
	return C.rockshin_mb_pressed_mouse_buttons() != 0
}

func (d *darwinDriver) VisibleWindowIDs(pid int) map[uint32]bool {
	raw, ok := cGoStringFree(C.rockshin_mb_visible_window_ids(C.int(pid)))
	out := map[uint32]bool{}
	if !ok {
		return out
	}
	var ids []uint32
	if json.Unmarshal([]byte(raw), &ids) == nil {
		for _, id := range ids {
			out[id] = true
		}
	}
	return out
}

func (d *darwinDriver) TemporaryMenuVisible(ownerPID int, anchor Rect, baseline map[uint32]bool, unknownPID bool, agentMode bool) bool {
	ids := make([]uint32, 0, len(baseline))
	for id := range baseline {
		ids = append(ids, id)
	}
	baseCS, freeBase := marshalCString(ids)
	defer freeBase()
	unk, ag := C.int(0), C.int(0)
	if unknownPID {
		unk = 1
	}
	if agentMode {
		ag = 1
	}
	return C.rockshin_mb_temp_menu_visible(
		C.int(ownerPID),
		C.double(anchor.X), C.double(anchor.Y), C.double(anchor.Width), C.double(anchor.Height),
		baseCS, unk, ag,
	) != 0
}

func (d *darwinDriver) UpdatePanelButtonImage(id uint32, pid int, dataURL string, version uint64, lifecycleGen uint64) {
	cs := C.CString(dataURL)
	defer C.free(unsafe.Pointer(cs))
	C.rockshin_mb_update_panel_button_image(C.uint(id), C.int(pid), cs, C.uint64_t(version), C.uint64_t(lifecycleGen))
}

func (d *darwinDriver) PruneCachedImages(identities []ItemIdentity, pruneVersion uint64) {
	payload := make([]map[string]any, 0, len(identities))
	for _, ident := range identities {
		payload = append(payload, map[string]any{"id": ident.ID, "pid": ident.PID})
	}
	cs, free := marshalCString(payload)
	defer free()
	C.rockshin_mb_prune_cached_images(cs, C.uint64_t(pruneVersion))
}

func (d *darwinDriver) WindowServer() WindowServerPort {
	if C.rockshin_mb_uses_agent() != 0 {
		return nil
	}
	return &d.ws
}

func (d *darwinDriver) Agent() AgentPort {
	if C.rockshin_mb_uses_agent() == 0 {
		return nil
	}
	return &d.agent
}

// --- WindowServer 15/26 Port ---

type darwinWindowServerPort struct{}

func (darwinWindowServerPort) ScanWindows() (WindowServerSnapshot, error) {
	raw, ok := cGoStringFree(C.rockshin_mb_ws_scan())
	if !ok {
		return WindowServerSnapshot{}, ErrItemListUnavailable
	}
	var snap WindowServerSnapshot
	if err := json.Unmarshal([]byte(raw), &snap); err != nil {
		return WindowServerSnapshot{}, err
	}
	return snap, nil
}

func (darwinWindowServerPort) ScanAXExtras() []AXExtra {
	raw, ok := cGoStringFree(C.rockshin_mb_ws_ax_extras())
	if !ok {
		return nil
	}
	var out []AXExtra
	_ = json.Unmarshal([]byte(raw), &out)
	return out
}

func (darwinWindowServerPort) WindowFrame(wid uint32, ownerPID int) (Rect, bool) {
	var x, y, w, h C.double
	if C.rockshin_mb_ws_window_frame(C.uint(wid), C.int(ownerPID), &x, &y, &w, &h) == 0 {
		return Rect{}, false
	}
	return Rect{X: float64(x), Y: float64(y), Width: float64(w), Height: float64(h)}, true
}

func (darwinWindowServerPort) WaitForFrameChange(wid uint32, initial Rect, timeout time.Duration) bool {
	return C.rockshin_mb_ws_wait_frame_change(
		C.uint(wid),
		C.double(initial.X), C.double(initial.Y), C.double(initial.Width), C.double(initial.Height),
		C.double(timeout.Seconds()),
	) != 0
}

func (darwinWindowServerPort) DeliverMoveGesture(plan WindowMovePlan, lifecycleGen uint64) bool {
	return C.rockshin_mb_ws_deliver_move(
		C.uint(plan.WID), C.int(plan.PID),
		C.double(plan.Original.X), C.double(plan.Original.Y), C.double(plan.Original.Width), C.double(plan.Original.Height),
		C.uint(plan.DestWID), C.double(plan.Target.X), C.double(plan.Target.Y),
		C.double(0.25), C.uint64_t(lifecycleGen),
	) != 0
}

func (darwinWindowServerPort) ClickPoint(p Point, lifecycleGen uint64) bool {
	return C.rockshin_mb_ws_click_point(C.double(p.X), C.double(p.Y), C.uint64_t(lifecycleGen)) != 0
}

func (darwinWindowServerPort) PointVisibleOnAnyScreen(p Point) bool {
	return C.rockshin_mb_ws_point_visible(C.double(p.X), C.double(p.Y)) != 0
}

func (darwinWindowServerPort) SetDividerLengths(expanded, showingAll bool, tok UIToken) {
	e, a := C.int(0), C.int(0)
	if expanded {
		e = 1
	}
	if showingAll {
		a = 1
	}
	C.rockshin_mb_ws_set_lengths(e, a, C.uint64_t(tok.Lifecycle), C.uint64_t(tok.Action))
}

func (darwinWindowServerPort) DividerWindowID() uint32 {
	return uint32(C.rockshin_mb_ws_divider_wid())
}

func (darwinWindowServerPort) CaptureWindowIcon(wid uint32, pid int, lifecycleGen uint64) (string, error) {
	var unsupported C.int
	url, ok := cGoStringFree(C.rockshin_mb_ws_capture(C.uint(wid), C.int(pid), C.uint64_t(lifecycleGen), &unsupported))
	if unsupported != 0 {
		return "", ErrCaptureUnsupported
	}
	if !ok || url == "" {
		return "", errors.New("empty capture")
	}
	return url, nil
}

// --- MenuBarAgent 27 Port ---

type darwinAgentPort struct{}

func (darwinAgentPort) ScanSlots() (AgentSnapshot, error) {
	raw, ok := cGoStringFree(C.rockshin_mb_agent_scan())
	if !ok {
		return AgentSnapshot{}, ErrItemListUnavailable
	}
	var snap AgentSnapshot
	if err := json.Unmarshal([]byte(raw), &snap); err != nil {
		return AgentSnapshot{}, err
	}
	return snap, nil
}

func (darwinAgentPort) OwnItemNames() []string {
	raw, ok := cGoStringFree(C.rockshin_mb_agent_own_names())
	if !ok {
		return nil
	}
	var out []string
	_ = json.Unmarshal([]byte(raw), &out)
	return out
}

func (darwinAgentPort) BarWindows() []AgentBarWindow {
	raw, ok := cGoStringFree(C.rockshin_mb_agent_bar_windows())
	if !ok {
		return nil
	}
	var out []AgentBarWindow
	_ = json.Unmarshal([]byte(raw), &out)
	return out
}

func (darwinAgentPort) SyncOwnItems(visibility map[string]bool, generation uint64) {
	cs, free := marshalCString(visibility)
	defer free()
	C.rockshin_mb_agent_sync_own(cs, C.uint64_t(generation))
}

func (darwinAgentPort) RestoreOwnItems(generation uint64) {
	C.rockshin_mb_agent_restore_own(C.uint64_t(generation))
}

func (darwinAgentPort) ApplyAssessment(plan AssessmentPlan, generation uint64, timeout time.Duration, wait bool) error {
	cs, free := marshalCString(plan)
	defer free()
	w := C.int(0)
	if wait {
		w = 1
	}
	if C.rockshin_mb_agent_apply_assessment(cs, C.uint64_t(generation), C.double(timeout.Seconds()), w) == 0 {
		return errors.New("assessment activation failed")
	}
	return nil
}

func (darwinAgentPort) ClearAssessment(generation uint64) {
	C.rockshin_mb_agent_clear_assessment(C.uint64_t(generation))
}

func (darwinAgentPort) DragItem(frame Rect, pid int, to Point, lifecycleGen uint64) bool {
	return C.rockshin_mb_agent_drag(
		C.double(frame.X), C.double(frame.Y), C.double(frame.Width), C.double(frame.Height),
		C.int(pid), C.double(to.X), C.double(to.Y), C.uint64_t(lifecycleGen),
	) != 0
}

func (darwinAgentPort) PinElementHandle(elementHandle uint64) bool {
	return C.rockshin_mb_agent_pin_handle(C.uint64_t(elementHandle)) != 0
}

func (darwinAgentPort) UnpinElementHandle(elementHandle uint64) {
	C.rockshin_mb_agent_unpin_handle(C.uint64_t(elementHandle))
}

func (darwinAgentPort) PressItem(elementHandle uint64, frame Rect, pid int, lifecycleGen uint64) bool {
	return C.rockshin_mb_agent_press(
		C.uint64_t(elementHandle),
		C.double(frame.X), C.double(frame.Y), C.double(frame.Width), C.double(frame.Height),
		C.int(pid), C.uint64_t(lifecycleGen),
	) != 0
}

func (darwinAgentPort) ClickOwnItem(autosaveName string, lifecycleGen uint64) (Rect, bool) {
	cs := C.CString(autosaveName)
	defer C.free(unsafe.Pointer(cs))
	var x, y, w, h C.double
	if C.rockshin_mb_agent_click_own(cs, &x, &y, &w, &h, C.uint64_t(lifecycleGen)) == 0 {
		return Rect{}, false
	}
	return Rect{X: float64(x), Y: float64(y), Width: float64(w), Height: float64(h)}, true
}

func (darwinAgentPort) ControlCenterPID() int {
	return int(C.rockshin_mb_agent_control_center_pid())
}

func (darwinAgentPort) AgentPID() int {
	return int(C.rockshin_mb_agent_pid())
}

func (darwinAgentPort) EnsureFallbackIcon(req FallbackIconRequest) string {
	bCS := C.CString(req.Bundle)
	defer C.free(unsafe.Pointer(bCS))
	nCS := C.CString(req.Name)
	defer C.free(unsafe.Pointer(nCS))
	d := C.int(0)
	if req.Dark {
		d = 1
	}
	url, _ := cGoStringFree(C.rockshin_mb_agent_fallback_icon(C.uint(req.ID), C.int(req.PID), bCS, C.int(req.SysID), nCS, d))
	return url
}

func (darwinAgentPort) CaptureAgentIcon(spec AgentCaptureSpec, lifecycleGen uint64) (string, error) {
	fixed, dark := C.int(0), C.int(0)
	if spec.Dark {
		dark = 1
	}
	if spec.FixedSystem {
		fixed = 1
	}
	var unsupported C.int
	url, ok := cGoStringFree(C.rockshin_mb_agent_capture(
		C.uint(spec.BarWID),
		C.double(spec.CropRect.X), C.double(spec.CropRect.Y), C.double(spec.CropRect.Width), C.double(spec.CropRect.Height),
		fixed, dark, C.uint(spec.ID), C.int(spec.PID), C.uint64_t(lifecycleGen), &unsupported,
	))
	if unsupported != 0 {
		return "", ErrCaptureUnsupported
	}
	if !ok || url == "" {
		return "", errors.New("empty capture")
	}
	return url, nil
}

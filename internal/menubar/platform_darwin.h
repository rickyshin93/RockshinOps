#ifndef ROCKSHIN_MENUBAR_PLATFORM_DARWIN_H
#define ROCKSHIN_MENUBAR_PLATFORM_DARWIN_H

#include <stdint.h>

// Go-exported asynchronous callbacks (must never block the AppKit main thread).
extern void rockshin_menubar_action(char *action);
extern void rockshin_menubar_ui_event(char *kind, unsigned int wid, int pid, int openMenu, uint64_t lifecycleGen, uint64_t actionGen);
extern void rockshin_menubar_assessment_result(uint64_t generation, int ok);

// Shared UI host C entry points (implemented in panel_darwin.m).
int rockshin_mb_uses_agent(void);
char *rockshin_mb_capabilities(void);
char *rockshin_mb_apply_ui(const char *jsonPayload, uint64_t lifecycleGen, uint64_t uiGen);
void rockshin_mb_revoke_input(uint64_t lifecycleGen, uint64_t restoreToken, int terminal);
int rockshin_mb_drain_ops(int timeoutMs);
int rockshin_mb_stop_ui(uint64_t lifecycleGen, int drainTimeoutMs);
void rockshin_mb_localize_ui(const char *jsonStrings);
char *rockshin_mb_request_permission(const char *permission);
void rockshin_mb_set_menus_hidden(int hidden, uint64_t lifecycleGen, uint64_t uiGen);
void rockshin_mb_collapse_ui(uint64_t lifecycleGen, uint64_t uiGen);
void rockshin_mb_show_panel(int search, const char *jsonItems, const char *notice, uint64_t imageVersion, uint64_t snapshotVersion, uint64_t lifecycleGen, uint64_t uiGen);
void rockshin_mb_reconcile_panel(const char *jsonItems, const char *notice, uint64_t imageVersion, uint64_t snapshotVersion, uint64_t lifecycleGen);
void rockshin_mb_dismiss_panel(uint64_t lifecycleGen, uint64_t uiGen);
void rockshin_mb_seed_storage_item_position(void);
void rockshin_mb_arm_rehide(uint64_t lifecycleGen, uint64_t uiGen);
void rockshin_mb_cancel_rehide(uint64_t lifecycleGen, uint64_t uiGen);
void rockshin_mb_schedule_temp_check(double intervalSec, uint64_t lifecycleGen, uint64_t tempToken);
void rockshin_mb_cancel_temp_check(uint64_t tempToken);
void rockshin_mb_set_toggle_tooltip(const char *tip);
void rockshin_mb_show_alert(const char *message, uint64_t lifecycleGen);
int rockshin_mb_pressed_mouse_buttons(void);
char *rockshin_mb_visible_window_ids(int pid);
int rockshin_mb_temp_menu_visible(int ownerPID, double x, double y, double w, double h, const char *jsonBaseline, int unknownPID, int agentMode);
void rockshin_mb_update_panel_button_image(unsigned int wid, int pid, const char *dataURL, uint64_t version, uint64_t lifecycleGen);
void rockshin_mb_prune_cached_images(const char *jsonIdentities, uint64_t pruneVersion);
char *rockshin_mb_load_layout(void);
void rockshin_mb_save_layout(const char *jsonLayout);

// WindowServer 15/26 adapter C entry points (implemented in windowserver_darwin.m).
char *rockshin_mb_ws_scan(void);
char *rockshin_mb_ws_ax_extras(void);
int rockshin_mb_ws_window_frame(unsigned int wid, int ownerPID, double *x, double *y, double *w, double *h);
int rockshin_mb_ws_wait_frame_change(unsigned int wid, double x, double y, double w, double h, double timeoutSec);
int rockshin_mb_ws_deliver_move(unsigned int wid, int pid, double origX, double origY, double origW, double origH, unsigned int destWID, double targetX, double targetY, double timeoutSec, uint64_t lifecycleGen);
int rockshin_mb_ws_click_point(double x, double y, uint64_t lifecycleGen);
int rockshin_mb_ws_point_visible(double x, double y);
void rockshin_mb_ws_set_lengths(int expanded, int showingAll, uint64_t lifecycleGen, uint64_t uiGen);
unsigned int rockshin_mb_ws_divider_wid(void);
char *rockshin_mb_ws_capture(unsigned int wid, int pid, uint64_t lifecycleGen, int *unsupported);

// MenuBarAgent 27 adapter C entry points (implemented in agent_darwin.m).
char *rockshin_mb_agent_scan(void);
char *rockshin_mb_agent_own_names(void);
char *rockshin_mb_agent_bar_windows(void);
void rockshin_mb_agent_sync_own(const char *jsonVisibility, uint64_t generation);
void rockshin_mb_agent_restore_own(uint64_t generation);
int rockshin_mb_agent_apply_assessment(const char *jsonPlan, uint64_t generation, double timeoutSec, int wait);
void rockshin_mb_agent_clear_assessment(uint64_t generation);
int rockshin_mb_agent_drag(double x, double y, double w, double h, int pid, double toX, double toY, uint64_t lifecycleGen);
int rockshin_mb_agent_pin_handle(uint64_t handle);
void rockshin_mb_agent_unpin_handle(uint64_t handle);
int rockshin_mb_agent_press(uint64_t handle, double x, double y, double w, double h, int pid, uint64_t lifecycleGen);
int rockshin_mb_agent_click_own(const char *autosaveName, double *x, double *y, double *w, double *h, uint64_t lifecycleGen);
int rockshin_mb_agent_control_center_pid(void);
int rockshin_mb_agent_pid(void);
char *rockshin_mb_agent_fallback_icon(unsigned int wid, int pid, const char *bundle, int sysID, const char *name, int dark);
char *rockshin_mb_agent_capture(unsigned int barWID, double x, double y, double w, double h, int fixedSystem, int dark, unsigned int wid, int pid, uint64_t lifecycleGen, int *unsupported);

#ifdef __OBJC__
#import <Cocoa/Cocoa.h>
#import <ApplicationServices/ApplicationServices.h>

NSInteger MBOSMajorVersion(void);
BOOL MBUsesMenuBarAgent(void);
BOOL MBIsMacOS26(void);
BOOL MBInputAllowed(uint64_t lifecycleGen);
BOOL MBCaptureAllowed(uint64_t lifecycleGen);
BOOL MBBeginInputOp(uint64_t lifecycleGen);
void MBEndInputOp(void);
BOOL MBBeginCaptureOp(uint64_t lifecycleGen);
void MBEndCaptureOp(void);
BOOL MBPostHIDEventIfAllowed(uint64_t lifecycleGen, CGEventRef event);
BOOL MBPostSessionEventIfAllowed(uint64_t lifecycleGen, CGEventRef event);
BOOL MBPostPidEventIfAllowed(uint64_t lifecycleGen, pid_t pid, CGEventRef event);
void MBPostCompensatingHIDRelease(CGEventRef event);
void MBPostCompensatingPidRelease(pid_t pid, CGEventRef event);
void MBPostCompensatingSessionRelease(CGEventRef event);
BOOL MBWarpCursorIfAllowed(uint64_t lifecycleGen, CGPoint point);
void MBRestoreCursorIfAllowed(uint64_t lifecycleGen, CGPoint previous, CGPoint target);
BOOL MBTestInputSinkActive(void);
typedef void (*MBTestInputSinkFn)(const char *kind, CGEventType type, CGPoint point, pid_t pid, BOOL compensating);
typedef BOOL (*MBTestAXPressFn)(uint64_t handle);
typedef CGImageRef (*MBTestCaptureFn)(unsigned int wid, CGRect rect);
void rockshin_mb_set_test_input_sink(MBTestInputSinkFn sink);
void rockshin_mb_set_test_ax_press_hook(MBTestAXPressFn hook);
void rockshin_mb_set_test_capture_hook(MBTestCaptureFn hook);
MBTestAXPressFn MBGetTestAXPressHook(void);
MBTestCaptureFn MBGetTestCaptureHook(void);
void rockshin_mb_test_set_input_gate(uint64_t lifecycleGen, int active);
BOOL MBRunAgentDragSequence(CGPoint from, CGPoint to, CGPoint previous, uint64_t lifecycleGen, BOOL sleepBetweenSteps);
id MBMain(id (^work)(void));

typedef void (^MBAssessmentCompleteBlock)(id assertion, NSError *err);
typedef void (*MBAssessmentActivatorFn)(NSArray<NSString *> *sysIDs, NSArray<NSString *> *bundles, MBAssessmentCompleteBlock completion);
typedef void (*MBAssessmentInvalidatorFn)(id assertion);
void rockshin_mb_agent_set_test_activator(MBAssessmentActivatorFn activator, MBAssessmentInvalidatorFn invalidator);
NSString *MBText(NSDictionary *strings, NSString *key);
// Boxing C comparisons or AX Boolean values directly can produce JSON numbers instead of Go bools.
static inline NSNumber *MBJSONBool(BOOL value) { return value ? @YES : @NO; }
char *MBJSONCString(id obj);
id MBParseJSONCString(const char *raw);
char *MBAgentSnapshotJSON(NSArray<NSDictionary *> *rawSlots);
char *MBWindowServerSnapshotJSON(NSArray<NSDictionary *> *windows);

CGRect MBRect(NSDictionary *window);
NSArray *MBWindows(void);
NSArray *MBOnscreenWindows(void);
BOOL MBIceRunning(void);
void MBRestoreCursor(CGPoint previous, CGPoint target);

NSBitmapImageRep *MBTrimCapture(NSBitmapImageRep *rep);
NSImage *MBCapturedIcon(CGImageRef image);
NSImage *MBApplicationIcon(NSRunningApplication *app);
NSString *MBPNG(NSImage *image);
NSImage *MBControlImage(void);
NSString *MBControlPNG(BOOL dark);
NSString *MBPreviewPNG(NSImage *image, NSSize size, BOOL dark);

NSArray<NSStatusItem *> *MBOwnItems(void);
id MBAXCopyAttribute(AXUIElementRef el, CFStringRef attr);
NSString *MBAXString(AXUIElementRef el, CFStringRef attr);
CGRect MBAXFrame(AXUIElementRef el);
CGRect MBAgentBarAtPoint(CGPoint point);
BOOL MBAgentPointIsBlank(CGPoint point, NSArray *slots);
NSArray<NSDictionary *> *MBParseAgentSlots(NSArray *children, pid_t agentPID, NSString *controlCenterOwner);
NSArray<NSDictionary *> *MBScanAgentSlots(void);
BOOL MBAgentHitMatches(CGPoint point, pid_t pid, CGRect frame);
CGImageRef MBStripMenuBarBackground(CGImageRef src, BOOL fixedSystemItem, BOOL dark) CF_RETURNS_RETAINED;

@interface MBUIHost : NSObject <NSSearchFieldDelegate>
+ (instancetype)shared;
@property(readonly) NSStatusItem *control;
@property(readonly) NSStatusItem *divider;
@property(readonly) NSStatusItem *always;
@property(readonly) BOOL panelPresented;
@property(readonly) BOOL panelIsDark;
@property(readonly) NSDictionary *settings;
@property(readonly) NSDictionary *strings;
- (void)cacheImage:(NSImage *)image dataURL:(NSString *)url forID:(uint32_t)wid pid:(pid_t)pid;
- (NSImage *)cachedImageForID:(uint32_t)wid pid:(pid_t)pid;
- (void)setDividerExpanded:(BOOL)expanded showingAll:(BOOL)showingAll lifecycleGen:(uint64_t)lifecycleGen uiGen:(uint64_t)uiGen;
@end

#endif
#endif

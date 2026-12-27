#import "platform_darwin.h"
#import "events_darwin.h"
#import <dlfcn.h>

static NSArray *MBRegisteredWindows(void) {
    NSArray *windows = MBWindows();
    typedef int32_t (*MainConnection)(void);
    typedef CGError (*MenuBarWindowList)(int32_t, int32_t, int32_t, CGWindowID *, int32_t *);
    static MainConnection connection;
    static MenuBarWindowList list;
    static dispatch_once_t once;
    dispatch_once(&once, ^{
        connection = (MainConnection)dlsym(RTLD_DEFAULT, "CGSMainConnectionID");
        list = (MenuBarWindowList)dlsym(RTLD_DEFAULT, "CGSGetProcessMenuBarWindowList");
    });
    int32_t capacity = (int32_t)MAX((NSUInteger)1, windows.count), count = 0;
    NSMutableData *buffer = [NSMutableData dataWithLength:(NSUInteger)capacity * sizeof(CGWindowID)];
    CGWindowID *ids = buffer.mutableBytes;
    if (!connection || !list || list(connection(), 0, capacity, ids, &count) != kCGErrorSuccess || count < 0 || count > capacity) {
        return nil;
    }
    NSMutableSet *registered = [NSMutableSet setWithCapacity:(NSUInteger)count];
    for (int32_t i = 0; i < count; i++) [registered addObject:@(ids[i])];
    NSMutableArray *items = [NSMutableArray arrayWithCapacity:(NSUInteger)count];
    for (NSDictionary *w in windows) {
        if ([registered containsObject:w[(__bridge NSString *)kCGWindowNumber]]) [items addObject:w];
    }
    return items;
}

static CGRect MBWindowFrame(CGWindowID wid, pid_t owner) {
    const void *value = (const void *)(uintptr_t)wid;
    CFArrayRef ids = CFArrayCreate(NULL, &value, 1, NULL);
    NSArray *windows = CFBridgingRelease(CGWindowListCreateDescriptionFromArray(ids));
    CFRelease(ids);
    for (NSDictionary *window in windows) {
        if ([window[(__bridge NSString *)kCGWindowNumber] unsignedIntValue] == wid &&
            (!owner || [window[(__bridge NSString *)kCGWindowOwnerPID] intValue] == owner)) {
            return MBRect(window);
        }
    }
    return CGRectNull;
}

static BOOL MBWaitForFrameChange(CGWindowID wid, CGRect initial, double timeoutSec) {
    CFAbsoluteTime deadline = CFAbsoluteTimeGetCurrent() + timeoutSec;
    do {
        CGRect frame = MBWindowFrame(wid, 0);
        if (!CGRectIsNull(frame) && !CGRectEqualToRect(frame, initial)) return YES;
        [NSThread sleepForTimeInterval:0.004];
    } while (CFAbsoluteTimeGetCurrent() < deadline);
    return NO;
}

static CGEventRef MBMoveEvent(CGEventSourceRef source, CGEventType type, CGPoint point, CGWindowID window, pid_t pid) CF_RETURNS_RETAINED {
    CGEventRef event = CGEventCreateMouseEvent(source, type, point, kCGMouseButtonLeft);
    if (!event) return NULL;
    CGEventSetFlags(event, type == kCGEventLeftMouseDown ? kCGEventFlagMaskCommand : 0);
    CGEventSetIntegerValueField(event, kCGEventTargetUnixProcessID, pid);
    CGEventSetIntegerValueField(event, kCGMouseEventWindowUnderMousePointer, window);
    CGEventSetIntegerValueField(event, kCGMouseEventWindowUnderMousePointerThatCanHandleThisEvent, window);
    CGEventSetIntegerValueField(event, (CGEventField)0x33, window);
    return event;
}

char *rockshin_mb_ws_scan(void) {
    @autoreleasepool {
        NSArray *windows = MBRegisteredWindows();
        return windows ? MBWindowServerSnapshotJSON(windows) : NULL;
    }
}

char *MBWindowServerSnapshotJSON(NSArray<NSDictionary *> *windows) {
    @autoreleasepool {
        NSDictionary *snap = MBMain(^id {
            MBUIHost *host = [MBUIHost shared];
            NSArray<NSScreen *> *screens = NSScreen.screens;
            NSMutableArray *screenList = [NSMutableArray arrayWithCapacity:screens.count];
            NSInteger dividerScreenIndex = -1;
            NSScreen *dividerScreen = host.divider.button.window.screen;
            for (NSUInteger i = 0; i < screens.count; i++) {
                NSRect f = screens[i].frame;
                [screenList addObject:@{@"x": @(f.origin.x), @"y": @(f.origin.y), @"width": @(f.size.width), @"height": @(f.size.height)}];
                if (dividerScreen && screens[i] == dividerScreen) dividerScreenIndex = (NSInteger)i;
            }
            CGFloat primaryMaxY = screens.count ? NSMaxY(screens.firstObject.frame) : 0;

            NSMutableArray *winList = [NSMutableArray arrayWithCapacity:windows.count];
            for (NSDictionary *w in windows) {
                CGRect r = MBRect(w);
                pid_t pid = [w[(__bridge NSString *)kCGWindowOwnerPID] intValue];
                NSRunningApplication *app = [NSRunningApplication runningApplicationWithProcessIdentifier:pid];
                NSString *rawName = w[(__bridge NSString *)kCGWindowName];
                NSString *owner = w[(__bridge NSString *)kCGWindowOwnerName] ?: app.localizedName ?: @"";
                NSString *bundle = app.bundleIdentifier ?: @"";
                [winList addObject:@{
                    @"id": w[(__bridge NSString *)kCGWindowNumber] ?: @0,
                    @"pid": @(pid),
                    @"layer": w[(__bridge NSString *)kCGWindowLayer] ?: @0,
                    @"onScreen": MBJSONBool([w[(__bridge NSString *)kCGWindowIsOnscreen] boolValue]),
                    @"hasRawName": MBJSONBool(rawName != nil),
                    @"rawName": rawName ?: @"",
                    @"ownerName": owner,
                    @"bundleID": bundle,
                    @"bounds": @{@"x": @(r.origin.x), @"y": @(r.origin.y), @"width": @(r.size.width), @"height": @(r.size.height)},
                }];
            }

            return @{
                @"windows": winList,
                @"screens": screenList,
                @"primaryScreenMaxY": @(primaryMaxY),
                @"dividerWindowID": @(host.divider.button.window.windowNumber),
                @"alwaysWindowID": @(host.always.button.window.windowNumber),
                @"toggleWindowID": @(host.control.button.window.windowNumber),
                @"dividerScreenIndex": @(dividerScreenIndex),
                @"ownPID": @(getpid()),
                @"hasControl": MBJSONBool(host.control != nil),
                @"hasAlways": MBJSONBool(host.always != nil),
                @"isMacOS26": MBJSONBool(MBIsMacOS26()),
                @"statusWindowLevel": @(NSStatusWindowLevel),
            };
        });
        return MBJSONCString(snap);
    }
}

char *rockshin_mb_ws_ax_extras(void) {
    @autoreleasepool {
        if (!AXIsProcessTrusted()) return MBJSONCString(@[]);
        NSArray<NSRunningApplication *> *apps = NSWorkspace.sharedWorkspace.runningApplications;
        NSMutableArray<NSDictionary *> *found = [NSMutableArray new];
        NSLock *lock = [NSLock new];
        dispatch_apply(apps.count, dispatch_get_global_queue(QOS_CLASS_USER_INITIATED, 0), ^(size_t idx) {
            @autoreleasepool {
                NSRunningApplication *app = apps[idx];
                NSString *bundle = app.bundleIdentifier ?: @"";
                if ([bundle isEqualToString:@"com.apple.controlcenter"] || [bundle isEqualToString:@"com.apple.systemuiserver"]) return;
                pid_t pid = app.processIdentifier;
                if (pid <= 0) return;
                AXUIElementRef appEl = AXUIElementCreateApplication(pid);
                if (!appEl) return;
                AXUIElementSetMessagingTimeout(appEl, 0.1);
                id bar = MBAXCopyAttribute(appEl, CFSTR("AXExtrasMenuBar"));
                CFRelease(appEl);
                if (!bar) return;
                NSArray *children = MBAXCopyAttribute((__bridge AXUIElementRef)bar, kAXChildrenAttribute);
                if (![children isKindOfClass:NSArray.class] || !children.count) return;
                NSString *owner = app.localizedName ?: bundle;
                NSMutableArray *local = [NSMutableArray new];
                for (id childObj in children) {
                    AXUIElementRef child = (__bridge AXUIElementRef)childObj;
                    CGRect frame = MBAXFrame(child);
                    if (CGRectIsNull(frame) || frame.size.width <= 0) continue;
                    NSString *title = MBAXString(child, kAXTitleAttribute) ?: MBAXString(child, kAXDescriptionAttribute) ?: @"";
                    [local addObject:@{@"x": @(frame.origin.x), @"y": @(frame.origin.y), @"pid": @(pid), @"owner": owner, @"title": title}];
                }
                if (local.count) {
                    [lock lock];
                    [found addObjectsFromArray:local];
                    [lock unlock];
                }
            }
        });
        return MBJSONCString(found);
    }
}

int rockshin_mb_ws_window_frame(unsigned int wid, int ownerPID, double *x, double *y, double *w, double *h) {
    @autoreleasepool {
        CGRect f = MBWindowFrame((CGWindowID)wid, (pid_t)ownerPID);
        if (CGRectIsNull(f)) return 0;
        *x = f.origin.x; *y = f.origin.y; *w = f.size.width; *h = f.size.height;
        return 1;
    }
}

int rockshin_mb_ws_wait_frame_change(unsigned int wid, double x, double y, double w, double h, double timeoutSec) {
    @autoreleasepool {
        return MBWaitForFrameChange((CGWindowID)wid, CGRectMake(x, y, w, h), timeoutSec) ? 1 : 0;
    }
}

int rockshin_mb_ws_deliver_move(unsigned int wid, int pid, double origX, double origY, double origW, double origH, unsigned int destWID, double targetX, double targetY, double timeoutSec, uint64_t lifecycleGen) {
    @autoreleasepool {
        if (!MBInputAllowed(lifecycleGen)) return 0;
        CGRect original = CGRectMake(origX, origY, origW, origH);
        CGPoint target = CGPointMake(targetX, targetY);
        CGEventSourceRef source = CGEventSourceCreate(kCGEventSourceStateHIDSystemState);
        CGEventRef cursor = CGEventCreate(NULL);
        CGPoint previous = cursor ? CGEventGetLocation(cursor) : CGPointZero;
        if (cursor) CFRelease(cursor);
        if (source) {
            CGEventSourceSetLocalEventsSuppressionInterval(source, 0);
            CGEventSourceSetLocalEventsFilterDuringSuppressionState(source, kCGEventFilterMaskPermitAllEvents, kCGEventSuppressionStateRemoteMouseDrag);
            CGEventSourceSetLocalEventsFilterDuringSuppressionState(source, kCGEventFilterMaskPermitAllEvents, kCGEventSuppressionStateSuppressionInterval);
        }
        CGEventRef down = MBMoveEvent(source, kCGEventLeftMouseDown, CGPointMake(20000, 20000), (CGWindowID)wid, (pid_t)pid);
        CGEventRef up = MBMoveEvent(source, kCGEventLeftMouseUp, target, (CGWindowID)destWID, (pid_t)pid);
        // R8-P2-07: Pre-allocate compensating MouseUp BEFORE posting MouseDown so mid-gesture
        // compensation never fails on a post-Down allocation.
        CGEventRef compRelease = MBMoveEvent(source, kCGEventLeftMouseUp, CGPointMake(CGRectGetMidX(original), CGRectGetMidY(original)), (CGWindowID)wid, (pid_t)pid);
        BOOL sessionDown = NO, pidDown = NO, sessionUp = NO, pidUp = NO, stoppedMidGesture = NO;
        if (down && up && compRelease && MBBeginInputOp(lifecycleGen)) {
            @try {
                MBEventDeliveryOutcome downOut = MBDeliverMenuBarEvent(down, (pid_t)pid, lifecycleGen);
                sessionDown = downOut.sessionPosted;
                pidDown = downOut.pidPosted;
                BOOL downComplete = sessionDown && pidDown;
                if (downComplete && !MBTestInputSinkActive() && MBInputAllowed(lifecycleGen)) {
                    MBWaitForFrameChange((CGWindowID)wid, original, timeoutSec);
                }
                if ((sessionDown || pidDown) && !MBInputAllowed(lifecycleGen)) {
                    // R6-P1-01 & R7-P1-01: Lifecycle stopped after Stage 1 or Stage 2 MouseDown. Never deliver
                    // MouseUp to target; compensate only whichever stage(s) actually received MouseDown.
                    stoppedMidGesture = YES;
                } else if (downComplete) {
                    CGRect dragging = MBTestInputSinkActive() ? original : MBWindowFrame((CGWindowID)wid, (pid_t)pid);
                    MBEventDeliveryOutcome upOut = MBDeliverMenuBarEvent(up, (pid_t)pid, lifecycleGen);
                    sessionUp = upOut.sessionPosted;
                    pidUp = upOut.pidPosted;
                    if ((!sessionUp || !pidUp) && !MBInputAllowed(lifecycleGen)) {
                        stoppedMidGesture = YES;
                    }
                    // Frame-change wait is purely a visual settlement hint; it MUST NEVER trigger duplicate MouseUp!
                    if (sessionUp && pidUp && MBInputAllowed(lifecycleGen)) {
                        if (MBTestInputSinkActive()) {
                            (void)MBTestFrameChangeResult();
                        } else {
                            (void)MBWaitForFrameChange((CGWindowID)wid, dragging, timeoutSec);
                        }
                    }
                }
                // R7-P1-01 & R8-P2-07: Emit pre-allocated compensating MouseUp ONLY for stages whose MouseDown was posted without a paired MouseUp.
                BOOL needPidRelease = pidDown && !pidUp;
                BOOL needSessionRelease = sessionDown && !sessionUp;
                if (needPidRelease) {
                    MBPostCompensatingPidRelease((pid_t)pid, compRelease);
                }
                if (needSessionRelease) {
                    MBPostCompensatingSessionRelease(compRelease);
                }
            } @finally {
                if ((sessionDown || pidDown) && !stoppedMidGesture) {
                    MBWarpCursorIfAllowed(lifecycleGen, previous);
                }
                MBEndInputOp();
            }
        }
        if (down) CFRelease(down);
        if (up) CFRelease(up);
        if (compRelease) CFRelease(compRelease);
        if (source) CFRelease(source);
        return (sessionUp && pidUp && !stoppedMidGesture && MBInputAllowed(lifecycleGen)) ? 1 : 0;
    }
}

int rockshin_mb_ws_click_point(double x, double y, uint64_t lifecycleGen) {
    @autoreleasepool {
        if (!MBBeginInputOp(lifecycleGen)) return 0;
        CGEventSourceRef source = CGEventSourceCreate(kCGEventSourceStateHIDSystemState);
        CGPoint point = CGPointMake(x, y);
        CGEventRef cursor = CGEventCreate(NULL);
        CGEventRef down = CGEventCreateMouseEvent(source, kCGEventLeftMouseDown, point, kCGMouseButtonLeft);
        CGEventRef up = CGEventCreateMouseEvent(source, kCGEventLeftMouseUp, point, kCGMouseButtonLeft);
        if (!cursor || !down || !up || !MBInputAllowed(lifecycleGen)) {
            if (cursor) CFRelease(cursor);
            if (down) CFRelease(down);
            if (up) CFRelease(up);
            if (source) CFRelease(source);
            MBEndInputOp();
            return 0;
        }
        CGPoint previous = CGEventGetLocation(cursor);
        CFRelease(cursor);
        CGEventSetIntegerValueField(down, kCGMouseEventClickState, 1);
        CGEventSetIntegerValueField(up, kCGMouseEventClickState, 1);
        BOOL ok = NO;
        if (MBPostHIDEventIfAllowed(lifecycleGen, down)) {
            if (!MBTestInputSinkActive()) {
                [NSThread sleepForTimeInterval:0.08];
            }
            if (MBPostHIDEventIfAllowed(lifecycleGen, up)) {
                if (!MBTestInputSinkActive()) {
                    [NSThread sleepForTimeInterval:0.08];
                }
                MBWarpCursorIfAllowed(lifecycleGen, previous);
                ok = MBInputAllowed(lifecycleGen);
            } else {
                // R6-P1-01: Lifecycle stopped after MouseDown; emit only compensating MouseUp and do not warp cursor.
                MBPostCompensatingHIDRelease(up);
                ok = NO;
            }
        }
        CFRelease(down);
        CFRelease(up);
        if (source) CFRelease(source);
        MBEndInputOp();
        return ok ? 1 : 0;
    }
}

int rockshin_mb_ws_point_visible(double x, double y) {
    @autoreleasepool {
        NSNumber *ok = MBMain(^id {
            if (!NSScreen.screens.count) return @NO;
            CGFloat top = NSMaxY(NSScreen.screens.firstObject.frame);
            NSPoint center = NSMakePoint(x, top - y);
            for (NSScreen *screen in NSScreen.screens) {
                if (NSPointInRect(center, screen.frame)) return @YES;
            }
            return @NO;
        });
        return ok.boolValue ? 1 : 0;
    }
}

void rockshin_mb_ws_set_lengths(int expanded, int showingAll, uint64_t lifecycleGen, uint64_t uiGen) {
    @autoreleasepool {
        MBMain(^id {
            [[MBUIHost shared] setDividerExpanded:expanded != 0 showingAll:showingAll != 0 lifecycleGen:lifecycleGen uiGen:uiGen];
            return nil;
        });
    }
}

unsigned int rockshin_mb_ws_divider_wid(void) {
    @autoreleasepool {
        NSNumber *wid = MBMain(^id {
            return @([MBUIHost shared].divider.button.window.windowNumber);
        });
        return wid.unsignedIntValue;
    }
}

char *rockshin_mb_ws_capture(unsigned int wid, int pid, uint64_t lifecycleGen, int *unsupported) {
    @autoreleasepool {
        *unsupported = 0;
        if (!MBCaptureAllowed(lifecycleGen)) return NULL;
        MBTestCaptureFn testCaptureHook = MBGetTestCaptureHook();
        typedef CGImageRef (*CaptureWindows)(CGRect, CFArrayRef, CGWindowImageOption);
        CaptureWindows capture = testCaptureHook ? NULL : (CaptureWindows)dlsym(RTLD_DEFAULT, "CGWindowListCreateImageFromArray");
        if (!testCaptureHook && !capture) {
            *unsupported = 1;
            return NULL;
        }
        // R8-P2-02: Atomic revocable/waitable admission barrier around native capture invocation.
        if (!MBBeginCaptureOp(lifecycleGen)) return NULL;
        CGImageRef image = NULL;
        if (testCaptureHook) {
            image = testCaptureHook(wid, CGRectNull);
        } else {
            const void *window = (void *)(uintptr_t)wid;
            CFArrayRef windows = CFArrayCreate(NULL, &window, 1, NULL);
            image = capture(CGRectNull, windows, kCGWindowImageBoundsIgnoreFraming | kCGWindowImageBestResolution);
            CFRelease(windows);
        }
        MBEndCaptureOp();
        if (!MBCaptureAllowed(lifecycleGen)) {
            if (image) CGImageRelease(image);
            return NULL;
        }
        NSImage *result = MBCapturedIcon(image);
        if (image) CGImageRelease(image);
        NSString *url = MBPNG(result);
        if (!url.length) return NULL;
        return strdup(url.UTF8String);
    }
}

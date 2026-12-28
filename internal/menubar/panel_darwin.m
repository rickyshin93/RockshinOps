#import "platform_darwin.h"
#import <Carbon/Carbon.h>
#import <objc/runtime.h>
#import <dlfcn.h>
#import <pthread.h>
#import <sys/time.h>

static const CGFloat MBOverflowIconSize = 20.0;
static NSString *const MBSections27Key = @"RockshinOps.MenuBar.Sections27";
static NSString *const MBOrder27Key = @"RockshinOps.MenuBar.Order27";

static pthread_mutex_t MBInputGateMutex = PTHREAD_MUTEX_INITIALIZER;
static pthread_cond_t MBInputGateCond = PTHREAD_COND_INITIALIZER;
static uint64_t MBInputGateLifecycle = 0;
static BOOL MBInputGateActive = NO;
static uint64_t MBInputGateRestoreToken = 0;
static BOOL MBCaptureStopped = NO;
static uint64_t MBCaptureLifecycleFloor = 0;
static int MBActiveInputOps = 0;
static int MBActiveCaptureOps = 0;
static _Thread_local int MBThreadActiveOps = 0;
static MBTestInputSinkFn MBTestInputSink = NULL;
static MBTestAXPressFn MBTestAXPressHook = NULL;
static MBTestCaptureFn MBTestCaptureHook = NULL;

static inline BOOL MBTokenAllowedLocked(uint64_t token) {
    if (token == 0) return NO;
    return (MBInputGateActive && MBInputGateLifecycle == token) ||
           (MBInputGateRestoreToken != 0 && MBInputGateRestoreToken == token);
}

static inline BOOL MBCaptureAllowedLocked(uint64_t lifecycleGen) {
    return !MBCaptureStopped && (lifecycleGen == 0 || lifecycleGen >= MBCaptureLifecycleFloor);
}

static void MBSetInputGate(uint64_t lifecycleGen, BOOL active) {
    pthread_mutex_lock(&MBInputGateMutex);
    MBInputGateLifecycle = lifecycleGen;
    MBInputGateActive = active;
    MBInputGateRestoreToken = 0;
    if (active) {
        MBCaptureStopped = NO;
    }
    if (lifecycleGen > MBCaptureLifecycleFloor) {
        MBCaptureLifecycleFloor = lifecycleGen;
    }
    pthread_mutex_unlock(&MBInputGateMutex);
}

void rockshin_mb_revoke_input(uint64_t lifecycleGen, uint64_t restoreToken, int terminal) {
    // R8-P1-02, P2-02 & R12-P2-B: Immediately revoke all normal synthetic input (and captures on
    // terminal Stop) without touching the AppKit main thread, while optionally authorizing ONLY a
    // dedicated one-shot restore token. Never let a stale lifecycle revoke a newer Start()'s gates!
    pthread_mutex_lock(&MBInputGateMutex);
    if (lifecycleGen < MBInputGateLifecycle) {
        pthread_mutex_unlock(&MBInputGateMutex);
        return;
    }
    MBInputGateLifecycle = lifecycleGen;
    MBInputGateActive = NO;
    MBInputGateRestoreToken = restoreToken;
    if (terminal != 0) {
        MBCaptureStopped = YES;
    }
    if (lifecycleGen > MBCaptureLifecycleFloor) {
        MBCaptureLifecycleFloor = lifecycleGen;
    }
    pthread_mutex_unlock(&MBInputGateMutex);
}

int rockshin_mb_drain_ops(int timeoutMs) {
    pthread_mutex_lock(&MBInputGateMutex);
    // R11-P2-1: Never treat an active operation on the calling thread as already drained.
    // Returning 0 immediately prevents self-deadlock AND prevents tearing down UI mid-operation!
    if (MBThreadActiveOps > 0) {
        pthread_mutex_unlock(&MBInputGateMutex);
        return 0;
    }
    if (MBActiveInputOps + MBActiveCaptureOps == 0) {
        pthread_mutex_unlock(&MBInputGateMutex);
        return 1;
    }
    if (timeoutMs == 0) {
        pthread_mutex_unlock(&MBInputGateMutex);
        return 0;
    }
    if (timeoutMs < 0) {
        while (MBActiveInputOps + MBActiveCaptureOps > 0) {
            pthread_cond_wait(&MBInputGateCond, &MBInputGateMutex);
        }
        pthread_mutex_unlock(&MBInputGateMutex);
        return 1;
    }
    struct timeval tv;
    gettimeofday(&tv, NULL);
    int64_t totalUS = (int64_t)tv.tv_sec * 1000000LL + (int64_t)tv.tv_usec + (int64_t)timeoutMs * 1000LL;
    struct timespec ts;
    ts.tv_sec = (time_t)(totalUS / 1000000LL);
    ts.tv_nsec = (long)((totalUS % 1000000LL) * 1000LL);
    while (MBActiveInputOps + MBActiveCaptureOps > 0) {
        if (pthread_cond_timedwait(&MBInputGateCond, &MBInputGateMutex, &ts) == ETIMEDOUT) {
            break;
        }
    }
    BOOL drained = (MBActiveInputOps + MBActiveCaptureOps == 0);
    pthread_mutex_unlock(&MBInputGateMutex);
    return drained ? 1 : 0;
}

void rockshin_mb_set_test_input_sink(MBTestInputSinkFn sink) {
    pthread_mutex_lock(&MBInputGateMutex);
    MBTestInputSink = sink;
    pthread_mutex_unlock(&MBInputGateMutex);
}

void rockshin_mb_set_test_ax_press_hook(MBTestAXPressFn hook) {
    pthread_mutex_lock(&MBInputGateMutex);
    MBTestAXPressHook = hook;
    pthread_mutex_unlock(&MBInputGateMutex);
}

void rockshin_mb_set_test_capture_hook(MBTestCaptureFn hook) {
    pthread_mutex_lock(&MBInputGateMutex);
    MBTestCaptureHook = hook;
    pthread_mutex_unlock(&MBInputGateMutex);
}

MBTestAXPressFn MBGetTestAXPressHook(void) {
    pthread_mutex_lock(&MBInputGateMutex);
    MBTestAXPressFn hook = MBTestAXPressHook;
    pthread_mutex_unlock(&MBInputGateMutex);
    return hook;
}

MBTestCaptureFn MBGetTestCaptureHook(void) {
    pthread_mutex_lock(&MBInputGateMutex);
    MBTestCaptureFn hook = MBTestCaptureHook;
    pthread_mutex_unlock(&MBInputGateMutex);
    return hook;
}

void rockshin_mb_test_set_input_gate(uint64_t lifecycleGen, int active) {
    MBSetInputGate(lifecycleGen, active != 0);
}

BOOL MBTestInputSinkActive(void) {
    pthread_mutex_lock(&MBInputGateMutex);
    BOOL active = MBTestInputSink != NULL;
    pthread_mutex_unlock(&MBInputGateMutex);
    return active;
}

BOOL MBInputAllowed(uint64_t lifecycleGen) {
    if (lifecycleGen == 0) return NO;
    pthread_mutex_lock(&MBInputGateMutex);
    BOOL ok = MBTokenAllowedLocked(lifecycleGen);
    pthread_mutex_unlock(&MBInputGateMutex);
    return ok;
}

BOOL MBCaptureAllowed(uint64_t lifecycleGen) {
    pthread_mutex_lock(&MBInputGateMutex);
    BOOL ok = MBCaptureAllowedLocked(lifecycleGen);
    pthread_mutex_unlock(&MBInputGateMutex);
    return ok;
}

BOOL MBBeginInputOp(uint64_t lifecycleGen) {
    if (lifecycleGen == 0) return NO;
    pthread_mutex_lock(&MBInputGateMutex);
    BOOL ok = MBTokenAllowedLocked(lifecycleGen);
    if (ok) {
        MBActiveInputOps++;
        MBThreadActiveOps++;
    }
    pthread_mutex_unlock(&MBInputGateMutex);
    return ok;
}

void MBEndInputOp(void) {
    pthread_mutex_lock(&MBInputGateMutex);
    if (MBActiveInputOps > 0) {
        MBActiveInputOps--;
    }
    if (MBThreadActiveOps > 0) {
        MBThreadActiveOps--;
    }
    pthread_cond_broadcast(&MBInputGateCond);
    pthread_mutex_unlock(&MBInputGateMutex);
}

BOOL MBBeginCaptureOp(uint64_t lifecycleGen) {
    pthread_mutex_lock(&MBInputGateMutex);
    BOOL ok = MBCaptureAllowedLocked(lifecycleGen);
    if (ok) {
        MBActiveCaptureOps++;
        MBThreadActiveOps++;
    }
    pthread_mutex_unlock(&MBInputGateMutex);
    return ok;
}

void MBEndCaptureOp(void) {
    pthread_mutex_lock(&MBInputGateMutex);
    if (MBActiveCaptureOps > 0) {
        MBActiveCaptureOps--;
    }
    if (MBThreadActiveOps > 0) {
        MBThreadActiveOps--;
    }
    pthread_cond_broadcast(&MBInputGateCond);
    pthread_mutex_unlock(&MBInputGateMutex);
}

BOOL MBPostHIDEventIfAllowed(uint64_t lifecycleGen, CGEventRef event) {
    if (lifecycleGen == 0 || !event) return NO;
    pthread_mutex_lock(&MBInputGateMutex);
    BOOL ok = MBTokenAllowedLocked(lifecycleGen);
    MBTestInputSinkFn sink = MBTestInputSink;
    if (ok && !sink) {
        CGEventPost(kCGHIDEventTap, event);
    }
    pthread_mutex_unlock(&MBInputGateMutex);
    if (ok && sink) {
        sink("hid", CGEventGetType(event), CGEventGetLocation(event), 0, NO);
    }
    return ok;
}

BOOL MBPostSessionEventIfAllowed(uint64_t lifecycleGen, CGEventRef event) {
    if (lifecycleGen == 0 || !event) return NO;
    pthread_mutex_lock(&MBInputGateMutex);
    BOOL ok = MBTokenAllowedLocked(lifecycleGen);
    MBTestInputSinkFn sink = MBTestInputSink;
    if (ok && !sink) {
        CGEventPost(kCGSessionEventTap, event);
    }
    pthread_mutex_unlock(&MBInputGateMutex);
    if (ok && sink) {
        sink("session", CGEventGetType(event), CGEventGetLocation(event), 0, NO);
    }
    return ok;
}

BOOL MBPostPidEventIfAllowed(uint64_t lifecycleGen, pid_t pid, CGEventRef event) {
    if (lifecycleGen == 0 || !event) return NO;
    pthread_mutex_lock(&MBInputGateMutex);
    BOOL ok = MBTokenAllowedLocked(lifecycleGen);
    MBTestInputSinkFn sink = MBTestInputSink;
    if (ok && !sink) {
        CGEventPostToPid(pid, event);
    }
    pthread_mutex_unlock(&MBInputGateMutex);
    if (ok && sink) {
        sink("pid", CGEventGetType(event), CGEventGetLocation(event), pid, NO);
    }
    return ok;
}

void MBPostCompensatingHIDRelease(CGEventRef event) {
    if (!event) return;
    pthread_mutex_lock(&MBInputGateMutex);
    MBTestInputSinkFn sink = MBTestInputSink;
    if (!sink) {
        CGEventPost(kCGHIDEventTap, event);
    }
    pthread_mutex_unlock(&MBInputGateMutex);
    if (sink) {
        sink("hid", CGEventGetType(event), CGEventGetLocation(event), 0, YES);
    }
}

void MBPostCompensatingPidRelease(pid_t pid, CGEventRef event) {
    if (!event) return;
    pthread_mutex_lock(&MBInputGateMutex);
    MBTestInputSinkFn sink = MBTestInputSink;
    if (!sink) {
        CGEventPostToPid(pid, event);
    }
    pthread_mutex_unlock(&MBInputGateMutex);
    if (sink) {
        sink("pid", CGEventGetType(event), CGEventGetLocation(event), pid, YES);
    }
}

void MBPostCompensatingSessionRelease(CGEventRef event) {
    if (!event) return;
    pthread_mutex_lock(&MBInputGateMutex);
    MBTestInputSinkFn sink = MBTestInputSink;
    if (!sink) {
        CGEventPost(kCGSessionEventTap, event);
    }
    pthread_mutex_unlock(&MBInputGateMutex);
    if (sink) {
        sink("session", CGEventGetType(event), CGEventGetLocation(event), 0, YES);
    }
}

BOOL MBWarpCursorIfAllowed(uint64_t lifecycleGen, CGPoint point) {
    if (lifecycleGen == 0) return NO;
    pthread_mutex_lock(&MBInputGateMutex);
    BOOL ok = MBTokenAllowedLocked(lifecycleGen);
    MBTestInputSinkFn sink = MBTestInputSink;
    if (ok && !sink) {
        CGWarpMouseCursorPosition(point);
    }
    pthread_mutex_unlock(&MBInputGateMutex);
    if (ok && sink) {
        sink("warp", kCGEventNull, point, 0, NO);
    }
    return ok;
}

void MBRestoreCursorIfAllowed(uint64_t lifecycleGen, CGPoint previous, CGPoint target) {
    if (!MBInputAllowed(lifecycleGen)) return;
    if (MBTestInputSinkActive()) {
        MBWarpCursorIfAllowed(lifecycleGen, previous);
        return;
    }
    CGEventRef current = CGEventCreate(NULL);
    if (!current) return;
    CGPoint location = CGEventGetLocation(current);
    CFRelease(current);
    if (hypot(location.x - target.x, location.y - target.y) <= 6) {
        MBWarpCursorIfAllowed(lifecycleGen, previous);
    }
}

int rockshin_mb_uses_agent(void) {
    return MBUsesMenuBarAgent() ? 1 : 0;
}

NSInteger MBOSMajorVersion(void) {
    return NSProcessInfo.processInfo.operatingSystemVersion.majorVersion;
}

BOOL MBUsesMenuBarAgent(void) {
    return MBOSMajorVersion() >= 27;
}

BOOL MBIsMacOS26(void) {
    return MBOSMajorVersion() == 26;
}

id MBMain(id (^work)(void)) {
    if (NSThread.isMainThread) return work();
    __block id result = nil;
    dispatch_sync(dispatch_get_main_queue(), ^{ @autoreleasepool { result = work(); } });
    return result;
}

NSString *MBText(NSDictionary *strings, NSString *key) {
    NSString *value = strings[key];
    return value.length ? value : key;
}

char *MBJSONCString(id obj) {
    if (!obj) return NULL;
    NSData *data = [NSJSONSerialization dataWithJSONObject:obj options:0 error:nil];
    if (!data) return NULL;
    NSString *str = [[NSString alloc] initWithData:data encoding:NSUTF8StringEncoding];
    return str ? strdup(str.UTF8String) : NULL;
}

id MBParseJSONCString(const char *raw) {
    if (!raw || !*raw) return nil;
    NSData *data = [NSData dataWithBytes:raw length:strlen(raw)];
    return [NSJSONSerialization JSONObjectWithData:data options:0 error:nil];
}

CGRect MBRect(NSDictionary *window) {
    CGRect r = CGRectZero;
    CGRectMakeWithDictionaryRepresentation((__bridge CFDictionaryRef)window[(__bridge NSString *)kCGWindowBounds], &r);
    return r;
}

NSArray *MBWindows(void) {
    return CFBridgingRelease(CGWindowListCopyWindowInfo(kCGWindowListOptionAll, kCGNullWindowID)) ?: @[];
}

NSArray *MBOnscreenWindows(void) {
    return CFBridgingRelease(CGWindowListCopyWindowInfo(kCGWindowListOptionOnScreenOnly, kCGNullWindowID)) ?: @[];
}

BOOL MBIceRunning(void) {
    for (NSRunningApplication *app in NSWorkspace.sharedWorkspace.runningApplications) {
        if ([app.bundleIdentifier isEqual:@"com.jordanbaird.Ice"]) return YES;
    }
    return NO;
}

void MBRestoreCursor(CGPoint previous, CGPoint target) {
    CGEventRef current = CGEventCreate(NULL);
    if (!current) return;
    CGPoint location = CGEventGetLocation(current);
    CFRelease(current);
    if (hypot(location.x - target.x, location.y - target.y) <= 6) {
        CGWarpMouseCursorPosition(previous);
    }
}

id MBAXCopyAttribute(AXUIElementRef el, CFStringRef attr) {
    if (!el) return nil;
    CFTypeRef val = NULL;
    if (AXUIElementCopyAttributeValue(el, attr, &val) != kAXErrorSuccess || !val) return nil;
    return CFBridgingRelease(val);
}

NSString *MBAXString(AXUIElementRef el, CFStringRef attr) {
    id v = MBAXCopyAttribute(el, attr);
    return [v isKindOfClass:NSString.class] ? v : nil;
}

CGRect MBAXFrame(AXUIElementRef el) {
    id pv = MBAXCopyAttribute(el, kAXPositionAttribute);
    id sv = MBAXCopyAttribute(el, kAXSizeAttribute);
    if (!pv || !sv) return CGRectNull;
    CGPoint p = CGPointZero;
    CGSize s = CGSizeZero;
    if (!AXValueGetValue((__bridge AXValueRef)pv, kAXValueTypeCGPoint, &p) ||
        !AXValueGetValue((__bridge AXValueRef)sv, kAXValueTypeCGSize, &s)) return CGRectNull;
    return CGRectMake(p.x, p.y, s.width, s.height);
}

CGRect MBAgentBarAtPoint(CGPoint point) {
    for (NSDictionary *w in MBOnscreenWindows()) {
        if ([w[(__bridge NSString *)kCGWindowLayer] integerValue] != 24) continue;
        NSString *owner = w[(__bridge NSString *)kCGWindowOwnerName] ?: @"";
        NSString *name = w[(__bridge NSString *)kCGWindowName] ?: @"";
        if (![owner isEqual:@"MenuBarAgent"] && ![name isEqual:@"Menubar"]) continue;
        CGRect bounds = MBRect(w);
        if (CGRectContainsPoint(bounds, point)) return bounds;
    }
    return CGRectNull;
}

NSBitmapImageRep *MBTrimCapture(NSBitmapImageRep *rep) {
    NSInteger w = rep.pixelsWide, h = rep.pixelsHigh;
    if (w < 4 || h < 4) return rep;
    NSInteger left = w, right = -1, top = h, bottom = -1;
    for (NSInteger y = 0; y < h; y++) {
        for (NSInteger x = 0; x < w; x++) {
            NSUInteger px[4] = {0};
            [rep getPixel:px atX:x y:y];
            if (px[3] > 12) {
                if (x < left) left = x;
                if (x > right) right = x;
                if (y < top) top = y;
                if (y > bottom) bottom = y;
            }
        }
    }
    if (right < left || bottom < top) return nil;
    NSInteger pad = MAX(2, MIN(w, h) / 14);
    left = MAX(0, left - pad);
    right = MIN(w - 1, right + pad);
    top = MAX(0, top - pad);
    bottom = MIN(h - 1, bottom + pad);
    CGImageRef cropped = CGImageCreateWithImageInRect(rep.CGImage, CGRectMake(left, top, right - left + 1, bottom - top + 1));
    if (!cropped) return rep;
    NSBitmapImageRep *out = [[NSBitmapImageRep alloc] initWithCGImage:cropped];
    CGImageRelease(cropped);
    if (rep.size.width > 0 && rep.size.height > 0) {
        out.size = NSMakeSize(out.pixelsWide * rep.size.width / w, out.pixelsHigh * rep.size.height / h);
    }
    return out;
}

NSImage *MBCapturedIcon(CGImageRef image) {
    if (!image) return nil;
    NSBitmapImageRep *rep = [[NSBitmapImageRep alloc] initWithCGImage:image];
    CGFloat scale = MAX(1.0, NSScreen.mainScreen.backingScaleFactor ?: 2.0);
    rep.size = NSMakeSize(rep.pixelsWide / scale, rep.pixelsHigh / scale);
    rep = MBTrimCapture(rep);
    if (!rep) return nil;
    NSImage *result = [[NSImage alloc] initWithSize:rep.size];
    [result addRepresentation:rep];
    return result;
}

NSString *MBPNG(NSImage *image) {
    if (!image) return @"";
    NSBitmapImageRep *rep = nil;
    NSArray<NSImageRep *> *reps = image.representations;
    if (reps.count == 1 && [reps[0] isKindOfClass:NSBitmapImageRep.class]) {
        rep = (NSBitmapImageRep *)reps[0];
    }
    if (!rep) {
        NSData *tiff = image.TIFFRepresentation;
        rep = tiff ? [NSBitmapImageRep imageRepWithData:tiff] : nil;
    }
    NSData *png = [rep representationUsingType:NSBitmapImageFileTypePNG properties:@{}];
    return png.length ? [@"data:image/png;base64," stringByAppendingString:[png base64EncodedStringWithOptions:0]] : @"";
}

NSImage *MBControlImage(void) {
    NSImage *image = [NSImage imageWithSystemSymbolName:@"chevron.left.2" accessibilityDescription:@"Menu Bar"];
    if (!image) return nil;
    image = [image imageWithSymbolConfiguration:[NSImageSymbolConfiguration configurationWithPointSize:12 weight:NSFontWeightMedium]] ?: image;
    image.template = YES;
    return image;
}

// NSStatusBar tints template images when drawing. PNG export has no template flag.
NSString *MBPreviewPNG(NSImage *image, NSSize size, BOOL dark) {
    if (!image.isTemplate) return MBPNG(image);
    if (size.width <= 0 || size.height <= 0) return @"";
    NSBitmapImageRep *rep = [[NSBitmapImageRep alloc] initWithBitmapDataPlanes:NULL pixelsWide:ceil(size.width * 2) pixelsHigh:ceil(size.height * 2) bitsPerSample:8 samplesPerPixel:4 hasAlpha:YES isPlanar:NO colorSpaceName:NSDeviceRGBColorSpace bytesPerRow:0 bitsPerPixel:0];
    if (!rep) return @"";
    rep.size = size;
    [NSGraphicsContext saveGraphicsState];
    [NSGraphicsContext setCurrentContext:[NSGraphicsContext graphicsContextWithBitmapImageRep:rep]];
    NSSize s = image.size;
    [image drawInRect:NSMakeRect((size.width - s.width) / 2, (size.height - s.height) / 2, s.width, s.height) fromRect:NSZeroRect operation:NSCompositingOperationSourceOver fraction:1 respectFlipped:YES hints:nil];
    [[NSColor colorWithWhite:dark ? 1 : 0.08 alpha:1] setFill];
    NSRectFillUsingOperation(NSMakeRect(0, 0, size.width, size.height), NSCompositingOperationSourceIn);
    [NSGraphicsContext restoreGraphicsState];
    NSImage *preview = [[NSImage alloc] initWithSize:size];
    [preview addRepresentation:rep];
    return MBPNG(preview);
}

NSString *MBControlPNG(BOOL dark) {
    static NSString *lightIcon, *darkIcon;
    static dispatch_once_t once;
    dispatch_once(&once, ^{
        NSImage *symbol = MBControlImage();
        lightIcon = MBPreviewPNG(symbol, NSMakeSize(22, 22), NO);
        darkIcon = MBPreviewPNG(symbol, NSMakeSize(22, 22), YES);
    });
    return dark ? darkIcon : lightIcon;
}

NSArray<NSStatusItem *> *MBOwnItems(void) {
    NSMutableArray<NSStatusItem *> *found = [NSMutableArray new];
    for (NSWindow *window in NSApp.windows) {
        if (window.level != NSStatusWindowLevel) continue;
        NSStatusItem *item = nil;
        @try { item = [window valueForKey:@"statusItem"]; } @catch (NSException *ignored) {}
        if (![item isKindOfClass:NSStatusItem.class]) continue;
        NSString *name = item.autosaveName ?: @"";
        if ([name hasPrefix:@"RockshinOps.MenuBar."]) continue;
        if (!name.length) {
            if (!item.button.image && !item.button.title.length && !item.button.toolTip.length) continue;
            NSString *tip = item.button.toolTip ?: @"";
            if ([tip containsString:@"Battery"] || [tip containsString:@"电池"] || [tip containsString:@"充电"]) {
                item.autosaveName = @"RockshinOps.Battery";
            } else {
                item.autosaveName = @"RockshinOps.Metrics";
            }
            name = item.autosaveName;
        }
        if (name.length && ![found containsObject:item]) [found addObject:item];
    }
    return found;
}

static BOOL MBDuplicateCopyConflict(void) {
    NSString *ownBundle = NSBundle.mainBundle.bundleIdentifier ?: @"";
    if (!ownBundle.length) return NO;
    NSString *ownPath = NSBundle.mainBundle.bundleURL.URLByStandardizingPath.path ?: @"";
    NSString *preferredPath = [NSWorkspace.sharedWorkspace URLForApplicationWithBundleIdentifier:ownBundle].URLByStandardizingPath.path ?: @"";
    return ownPath.length && preferredPath.length && ![ownPath isEqualToString:preferredPath];
}

static void MBSaveStatusItemPosition(NSStatusItem *item) {
    if (!item) return;
    NSString *name = item.autosaveName;
    if (!name.length) return;
    NSString *key = [@"NSStatusItem Preferred Position " stringByAppendingString:name];
    id position = [NSUserDefaults.standardUserDefaults objectForKey:key];
    if (position) {
        [NSUserDefaults.standardUserDefaults setObject:position forKey:[@"RockshinOps.SavedPosition." stringByAppendingString:name]];
    }
}

static NSStatusItem *MBCreateStatusItem(NSString *name, CGFloat length, NSNumber *initialPosition) {
    NSUserDefaults *defaults = NSUserDefaults.standardUserDefaults;
    NSString *key = [@"NSStatusItem Preferred Position " stringByAppendingString:name];
    NSString *savedKey = [@"RockshinOps.SavedPosition." stringByAppendingString:name];
    id saved = [defaults objectForKey:savedKey];
    if (saved) {
        [defaults setObject:saved forKey:key];
    } else if (initialPosition && ![defaults objectForKey:key]) {
        [defaults setObject:initialPosition forKey:key];
    }
    NSStatusItem *item = [NSStatusBar.systemStatusBar statusItemWithLength:length];
    item.autosaveName = name;
    if (saved) {
        [defaults removeObjectForKey:savedKey];
    }
    return item;
}

static BOOL MBMenuTrackingActive(NSInteger ownPanelWindowNumber) {
    if (NSThread.isMainThread && [NSRunLoop.currentRunLoop.currentMode isEqual:NSEventTrackingRunLoopMode]) {
        return YES;
    }
    for (NSDictionary *w in MBOnscreenWindows()) {
        if ([w[(__bridge NSString *)kCGWindowNumber] integerValue] != ownPanelWindowNumber &&
            [w[(__bridge NSString *)kCGWindowLayer] integerValue] == NSPopUpMenuWindowLevel) {
            return YES;
        }
    }
    return NO;
}

// --- AppKit Panel, Item Button, and Appearance Overlay Views ---

@interface MBPanel : NSPanel
@property NSUInteger visibilityRevision;
@property BOOL dismissing;
@property(readonly) BOOL presented;
@property(copy) void (^onDismiss)(void);
- (void)present;
- (void)dismiss;
- (void)dismissSilently;
@end

@implementation MBPanel
- (BOOL)canBecomeKeyWindow { return YES; }
- (BOOL)presented { return self.visible && !self.dismissing; }
- (void)present {
    self.visibilityRevision++;
    self.dismissing = NO;
    if (!self.visible) self.alphaValue = 0;
    [self makeKeyAndOrderFront:nil];
    [NSAnimationContext runAnimationGroup:^(NSAnimationContext *context) {
        context.duration = NSWorkspace.sharedWorkspace.accessibilityDisplayShouldReduceMotion ? 0 : 0.12;
        self.animator.alphaValue = 1;
    } completionHandler:nil];
}
- (void)dismissWithNotify:(BOOL)notify {
    if (!self.presented) return;
    self.dismissing = YES;
    if (notify && self.onDismiss) self.onDismiss();
    NSUInteger revision = ++self.visibilityRevision;
    [NSAnimationContext runAnimationGroup:^(NSAnimationContext *context) {
        context.duration = NSWorkspace.sharedWorkspace.accessibilityDisplayShouldReduceMotion ? 0 : 0.1;
        self.animator.alphaValue = 0;
    } completionHandler:^{
        if (self.visibilityRevision == revision) {
            [self orderOut:nil];
            self.alphaValue = 1;
        }
    }];
}
- (void)dismiss { [self dismissWithNotify:YES]; }
- (void)dismissSilently { [self dismissWithNotify:NO]; }
- (void)cancelOperation:(id)sender { [self dismiss]; }
@end

@interface MBItemButton : NSButton
@property pid_t itemPID;
@property BOOL hovered;
@property BOOL searchRow;
@property BOOL selectedRow;
@property BOOL darkTheme;
@property NSString *itemTitle;
@property NSString *itemSubtitle;
@property NSString *sectionTag;
@property(copy) void (^onHover)(MBItemButton *button, BOOL entered);
@property NSTrackingArea *hoverArea;
@end

@implementation MBItemButton
- (void)updateTrackingAreas {
    [super updateTrackingAreas];
    if (!self.hoverArea) {
        self.hoverArea = [[NSTrackingArea alloc] initWithRect:NSZeroRect
                                                      options:NSTrackingMouseEnteredAndExited | NSTrackingActiveAlways | NSTrackingInVisibleRect
                                                        owner:self userInfo:nil];
        [self addTrackingArea:self.hoverArea];
    }
    if (self.hovered && self.window) {
        NSPoint pt = [self convertPoint:[self.window convertPointFromScreen:NSEvent.mouseLocation] fromView:nil];
        if (!NSPointInRect(pt, self.visibleRect)) {
            if (self.onHover) self.onHover(self, NO);
            else { self.hovered = NO; self.needsDisplay = YES; }
        }
    }
}
- (void)mouseEntered:(NSEvent *)event {
    if (self.onHover) self.onHover(self, YES);
    else { self.hovered = YES; self.needsDisplay = YES; }
}
- (void)mouseExited:(NSEvent *)event {
    if (self.onHover) self.onHover(self, NO);
    else { self.hovered = NO; self.needsDisplay = YES; }
}
- (void)drawRect:(NSRect)dirty {
    if (self.searchRow) {
        NSRect b = self.bounds;
        if (self.selectedRow) {
            [[NSColor.controlAccentColor colorWithAlphaComponent:self.darkTheme ? 0.34 : 0.15] setFill];
            [[NSBezierPath bezierPathWithRoundedRect:b xRadius:7 yRadius:7] fill];
        } else if (self.hovered) {
            [(self.darkTheme ? [NSColor colorWithWhite:1 alpha:0.09] : [NSColor colorWithWhite:0 alpha:0.05]) setFill];
            [[NSBezierPath bezierPathWithRoundedRect:b xRadius:7 yRadius:7] fill];
        }
        NSRect well = NSMakeRect(8, (b.size.height - 32) / 2, 48, 32);
        NSBezierPath *wellPath = [NSBezierPath bezierPathWithRoundedRect:well xRadius:6 yRadius:6];
        [(self.darkTheme ? [NSColor colorWithWhite:1 alpha:0.07] : [NSColor colorWithWhite:0 alpha:0.045]) setFill];
        [wellPath fill];
        if (self.image) {
            NSImage *img = self.image;
            BOOL isTemplate = img.isTemplate;
            if (isTemplate) {
                NSColor *tint = self.darkTheme ? [NSColor colorWithWhite:1 alpha:0.8] : [NSColor colorWithWhite:0.15 alpha:0.75];
                img = [img imageWithSymbolConfiguration:[NSImageSymbolConfiguration configurationWithHierarchicalColor:tint]] ?: img;
            }
            NSSize size = img.size;
            if (size.width > 0 && size.height > 0) {
                CGFloat maxW = isTemplate ? 22.0 : 46.0, maxH = isTemplate ? 20.0 : 24.0;
                CGFloat scale = MIN(1.0, MIN(maxW / size.width, maxH / size.height));
                NSSize drawn = NSMakeSize(size.width * scale, size.height * scale);
                [NSGraphicsContext saveGraphicsState];
                [wellPath addClip];
                [img drawInRect:NSMakeRect(NSMidX(well) - drawn.width / 2, NSMidY(well) - drawn.height / 2, drawn.width, drawn.height)
                       fromRect:NSZeroRect operation:NSCompositingOperationSourceOver fraction:1 respectFlipped:YES hints:nil];
                [NSGraphicsContext restoreGraphicsState];
            }
        }
        CGFloat rightEdge = b.size.width - 10;
        if (self.sectionTag.length) {
            NSDictionary *tagAttrs = @{
                NSFontAttributeName: [NSFont systemFontOfSize:11 weight:NSFontWeightMedium],
                NSForegroundColorAttributeName: self.darkTheme ? [NSColor colorWithWhite:1 alpha:0.78] : [NSColor colorWithWhite:0.15 alpha:0.62]
            };
            NSSize tagSize = [self.sectionTag sizeWithAttributes:tagAttrs];
            CGFloat pillW = ceil(tagSize.width) + 12, pillH = 20;
            NSRect pill = NSMakeRect(rightEdge - pillW, (b.size.height - pillH) / 2, pillW, pillH);
            [(self.darkTheme ? [NSColor colorWithWhite:1 alpha:0.11] : [NSColor colorWithWhite:0 alpha:0.06]) setFill];
            [[NSBezierPath bezierPathWithRoundedRect:pill xRadius:5 yRadius:5] fill];
            [self.sectionTag drawInRect:NSMakeRect(pill.origin.x + 6, (b.size.height - tagSize.height) / 2, ceil(tagSize.width), ceil(tagSize.height)) withAttributes:tagAttrs];
            rightEdge = pill.origin.x - 8;
        }
        CGFloat textX = NSMaxX(well) + 10, available = MAX(0, rightEdge - textX);
        if (available > 4 && self.itemTitle.length) {
            NSMutableParagraphStyle *trunc = [NSMutableParagraphStyle new];
            trunc.lineBreakMode = NSLineBreakByTruncatingTail;
            NSDictionary *titleAttrs = @{
                NSFontAttributeName: [NSFont systemFontOfSize:13 weight:NSFontWeightMedium],
                NSForegroundColorAttributeName: self.darkTheme ? [NSColor colorWithWhite:1 alpha:0.96] : [NSColor colorWithWhite:0.1 alpha:0.96],
                NSParagraphStyleAttributeName: trunc
            };
            NSSize titleSize = [self.itemTitle sizeWithAttributes:titleAttrs];
            BOOL showSub = self.itemSubtitle.length && ![self.itemSubtitle isEqualToString:self.itemTitle] && available > titleSize.width + 42;
            CGFloat titleW = showSub ? ceil(titleSize.width) : available;
            [self.itemTitle drawInRect:NSMakeRect(textX, (b.size.height - titleSize.height) / 2, titleW, ceil(titleSize.height)) withAttributes:titleAttrs];
            if (showSub) {
                NSDictionary *subAttrs = @{
                    NSFontAttributeName: [NSFont systemFontOfSize:11.5 weight:NSFontWeightRegular],
                    NSForegroundColorAttributeName: self.darkTheme ? [NSColor colorWithWhite:1 alpha:0.56] : [NSColor colorWithWhite:0.15 alpha:0.52],
                    NSParagraphStyleAttributeName: trunc
                };
                NSSize subSize = [self.itemSubtitle sizeWithAttributes:subAttrs];
                CGFloat subX = textX + titleW + 6;
                [self.itemSubtitle drawInRect:NSMakeRect(subX, (b.size.height - subSize.height) / 2, MAX(0, rightEdge - subX), ceil(subSize.height)) withAttributes:subAttrs];
            }
        }
        return;
    }
    if (self.hovered) {
        [(self.darkTheme ? [NSColor colorWithWhite:1 alpha:0.14] : [NSColor colorWithWhite:0 alpha:0.08]) setFill];
        [[NSBezierPath bezierPathWithRoundedRect:self.bounds xRadius:6 yRadius:6] fill];
    }
    if (self.image && self.imagePosition == NSImageOnly) {
        NSImage *img = self.image;
        if (img.isTemplate) {
            NSColor *tint = self.darkTheme ? [NSColor colorWithWhite:1 alpha:0.9] : [NSColor colorWithWhite:0.08 alpha:0.88];
            img = [img imageWithSymbolConfiguration:[NSImageSymbolConfiguration configurationWithHierarchicalColor:tint]] ?: img;
        }
        NSSize size = img.size;
        if (size.width > 0 && size.height > 0) {
            CGFloat scale = MIN(self.bounds.size.width / size.width, MBOverflowIconSize / size.height);
            NSSize drawn = NSMakeSize(size.width * scale, size.height * scale);
            [img drawInRect:NSMakeRect((self.bounds.size.width - drawn.width) / 2, (self.bounds.size.height - drawn.height) / 2, drawn.width, drawn.height)
                   fromRect:NSZeroRect operation:NSCompositingOperationSourceOver fraction:1 respectFlipped:YES hints:nil];
        }
    } else [super drawRect:dirty];
}
@end

@interface MBAppearanceView : NSView
@property NSDictionary *style;
@end

@implementation MBAppearanceView
- (void)drawRect:(NSRect)dirty {
    NSDictionary *s = self.style;
    unsigned rgb = 0;
    NSString *hex = s[@"color"];
    if (hex.length > 1) [[NSScanner scannerWithString:[hex substringFromIndex:1]] scanHexInt:&rgb];
    NSColor *color = [NSColor colorWithSRGBRed:((rgb >> 16) & 255) / 255.0 green:((rgb >> 8) & 255) / 255.0 blue:(rgb & 255) / 255.0 alpha:0.72];
    NSRect r = NSInsetRect(self.bounds, 2, 1);
    NSArray *rects = [s[@"shape"] isEqual:@"split"]
        ? @[[NSValue valueWithRect:NSMakeRect(2, 1, r.size.width * 0.35, r.size.height)],
            [NSValue valueWithRect:NSMakeRect(r.size.width * 0.52, 1, r.size.width * 0.48, r.size.height)]]
        : @[[NSValue valueWithRect:r]];
    for (NSValue *v in rects) {
        CGFloat radius = [s[@"shape"] isEqual:@"none"] ? 0 : 9;
        NSBezierPath *path = [NSBezierPath bezierPathWithRoundedRect:v.rectValue xRadius:radius yRadius:radius];
        [NSGraphicsContext saveGraphicsState];
        if ([s[@"shadow"] boolValue]) {
            NSShadow *shadow = [NSShadow new];
            shadow.shadowColor = [NSColor colorWithWhite:0 alpha:0.32];
            shadow.shadowBlurRadius = 5;
            shadow.shadowOffset = NSMakeSize(0, -2);
            [shadow set];
        }
        if ([s[@"tint"] isEqual:@"solid"]) { [color setFill]; [path fill]; }
        else if ([s[@"tint"] isEqual:@"gradient"]) { [[[NSGradient alloc] initWithStartingColor:color endingColor:[color colorWithAlphaComponent:0.1]] drawInBezierPath:path angle:0]; }
        else if (![s[@"shape"] isEqual:@"none"] || [s[@"shadow"] boolValue]) { [[NSColor.windowBackgroundColor colorWithAlphaComponent:0.7] setFill]; [path fill]; }
        if ([s[@"border"] boolValue]) { [[NSColor.labelColor colorWithAlphaComponent:0.3] setStroke]; path.lineWidth = 1; [path stroke]; }
        [NSGraphicsContext restoreGraphicsState];
    }
}
@end

// --- Thin AppKit UI Host ---

@interface MBUIHost ()
@property(readwrite) NSStatusItem *control;
@property(readwrite) NSStatusItem *divider;
@property(readwrite) NSStatusItem *always;
@property(readwrite) NSDictionary *settings;
@property(readwrite) NSDictionary *strings;
@property NSMutableArray<NSWindow *> *overlays;
@property MBPanel *panel;
@property NSSearchField *searchField;
@property NSScrollView *searchScrollView;
@property NSView *searchResults;
@property NSArray<NSArray *> *searchResultIdentities;
@property NSString *searchResultNotice;
@property BOOL searchResultDark;
@property NSScrollView *overflowScrollView;
@property NSArray<NSArray *> *overflowIdentities;
@property NSString *overflowNotice;
@property BOOL overflowDark;
@property uint64_t lifecycleGen;
@property uint64_t uiGeneration;
@property NSArray<NSDictionary *> *panelItems;
@property NSArray<NSDictionary *> *searchMatches;
@property NSInteger selectedSearchIndex;
@property NSString *lastSearchQuery;
@property uint32_t selectedSearchID;
@property pid_t selectedSearchPID;
@property NSString *panelNotice;
@property BOOL searchMode;
@property(atomic) NSInteger panelWindowNumber;
@property NSMutableArray<MBItemButton *> *panelButtons;
@property NSMutableDictionary<NSArray *, NSImage *> *panelImages;
@property NSMutableDictionary<NSArray *, NSString *> *panelImageURLs;
@property NSMutableDictionary<NSArray *, NSNumber *> *panelImageVersions;
@property uint64_t panelImageTombstoneFloor;
@property uint64_t panelSnapshotVersion;
@property uint64_t panelContentSnapVer;
@property BOOL panelHasSnapshot;
@property NSLock *imageLock;
@property NSRunningApplication *previousApp;
@property NSMenu *savedMenu;
@property(nonatomic) BOOL menusHidden;
@property NSTimer *rehideTimer;
@property NSTimer *hoverTimer;
@property NSTimer *revealTimer;
@property uint64_t revealTempToken;
@property NSTimer *workspaceDebounceTimer;
@property id mouseMonitor;
@property id localMouseMonitor;
@property id dragMonitor;
@property id clickMonitor;
@property id keyMonitor;
@property id localClickMonitor;
@property id themeObserver;
@property id screenObserver;
@property id spaceObserver;
@property BOOL observingWorkspace;
@property BOOL monitorsInstalled;
@end

@implementation MBUIHost

+ (instancetype)shared {
    static MBUIHost *host;
    static dispatch_once_t once;
    dispatch_once(&once, ^{ host = [MBUIHost new]; });
    return host;
}

- (instancetype)init {
    self = [super init];
    _overlays = [NSMutableArray new];
    _panelButtons = [NSMutableArray new];
    _panelImages = [NSMutableDictionary new];
    _panelImageURLs = [NSMutableDictionary new];
    _panelImageVersions = [NSMutableDictionary new];
    _imageLock = [NSLock new];
    _panelItems = @[];
    _searchMatches = @[];
    _selectedSearchIndex = -1;
    _strings = @{};
    return self;
}

- (void)dealloc {
    [_workspaceDebounceTimer invalidate];
    if (_observingWorkspace) {
        [NSDistributedNotificationCenter.defaultCenter removeObserver:self name:(__bridge NSString *)kTISNotifySelectedKeyboardInputSourceChanged object:nil];
        @try { [NSWorkspace.sharedWorkspace removeObserver:self forKeyPath:@"runningApplications"]; } @catch (NSException *ignored) {}
        _observingWorkspace = NO;
    }
}

- (BOOL)panelPresented {
    return self.panel.presented;
}

- (BOOL)panelIsDark {
    NSAppearance *app = self.control.button.effectiveAppearance ?: NSApp.effectiveAppearance;
    return [[app bestMatchFromAppearancesWithNames:@[NSAppearanceNameDarkAqua, NSAppearanceNameAqua]] isEqualToString:NSAppearanceNameDarkAqua];
}

- (BOOL)commitImage:(NSImage *)image dataURL:(NSString *)url version:(uint64_t)version forID:(uint32_t)wid pid:(pid_t)pid {
    if (!image || wid == 0) return NO;
    NSArray *key = @[@(wid), @(pid)];
    [self.imageLock lock];
    uint64_t curVer = [self.panelImageVersions[key] unsignedLongLongValue];
    BOOL absent = self.panelImages[key] == nil;
    uint64_t floorVer = absent ? MAX(curVer, self.panelImageTombstoneFloor) : curVer;
    BOOL accept = (absent && floorVer > 0) ? (version > floorVer) : (version >= curVer);
    if (accept) {
        self.panelImages[key] = image;
        if (url.length) self.panelImageURLs[key] = url;
        self.panelImageVersions[key] = @(version);
    }
    [self.imageLock unlock];
    return accept;
}

- (void)cacheImage:(NSImage *)image dataURL:(NSString *)url forID:(uint32_t)wid pid:(pid_t)pid {
    [self commitImage:image dataURL:url version:self.panelSnapshotVersion forID:wid pid:pid];
}

- (void)cacheImage:(NSImage *)image dataURL:(NSString *)url version:(uint64_t)version forID:(uint32_t)wid pid:(pid_t)pid {
    [self commitImage:image dataURL:url version:version forID:wid pid:pid];
}

- (NSImage *)cachedImageForID:(uint32_t)wid pid:(pid_t)pid {
    [self.imageLock lock];
    NSImage *img = self.panelImages[@[@(wid), @(pid)]];
    [self.imageLock unlock];
    return img;
}

- (NSImage *)decodePNGDataURL:(NSString *)dataURL {
    if (![dataURL isKindOfClass:NSString.class] || ![dataURL hasPrefix:@"data:image/png;base64,"]) return nil;
    NSData *raw = [[NSData alloc] initWithBase64EncodedString:[dataURL substringFromIndex:22] options:0];
    return raw.length ? [[NSImage alloc] initWithData:raw] : nil;
}

- (NSArray<NSDictionary *> *)mergedPanelItems:(NSArray<NSDictionary *> *)items snapshotVersion:(uint64_t)snapshotVersion {
    if (!items.count) return @[];
    NSMutableArray<NSDictionary *> *merged = [NSMutableArray arrayWithCapacity:items.count];
    [self.imageLock lock];
    for (NSDictionary *item in items) {
        if (![item isKindOfClass:NSDictionary.class]) continue;
        if ([item[@"own"] boolValue]) {
            [merged addObject:item];
            continue;
        }
        NSArray *key = @[item[@"id"] ?: @0, item[@"pid"] ?: @0];
        uint64_t cachedVer = [self.panelImageVersions[key] unsignedLongLongValue];
        NSString *cachedURL = self.panelImageURLs[key];
        if (cachedVer > snapshotVersion && cachedURL.length) {
            NSMutableDictionary *copy = [item mutableCopy];
            copy[@"image"] = cachedURL;
            [merged addObject:copy];
        } else {
            [merged addObject:item];
        }
    }
    [self.imageLock unlock];
    return merged;
}

- (NSImage *)imageForItem:(NSDictionary *)item {
    uint32_t wid = [item[@"id"] unsignedIntValue];
    pid_t pid = [item[@"pid"] intValue];
    NSArray *key = @[@(wid), @(pid)];
    NSString *dataURL = [item[@"image"] isKindOfClass:NSString.class] ? item[@"image"] : nil;
    BOOL isOwn = [item[@"own"] boolValue];

    [self.imageLock lock];
    NSImage *cached = self.panelImages[key];
    NSString *cachedURL = self.panelImageURLs[key];
    uint64_t cachedVer = [self.panelImageVersions[key] unsignedLongLongValue];
    uint64_t floorVer = cached == nil ? MAX(cachedVer, self.panelImageTombstoneFloor) : cachedVer;
    [self.imageLock unlock];

    if (!isOwn && cached && cachedVer > self.panelSnapshotVersion) {
        return cached;
    }
    if (!isOwn && cached == nil && floorVer > 0 && self.panelSnapshotVersion <= floorVer) {
        return nil;
    }
    BOOL needsDecode = !cached || (dataURL.length && (isOwn || ![cachedURL isEqualToString:dataURL]));
    if (!needsDecode) return cached;
    NSImage *decoded = [self decodePNGDataURL:dataURL];
    if (!decoded) return cached;
    if (isOwn) {
        [self commitImage:decoded dataURL:dataURL version:MAX(cachedVer, self.panelSnapshotVersion) forID:wid pid:pid];
        return decoded;
    }
    if ([self commitImage:decoded dataURL:dataURL version:self.panelSnapshotVersion forID:wid pid:pid]) {
        return decoded;
    }
    return [self cachedImageForID:wid pid:pid];
}

- (void)applyImage:(NSImage *)img itemName:(NSString *)name toButton:(MBItemButton *)btn {
    if (btn.searchRow) {
        btn.image = img;
    } else if (img) {
        btn.image = img;
        btn.imagePosition = NSImageOnly;
        btn.title = @"";
    } else {
        btn.image = nil;
        btn.imagePosition = NSNoImage;
        NSString *label = name.length ? name : @"?";
        btn.title = [[label substringToIndex:MIN((NSUInteger)2, label.length)] uppercaseString];
    }
    btn.needsDisplay = YES;
}

- (void)pruneCachedImages:(NSArray<NSDictionary *> *)identities version:(uint64_t)pruneVersion {
    NSMutableSet<NSArray *> *prunedKeys = [NSMutableSet new];
    [self.imageLock lock];
    for (NSDictionary *ident in identities) {
        NSArray *key = @[ident[@"id"] ?: @0, ident[@"pid"] ?: @0];
        uint64_t prevVer = [self.panelImageVersions[key] unsignedLongLongValue];
        if (pruneVersion < prevVer) {
            // Stale out-of-order prune: never wipe a newer cached image or lower its tombstone version.
            continue;
        }
        [self.panelImages removeObjectForKey:key];
        [self.panelImageURLs removeObjectForKey:key];
        [prunedKeys addObject:key];
        uint64_t nextVer = pruneVersion > 0 ? pruneVersion : (prevVer > 0 ? prevVer : 1);
        // Retain tombstone version so late async updates for evicted items cannot resurrect them.
        self.panelImageVersions[key] = @(nextVer);
    }
    if (self.panelImageVersions.count > 512) {
        NSMutableArray<NSArray *> *tombstones = [NSMutableArray new];
        for (NSArray *key in self.panelImageVersions) {
            if (!self.panelImages[key]) [tombstones addObject:key];
        }
        // P2-11: Sort tombstones by version ascending and advance panelImageTombstoneFloor so evicted
        // tombstones never allow older late captures to resurrect deleted identities.
        [tombstones sortUsingComparator:^NSComparisonResult(NSArray *a, NSArray *b) {
            uint64_t va = [self.panelImageVersions[a] unsignedLongLongValue];
            uint64_t vb = [self.panelImageVersions[b] unsignedLongLongValue];
            if (va < vb) return NSOrderedAscending;
            if (va > vb) return NSOrderedDescending;
            return NSOrderedSame;
        }];
        for (NSArray *key in tombstones) {
            if (self.panelImageVersions.count <= 256) break;
            uint64_t evictedVer = [self.panelImageVersions[key] unsignedLongLongValue];
            if (evictedVer > self.panelImageTombstoneFloor) {
                self.panelImageTombstoneFloor = evictedVer;
            }
            [self.panelImageVersions removeObjectForKey:key];
        }
    }
    [self.imageLock unlock];

    // R7-P2-06: Immediately strip pruned images from panelItems and live buttons (both overflow and search)
    // so reused buttons can never keep displaying a stale NSImage after cache eviction.
    if (prunedKeys.count) {
        if (self.panelItems.count) {
            NSMutableArray<NSDictionary *> *updated = [NSMutableArray arrayWithCapacity:self.panelItems.count];
            BOOL changed = NO;
            for (NSDictionary *item in self.panelItems) {
                NSArray *key = @[item[@"id"] ?: @0, item[@"pid"] ?: @0];
                if ([prunedKeys containsObject:key] && item[@"image"]) {
                    NSMutableDictionary *copy = [item mutableCopy];
                    [copy removeObjectForKey:@"image"];
                    [updated addObject:copy];
                    changed = YES;
                } else {
                    [updated addObject:item];
                }
            }
            if (changed) {
                self.panelItems = updated;
            }
        }
        for (MBItemButton *btn in self.panelButtons) {
            NSArray *key = @[@((uint32_t)btn.tag), @(btn.itemPID)];
            if ([prunedKeys containsObject:key]) {
                NSString *name = btn.searchRow ? btn.itemTitle : btn.toolTip;
                [self applyImage:nil itemName:name toButton:btn];
            }
        }
    }
}

- (void)updatePanelButtonImageForID:(uint32_t)wid pid:(pid_t)pid dataURL:(NSString *)dataURL version:(uint64_t)version {
    NSImage *img = [self decodePNGDataURL:dataURL];
    // P2-11: Gate cache commit AND UI mutation atomically inside imageLock via commitImage: so a
    // concurrent pruneCachedImages: can never race between pre-check and panel mutation.
    if (img) {
        if (![self commitImage:img dataURL:dataURL version:version forID:wid pid:pid]) {
            return;
        }
    } else {
        NSArray *key = @[@(wid), @(pid)];
        [self.imageLock lock];
        uint64_t curVer = [self.panelImageVersions[key] unsignedLongLongValue];
        NSImage *cached = self.panelImages[key];
        BOOL absent = cached == nil;
        uint64_t floorVer = absent ? MAX(curVer, self.panelImageTombstoneFloor) : curVer;
        BOOL accept = (absent && floorVer > 0) ? (version > floorVer) : (version >= curVer);
        if (accept) img = cached;
        [self.imageLock unlock];
        if (!img) return;
    }

    // Keep panelItems authoritative so search/panel rebuilds never revert to a stale image.
    if (dataURL.length && self.panelItems.count) {
        NSMutableArray<NSDictionary *> *updated = [NSMutableArray arrayWithCapacity:self.panelItems.count];
        BOOL changed = NO;
        for (NSDictionary *item in self.panelItems) {
            if ([item[@"id"] unsignedIntValue] == wid && [item[@"pid"] intValue] == pid) {
                NSMutableDictionary *copy = [item mutableCopy];
                copy[@"image"] = dataURL;
                [updated addObject:copy];
                changed = YES;
            } else {
                [updated addObject:item];
            }
        }
        if (changed) {
            self.panelItems = updated;
        }
    }

    for (MBItemButton *button in self.panelButtons) {
        if ((uint32_t)button.tag == wid && button.itemPID == pid) {
            button.image = img;
            if (!button.searchRow) {
                button.imagePosition = NSImageOnly;
                button.title = @"";
            }
            button.needsDisplay = YES;
        }
    }
}

- (void)setMenusHidden:(BOOL)hidden {
    if (hidden == _menusHidden) return;
    _menusHidden = hidden;
    if (hidden) {
        NSRunningApplication *front = NSWorkspace.sharedWorkspace.frontmostApplication;
        if (front.processIdentifier != getpid()) self.previousApp = front;
        if (!self.savedMenu) self.savedMenu = NSApp.mainMenu;
        NSApp.mainMenu = [NSMenu new];
        [NSApp activateIgnoringOtherApps:YES];
    } else {
        if (self.savedMenu) {
            NSApp.mainMenu = self.savedMenu;
            self.savedMenu = nil;
        }
        if (NSWorkspace.sharedWorkspace.frontmostApplication.processIdentifier == getpid() &&
            self.previousApp && self.previousApp.processIdentifier != getpid()) {
            [self.previousApp activateWithOptions:0];
        }
        self.previousApp = nil;
    }
}

- (NSString *)t:(NSString *)key {
    return MBText(self.strings, key);
}

- (NSString *)dividerTitle:(NSString *)style {
    if ([style isEqual:@"dot"]) return @"•";
    if ([style isEqual:@"line"]) return @"|";
    return @"";
}

- (BOOL)acceptInteractionLifecycle:(uint64_t)lifecycleGen uiGen:(uint64_t)uiGen requireControl:(BOOL)requireControl {
    if (lifecycleGen != self.lifecycleGen) return NO;
    if (uiGen < self.uiGeneration) return NO;
    if (requireControl && !self.control) return NO;
    self.uiGeneration = uiGen;
    return YES;
}

- (void)setMenusHidden:(BOOL)hidden lifecycleGen:(uint64_t)lifecycleGen uiGen:(uint64_t)uiGen {
    if (![self acceptInteractionLifecycle:lifecycleGen uiGen:uiGen requireControl:hidden]) return;
    [self setMenusHidden:hidden];
}

- (void)setDividerExpanded:(BOOL)expanded showingAll:(BOOL)showingAll lifecycleGen:(uint64_t)lifecycleGen uiGen:(uint64_t)uiGen {
    if (![self acceptInteractionLifecycle:lifecycleGen uiGen:uiGen requireControl:YES]) return;
    [self setDividerExpanded:expanded showingAll:showingAll];
}

- (void)setDividerExpanded:(BOOL)expanded showingAll:(BOOL)showingAll {
    if (MBUsesMenuBarAgent()) return;
    if (self.divider) {
        self.divider.length = expanded ? 12 : 10000;
        self.divider.button.title = expanded ? [self dividerTitle:self.settings[@"divider"]] : @"";
    }
    if (self.always) {
        self.always.length = showingAll ? 12 : 10000;
    }
}

- (void)applyUI:(NSDictionary *)settings strings:(NSDictionary *)strings {
    self.settings = settings;
    if (strings.count) self.strings = strings;
    if (!self.control) {
        self.control = MBCreateStatusItem(@"RockshinOps.MenuBar.Toggle", NSVariableStatusItemLength, @0);
        self.control.button.image = MBControlImage();
        self.control.button.accessibilityIdentifier = @"RockshinOps.MenuBar.Toggle";
        self.control.button.target = self;
        self.control.button.action = @selector(toggleClicked:);
        [self.control.button sendActionOn:NSEventMaskLeftMouseUp | NSEventMaskRightMouseUp];
    }
    self.control.button.toolTip = [self t:@"展开或收起隐藏图标"];
    if (!MBUsesMenuBarAgent()) {
        if (!self.divider) {
            self.divider = MBCreateStatusItem(@"RockshinOps.MenuBar.Hidden", 10000, @2);
            self.divider.button.toolTip = [self t:@"分区边界"];
        }
        if ([settings[@"alwaysHidden"] boolValue] && !self.always) {
            self.always = MBCreateStatusItem(@"RockshinOps.MenuBar.AlwaysHidden", 10000, nil);
            self.always.button.toolTip = [self t:@"始终隐藏"];
        } else if (![settings[@"alwaysHidden"] boolValue] && self.always) {
            MBSaveStatusItemPosition(self.always);
            [NSStatusBar.systemStatusBar removeStatusItem:self.always];
            self.always = nil;
        }
    } else if (!self.observingWorkspace) {
        [NSWorkspace.sharedWorkspace addObserver:self forKeyPath:@"runningApplications" options:0 context:NULL];
        [NSDistributedNotificationCenter.defaultCenter addObserver:self selector:@selector(inputSourceChanged:) name:(__bridge NSString *)kTISNotifySelectedKeyboardInputSourceChanged object:nil];
        self.observingWorkspace = YES;
    }
    if (![settings[@"showOnHover"] boolValue]) {
        [self.hoverTimer invalidate];
        self.hoverTimer = nil;
    }
    [self refreshAppearance];
    [self installMonitors];
}

- (void)inputSourceChanged:(NSNotification *)notification {
    if (self.panelPresented) rockshin_menubar_ui_event("input-source-changed", 0, 0, 0, self.lifecycleGen, 0);
}

- (void)observeValueForKeyPath:(NSString *)keyPath ofObject:(id)object change:(NSDictionary *)change context:(void *)context {
    if ([keyPath isEqualToString:@"runningApplications"]) {
        __weak typeof(self) weak = self;
        dispatch_async(dispatch_get_main_queue(), ^{
            MBUIHost *s = weak;
            if (!s || !s.control) return;
            [s.workspaceDebounceTimer invalidate];
            s.workspaceDebounceTimer = [NSTimer scheduledTimerWithTimeInterval:0.35 repeats:NO block:^(NSTimer *t) {
                MBUIHost *inner = weak;
                if (!inner || !inner.control) return;
                rockshin_menubar_ui_event("workspace-settled", 0, 0, 0, inner.lifecycleGen, 0);
            }];
        });
        return;
    }
    [super observeValueForKeyPath:keyPath ofObject:object change:change context:context];
}

- (void)stopUI {
    [self setMenusHidden:NO];
    [self.rehideTimer invalidate]; self.rehideTimer = nil;
    [self.hoverTimer invalidate]; self.hoverTimer = nil;
    [self.revealTimer invalidate]; self.revealTimer = nil;
    [self.workspaceDebounceTimer invalidate]; self.workspaceDebounceTimer = nil;
    if (self.observingWorkspace) {
        [NSDistributedNotificationCenter.defaultCenter removeObserver:self name:(__bridge NSString *)kTISNotifySelectedKeyboardInputSourceChanged object:nil];
        @try { [NSWorkspace.sharedWorkspace removeObserver:self forKeyPath:@"runningApplications"]; } @catch (NSException *ignored) {}
        self.observingWorkspace = NO;
    }
    if (self.mouseMonitor) { [NSEvent removeMonitor:self.mouseMonitor]; self.mouseMonitor = nil; }
    if (self.localMouseMonitor) { [NSEvent removeMonitor:self.localMouseMonitor]; self.localMouseMonitor = nil; }
    if (self.dragMonitor) { [NSEvent removeMonitor:self.dragMonitor]; self.dragMonitor = nil; }
    if (self.clickMonitor) { [NSEvent removeMonitor:self.clickMonitor]; self.clickMonitor = nil; }
    if (self.keyMonitor) { [NSEvent removeMonitor:self.keyMonitor]; self.keyMonitor = nil; }
    if (self.localClickMonitor) { [NSEvent removeMonitor:self.localClickMonitor]; self.localClickMonitor = nil; }
    if (self.themeObserver) { [NSDistributedNotificationCenter.defaultCenter removeObserver:self.themeObserver]; self.themeObserver = nil; }
    if (self.screenObserver) { [NSNotificationCenter.defaultCenter removeObserver:self.screenObserver]; self.screenObserver = nil; }
    if (self.spaceObserver) { [NSWorkspace.sharedWorkspace.notificationCenter removeObserver:self.spaceObserver]; self.spaceObserver = nil; }
    self.monitorsInstalled = NO;
    self.panel.onDismiss = nil;
    [self.panel dismissSilently];
    self.panel = nil;
    self.searchScrollView = nil;
    self.searchResultIdentities = nil;
    self.searchResultNotice = nil;
    self.overflowScrollView = nil;
    self.overflowIdentities = nil;
    self.overflowNotice = nil;
    self.panelWindowNumber = 0;
    self.panelHasSnapshot = NO;
    self.panelContentSnapVer = 0;
    for (NSWindow *w in self.overlays) [w orderOut:nil];
    [self.overlays removeAllObjects];
    // Snapshot every position before removing any item shifts its neighbors.
    MBSaveStatusItemPosition(self.control);
    MBSaveStatusItemPosition(self.divider);
    MBSaveStatusItemPosition(self.always);
    if (self.control) { [NSStatusBar.systemStatusBar removeStatusItem:self.control]; self.control = nil; }
    if (self.divider) { [NSStatusBar.systemStatusBar removeStatusItem:self.divider]; self.divider = nil; }
    if (self.always) { [NSStatusBar.systemStatusBar removeStatusItem:self.always]; self.always = nil; }
}

- (void)localizeUI:(NSDictionary *)strings {
    if (strings.count) self.strings = strings;
    if (self.control) self.control.button.toolTip = [self t:@"展开或收起隐藏图标"];
    if (self.divider) self.divider.button.toolTip = [self t:@"分区边界"];
    if (self.always) self.always.button.toolTip = [self t:@"始终隐藏"];
    if (self.searchField) self.searchField.placeholderString = [self t:@"搜索菜单栏图标"];
    if (self.panel.presented && self.searchMode) {
        [self rebuildSearchResults:self.searchField.stringValue ?: @""];
    }
}

- (void)refreshAppearance {
    for (NSWindow *w in self.overlays) [w orderOut:nil];
    [self.overlays removeAllObjects];
    if (!self.control) return;
    NSDictionary *style = [self.settings[@"dynamic"] boolValue] && self.panelIsDark ? self.settings[@"dark"] : self.settings[@"light"];
    if (!style || ([style[@"tint"] isEqual:@"none"] && ![style[@"shadow"] boolValue] && ![style[@"border"] boolValue] && [style[@"shape"] isEqual:@"none"])) return;
    for (NSScreen *screen in NSScreen.screens) {
        if (NSMaxY(screen.visibleFrame) >= NSMaxY(screen.frame)) continue;
        CGFloat h = MAX(NSStatusBar.systemStatusBar.thickness, screen.safeAreaInsets.top);
        NSRect rect = NSMakeRect(screen.frame.origin.x, NSMaxY(screen.frame) - h, screen.frame.size.width, h);
        NSWindow *w = [[NSWindow alloc] initWithContentRect:rect styleMask:NSWindowStyleMaskBorderless backing:NSBackingStoreBuffered defer:NO];
        w.opaque = NO;
        w.backgroundColor = NSColor.clearColor;
        w.ignoresMouseEvents = YES;
        w.level = NSMainMenuWindowLevel - 1;
        w.collectionBehavior = NSWindowCollectionBehaviorCanJoinAllSpaces | NSWindowCollectionBehaviorStationary | NSWindowCollectionBehaviorIgnoresCycle;
        MBAppearanceView *view = [[MBAppearanceView alloc] initWithFrame:NSMakeRect(0, 0, rect.size.width, rect.size.height)];
        view.style = style;
        w.contentView = view;
        [w orderFrontRegardless];
        [self.overlays addObject:w];
    }
}

- (void)installMonitors {
    if (self.monitorsInstalled) return;
    self.monitorsInstalled = YES;
    __weak typeof(self) weak = self;
    self.mouseMonitor = [NSEvent addGlobalMonitorForEventsMatchingMask:NSEventMaskMouseMoved handler:^(NSEvent *e) { [weak handleHover]; }];
    self.localMouseMonitor = [NSEvent addLocalMonitorForEventsMatchingMask:NSEventMaskMouseMoved handler:^NSEvent *(NSEvent *e) {
        [weak handleHover];
        return e;
    }];
    self.dragMonitor = [NSEvent addGlobalMonitorForEventsMatchingMask:NSEventMaskLeftMouseDragged handler:^(NSEvent *e) { [weak handleDrag:e]; }];
    self.clickMonitor = [NSEvent addGlobalMonitorForEventsMatchingMask:NSEventMaskRightMouseDown | NSEventMaskLeftMouseDown handler:^(NSEvent *e) { [weak handleGlobalClick:e]; }];
    self.localClickMonitor = [NSEvent addLocalMonitorForEventsMatchingMask:NSEventMaskLeftMouseDown | NSEventMaskRightMouseDown | NSEventMaskLeftMouseDragged handler:^NSEvent *(NSEvent *e) {
        MBUIHost *s = weak;
        if (s.hoverTimer && (e.type == NSEventTypeLeftMouseDown || e.type == NSEventTypeLeftMouseDragged)) {
            [s.hoverTimer invalidate];
            s.hoverTimer = nil;
        }
        if (e.type == NSEventTypeLeftMouseDragged) {
            [s handleDrag:e];
            return e;
        }
        if (s.panel.presented && e.window != s.panel && e.window != s.control.button.window) [s.panel dismiss];
        // Global monitors miss events delivered to RockshinOps, so the frontmost-app case is handled here.
        if (e.type == NSEventTypeRightMouseDown && [s.settings[@"secondaryMenu"] boolValue] && [s emptyMenuBarAt:NSEvent.mouseLocation]) {
            dispatch_async(dispatch_get_main_queue(), ^{ [s openMenuAt:NSEvent.mouseLocation]; });
        }
        return e;
    }];
    self.keyMonitor = [NSEvent addLocalMonitorForEventsMatchingMask:NSEventMaskKeyDown handler:^NSEvent *(NSEvent *e) {
        MBUIHost *s = weak;
        if (!s.panel.presented || e.window != s.panel) return e;
        id resp = s.panel.firstResponder;
        if ([resp isKindOfClass:NSTextView.class] && [(NSTextView *)resp hasMarkedText]) {
            [s armRehide];
            return e;
        }
        if (e.keyCode == 53) {
            [s.panel dismiss];
            return nil;
        }
        return e;
    }];
    // Screen, Space and theme changes all invalidate visible previews and collapse expanded items.
    void (^screenChanged)(NSNotification *) = ^(NSNotification *n) {
        MBUIHost *s = weak;
        if (!s || !s.control) return;
        [s refreshAppearance];
        rockshin_menubar_ui_event("screen-changed", 0, 0, 0, s.lifecycleGen, 0);
    };
    self.themeObserver = [NSDistributedNotificationCenter.defaultCenter addObserverForName:@"AppleInterfaceThemeChangedNotification" object:nil queue:NSOperationQueue.mainQueue usingBlock:screenChanged];
    self.screenObserver = [NSNotificationCenter.defaultCenter addObserverForName:NSApplicationDidChangeScreenParametersNotification object:nil queue:NSOperationQueue.mainQueue usingBlock:screenChanged];
    self.spaceObserver = [NSWorkspace.sharedWorkspace.notificationCenter addObserverForName:NSWorkspaceActiveSpaceDidChangeNotification object:nil queue:NSOperationQueue.mainQueue usingBlock:screenChanged];
}

- (BOOL)pointInMenuBar:(NSPoint)point {
    for (NSScreen *s in NSScreen.screens) {
        CGFloat barH = MAX(NSStatusBar.systemStatusBar.thickness, s.safeAreaInsets.top);
        if (barH <= 0) continue;
        if (NSPointInRect(point, NSMakeRect(s.frame.origin.x, NSMaxY(s.frame) - barH, s.frame.size.width, barH))) {
            return YES;
        }
    }
    return NO;
}

- (void)handleHover {
    if (!self.control || ![self.settings[@"showOnHover"] boolValue] || NSEvent.pressedMouseButtons) {
        [self.hoverTimer invalidate];
        self.hoverTimer = nil;
        return;
    }
    NSWindow *controlWindow = self.control.button.window;
    if (!controlWindow || !NSPointInRect(NSEvent.mouseLocation, controlWindow.frame)) {
        [self.hoverTimer invalidate];
        self.hoverTimer = nil;
        return;
    }
    if (self.hoverTimer) return;
    double delay = MAX(0.05, [self.settings[@"hoverDelay"] doubleValue]);
    __weak typeof(self) weak = self;
    self.hoverTimer = [NSTimer scheduledTimerWithTimeInterval:delay repeats:NO block:^(NSTimer *t) {
        MBUIHost *s = weak;
        if (!s) return;
        s.hoverTimer = nil;
        NSWindow *w = s.control.button.window;
        if (!w || ![s.settings[@"showOnHover"] boolValue] || NSEvent.pressedMouseButtons || !NSPointInRect(NSEvent.mouseLocation, w.frame)) {
            return;
        }
        rockshin_menubar_ui_event("hover-open", 0, 0, 0, s.lifecycleGen, 0);
    }];
}

- (void)handleDrag:(NSEvent *)event {
    if (self.hoverTimer) {
        [self.hoverTimer invalidate];
        self.hoverTimer = nil;
    }
    if (!self.control || ![self.settings[@"showAllOnDrag"] boolValue]) return;
    if (!(event.modifierFlags & NSEventModifierFlagCommand)) return;
    if ([self pointInMenuBar:NSEvent.mouseLocation]) {
        rockshin_menubar_ui_event("drag-show-all", 0, 0, 0, self.lifecycleGen, 0);
    }
}

- (BOOL)emptyMenuBarAt:(NSPoint)point {
    if (!NSScreen.screens.count || ![self pointInMenuBar:point]) return NO;
    CGFloat top = NSMaxY(NSScreen.screens.firstObject.frame);
    CGPoint cg = CGPointMake(point.x, top - point.y);
    if (MBUsesMenuBarAgent()) {
        if (CGRectIsNull(MBAgentBarAtPoint(cg))) return NO;
        return MBAgentPointIsBlank(cg, MBScanAgentSlots());
    }
    for (NSDictionary *w in MBOnscreenWindows()) {
        if ([w[(__bridge NSString *)kCGWindowLayer] integerValue] == NSStatusWindowLevel && CGRectContainsPoint(MBRect(w), cg)) return NO;
    }
    return YES;
}

- (void)handleGlobalClick:(NSEvent *)event {
    if (self.hoverTimer && event.type == NSEventTypeLeftMouseDown) {
        [self.hoverTimer invalidate];
        self.hoverTimer = nil;
    }
    if (self.panel.presented && !NSPointInRect(NSEvent.mouseLocation, self.panel.frame)) {
        [self.panel dismiss];
    }
    if (event.type == NSEventTypeRightMouseDown && [self.settings[@"secondaryMenu"] boolValue] && [self emptyMenuBarAt:NSEvent.mouseLocation]) {
        dispatch_async(dispatch_get_main_queue(), ^{ [self openMenuAt:NSEvent.mouseLocation]; });
    }
}

- (void)armRehide {
    [self.rehideTimer invalidate];
    self.rehideTimer = nil;
    double delay = [self.settings[@"rehideDelay"] doubleValue];
    if (delay <= 0) return;
    uint64_t armedLifecycle = self.lifecycleGen;
    uint64_t armedUIGen = self.uiGeneration;
    __weak typeof(self) weak = self;
    self.rehideTimer = [NSTimer scheduledTimerWithTimeInterval:delay repeats:NO block:^(NSTimer *t) {
        MBUIHost *s = weak;
        if (!s || !s.control) return;
        if (s.lifecycleGen != armedLifecycle || s.uiGeneration != armedUIGen) return;
        if ([s.settings[@"rehideDelay"] doubleValue] <= 0) return;
        NSPoint p = NSEvent.mouseLocation;
        BOOL inPanel = s.panel.presented && NSPointInRect(p, s.panel.frame);
        BOOL composing = s.panel.presented && s.searchMode &&
                         [s.panel.firstResponder isKindOfClass:NSTextView.class] &&
                         [(NSTextView *)s.panel.firstResponder hasMarkedText];
        if (inPanel || composing || NSEvent.pressedMouseButtons || MBMenuTrackingActive(s.panelWindowNumber)) {
            [s armRehide];
            return;
        }
        rockshin_menubar_ui_event("rehide", 0, 0, 0, armedLifecycle, armedUIGen);
    }];
}

- (void)cancelRehide {
    [self.rehideTimer invalidate];
    self.rehideTimer = nil;
}

- (void)scheduleTempCheck:(double)intervalSec tempToken:(uint64_t)tempToken {
    if (tempToken != 0 && tempToken < self.revealTempToken) return;
    [self.revealTimer invalidate];
    if (tempToken != 0) self.revealTempToken = tempToken;
    uint64_t armedLifecycle = self.lifecycleGen;
    uint64_t armedToken = self.revealTempToken;
    double sec = MAX(0.05, intervalSec);
    __weak typeof(self) weak = self;
    self.revealTimer = [NSTimer scheduledTimerWithTimeInterval:sec repeats:YES block:^(NSTimer *t) {
        MBUIHost *s = weak;
        if (!s || !s.control) return;
        if (s.lifecycleGen != armedLifecycle || (armedToken != 0 && s.revealTempToken != armedToken)) return;
        rockshin_menubar_ui_event("temporary-check", 0, 0, 0, armedLifecycle, armedToken);
    }];
}

- (void)cancelTempCheck:(uint64_t)tempToken {
    if (tempToken != 0 && tempToken < self.revealTempToken) return;
    if (tempToken > self.revealTempToken) self.revealTempToken = tempToken;
    [self.revealTimer invalidate];
    self.revealTimer = nil;
}

- (void)toggleClicked:(id)sender {
    NSEvent *event = NSApp.currentEvent;
    if (event.type == NSEventTypeRightMouseUp) {
        [self openMenuAt:NSEvent.mouseLocation];
        return;
    }
    rockshin_menubar_ui_event("toggle", 0, 0, 0, self.lifecycleGen, 0);
}

- (NSMenu *)contextMenu {
    NSMenu *menu = [[NSMenu alloc] initWithTitle:@"RockshinOps"];
    NSMenuItem *toggle = [menu addItemWithTitle:[self t:@"展开或收起隐藏图标"] action:@selector(menuAction:) keyEquivalent:@""];
    toggle.representedObject = @"expand-toggle"; toggle.target = self;
    NSMenuItem *panel = [menu addItemWithTitle:[self t:@"打开展开栏"] action:@selector(menuAction:) keyEquivalent:@""];
    panel.representedObject = @"panel"; panel.target = self;
    NSMenuItem *search = [menu addItemWithTitle:[self t:@"搜索菜单栏图标"] action:@selector(menuAction:) keyEquivalent:@""];
    search.representedObject = @"search"; search.target = self;
    if ([self.settings[@"alwaysHidden"] boolValue]) {
        NSMenuItem *all = [menu addItemWithTitle:[self t:@"显示全部分区"] action:@selector(menuAction:) keyEquivalent:@""];
        all.representedObject = @"all"; all.target = self;
    }
    NSMenuItem *refresh = [menu addItemWithTitle:[self t:@"刷新图标"] action:@selector(menuAction:) keyEquivalent:@""];
    refresh.representedObject = @"refresh"; refresh.target = self;
    [menu addItem:NSMenuItem.separatorItem];
    NSMenuItem *open = [menu addItemWithTitle:[self t:@"打开 RockshinOps"] action:@selector(menuAction:) keyEquivalent:@""];
    open.representedObject = @"app:open"; open.target = self;
    NSMenuItem *mb = [menu addItemWithTitle:[self t:@"菜单栏设置…"] action:@selector(menuAction:) keyEquivalent:@""];
    mb.representedObject = @"app:menuBarSettings"; mb.target = self;
    NSMenuItem *prefs = [menu addItemWithTitle:[self t:@"应用设置…"] action:@selector(menuAction:) keyEquivalent:@""];
    prefs.representedObject = @"app:settings"; prefs.target = self;
    [menu addItem:NSMenuItem.separatorItem];
    NSMenuItem *quit = [menu addItemWithTitle:[self t:@"退出 RockshinOps"] action:@selector(menuAction:) keyEquivalent:@""];
    quit.representedObject = @"app:quit"; quit.target = self;
    return menu;
}

- (void)openMenuAt:(NSPoint)point {
    [[self contextMenu] popUpMenuPositioningItem:nil atLocation:point inView:nil];
}

- (void)menuAction:(NSMenuItem *)sender {
    NSString *act = sender.representedObject;
    if ([act hasPrefix:@"app:"]) {
        NSString *cmd = [act substringFromIndex:4];
        rockshin_menubar_action((char *)cmd.UTF8String);
    } else if (act.length) {
        rockshin_menubar_ui_event((char *)act.UTF8String, 0, 0, 0, self.lifecycleGen, 0);
    }
}

- (void)showAlert:(NSString *)message {
    if (!message.length) return;
    [NSApp activateIgnoringOtherApps:YES];
    NSAlert *alert = [NSAlert new];
    alert.alertStyle = NSAlertStyleInformational;
    alert.messageText = message;
    [alert runModal];
}

// --- Floating Panel UI ---

- (NSString *)sectionLabel:(NSString *)section {
    if ([section isEqual:@"alwaysHidden"]) return [self t:@"始终隐藏"];
    if ([section isEqual:@"hidden"]) return [self t:@"隐藏"];
    return [self t:@"可见"];
}

- (void)configurePanelVisuals:(NSView *)container dark:(BOOL)dark {
    NSVisualEffectView *bg = [[NSVisualEffectView alloc] initWithFrame:container.bounds];
    bg.autoresizingMask = NSViewWidthSizable | NSViewHeightSizable;
    bg.material = NSVisualEffectMaterialPopover;
    bg.blendingMode = NSVisualEffectBlendingModeBehindWindow;
    bg.state = NSVisualEffectStateActive;
    bg.wantsLayer = YES;
    bg.layer.cornerRadius = 11;
    bg.layer.masksToBounds = YES;
    bg.layer.borderWidth = 1;
    bg.layer.borderColor = (dark ? [NSColor colorWithWhite:1 alpha:0.14] : [NSColor colorWithWhite:0 alpha:0.10]).CGColor;
    [container addSubview:bg];
}

- (BOOL)liveToggleAnchorX:(CGFloat *)outX {
    for (NSDictionary *item in self.panelItems) {
        if ([item[@"toggle"] boolValue] && [item[@"live"] boolValue] && [item[@"width"] doubleValue] > 0) {
            if (outX) *outX = [item[@"x"] doubleValue] + [item[@"width"] doubleValue] / 2.0;
            return YES;
        }
    }
    return NO;
}

- (void)positionPanel:(NSSize)size {
    NSScreen *screen = self.control.button.window.screen ?: NSScreen.mainScreen;
    NSRect sf = screen ? screen.visibleFrame : NSMakeRect(0, 0, 1440, 900);
    NSRect anchor = self.control.button.window.frame;
    if (MBUsesMenuBarAgent() && (NSIsEmptyRect(anchor) || !self.control.button.window.screen || (screen && anchor.origin.y < NSMaxY(screen.frame) - 80))) {
        CGFloat barHeight = screen ? MAX(NSStatusBar.systemStatusBar.thickness, screen.safeAreaInsets.top) : MAX(24, NSStatusBar.systemStatusBar.thickness);
        CGFloat anchorX = NSEvent.mouseLocation.x;
        [self liveToggleAnchorX:&anchorX];
        CGFloat topEdge = screen ? NSMaxY(screen.frame) : NSMaxY(sf);
        anchor = NSMakeRect(anchorX - 13, topEdge - barHeight, 26, barHeight);
    }
    CGFloat x = anchor.size.width > 0 ? NSMidX(anchor) - size.width / 2 : NSMidX(sf) - size.width / 2;
    x = MAX(NSMinX(sf) + 8, MIN(x, NSMaxX(sf) - size.width - 8));
    CGFloat topY = anchor.size.height > 0 ? NSMinY(anchor) - 6 : NSMaxY(sf) - 6;
    CGFloat y = topY - size.height;
    y = MAX(NSMinY(sf) + 8, MIN(y, NSMaxY(sf) - size.height - 8));
    [self.panel setFrame:NSMakeRect(x, y, size.width, size.height) display:YES];
}

- (void)showPanelSearch:(BOOL)search items:(NSArray<NSDictionary *> *)items notice:(NSString *)notice imageVersion:(uint64_t)imageVersion snapshotVersion:(uint64_t)snapshotVersion {
    self.searchMode = search;
    // R6-P2-08 & R7-P2-05: Distinguish initial uninitialized panel (!panelHasSnapshot) from a
    // legitimate newer empty snapshot (panelHasSnapshot && panelItems.count == 0). Once initialized,
    // never regress panel content or panelContentSnapVer when an older ShowPanel arrives.
    if (!self.panelHasSnapshot || snapshotVersion >= self.panelContentSnapVer) {
        self.panelHasSnapshot = YES;
        self.panelSnapshotVersion = MAX(self.panelSnapshotVersion, imageVersion);
        self.panelContentSnapVer = snapshotVersion;
        self.panelItems = [self mergedPanelItems:items snapshotVersion:imageVersion];
        self.panelNotice = notice ?: @"";
    }
    self.lastSearchQuery = nil;
    self.selectedSearchIndex = -1;
    self.selectedSearchID = 0;
    self.selectedSearchPID = 0;
    self.searchResultIdentities = nil;
    self.searchResultNotice = nil;
    self.overflowScrollView = nil;
    self.overflowIdentities = nil;
    self.overflowNotice = nil;
    if (!self.panel) {
        self.panel = [[MBPanel alloc] initWithContentRect:NSMakeRect(0, 0, 320, 48)
                                                styleMask:NSWindowStyleMaskBorderless | NSWindowStyleMaskNonactivatingPanel
                                                  backing:NSBackingStoreBuffered defer:NO];
        self.panel.opaque = NO;
        self.panel.backgroundColor = NSColor.clearColor;
        self.panel.hasShadow = YES;
        self.panel.level = NSPopUpMenuWindowLevel;
        self.panel.collectionBehavior = NSWindowCollectionBehaviorCanJoinAllSpaces | NSWindowCollectionBehaviorTransient;
        __weak typeof(self) weak = self;
        self.panel.onDismiss = ^{
            MBUIHost *s = weak;
            if (!s || !s.control) return;
            rockshin_menubar_ui_event("panel-dismissed", 0, 0, 0, s.lifecycleGen, 0);
        };
    }
    self.panelWindowNumber = self.panel.windowNumber;
    [self rebuildPanelContent];
    [self.panel present];
    self.panelWindowNumber = self.panel.windowNumber;
    if (search && self.searchField) {
        [self.panel makeFirstResponder:self.searchField];
    }
}

- (void)reconcilePanelItems:(NSArray<NSDictionary *> *)items notice:(NSString *)notice imageVersion:(uint64_t)imageVersion snapshotVersion:(uint64_t)snapshotVersion lifecycleGen:(uint64_t)lifecycleGen {
    if (!self.panel.presented || !self.control) return;
    if (lifecycleGen != 0 && lifecycleGen != self.lifecycleGen) return;
    if (self.panelHasSnapshot && snapshotVersion < self.panelContentSnapVer) return;
    self.panelHasSnapshot = YES;
    self.panelContentSnapVer = snapshotVersion;
    self.panelSnapshotVersion = MAX(self.panelSnapshotVersion, imageVersion);
    self.panelItems = [self mergedPanelItems:items snapshotVersion:imageVersion];
    self.panelNotice = notice ?: @"";
    if (self.searchMode) {
        [self rebuildSearchResults:self.searchField.stringValue ?: @""];
        return;
    }
    [self reconcileOverflowPanel];
}

- (void)reconcileOverflowPanel {
    NSMutableArray<NSDictionary *> *hidden = [NSMutableArray new];
    NSMutableArray<NSArray *> *nextIds = [NSMutableArray new];
    for (NSDictionary *item in self.panelItems) {
        if ([item[@"section"] isEqual:@"hidden"]) {
            [hidden addObject:item];
            [nextIds addObject:@[item[@"id"] ?: @0, item[@"pid"] ?: @0]];
        }
    }
    BOOL dark = self.panelIsDark;
    if (self.overflowScrollView && self.overflowScrollView.superview && hidden.count > 0 &&
        [nextIds isEqualToArray:self.overflowIdentities] &&
        [self.panelNotice isEqualToString:self.overflowNotice ?: @""] &&
        dark == self.overflowDark &&
        self.panelButtons.count == hidden.count) {
        for (NSUInteger i = 0; i < hidden.count; i++) {
            NSDictionary *item = hidden[i];
            MBItemButton *btn = self.panelButtons[i];
            NSImage *img = [self imageForItem:item];
            btn.toolTip = item[@"name"] ?: @"";
            [self applyImage:img itemName:item[@"name"] toButton:btn];
        }
        return;
    }
    CGFloat savedScrollX = self.overflowScrollView ? self.overflowScrollView.contentView.bounds.origin.x : 0;
    [self rebuildPanelContent];
    if (self.overflowScrollView && savedScrollX > 0) {
        NSView *doc = self.overflowScrollView.documentView;
        CGFloat maxScrollX = MAX(0, doc.frame.size.width - self.overflowScrollView.contentView.bounds.size.width);
        [self.overflowScrollView.contentView scrollToPoint:NSMakePoint(MIN(savedScrollX, maxScrollX), 0)];
        [self.overflowScrollView reflectScrolledClipView:self.overflowScrollView.contentView];
    }
}

- (void)rebuildPanelContent {
    [self.panelButtons removeAllObjects];
    BOOL dark = self.panelIsDark;
    self.panel.appearance = [NSAppearance appearanceNamed:dark ? NSAppearanceNameDarkAqua : NSAppearanceNameAqua];

    if (self.searchMode) {
        self.overflowScrollView = nil;
        self.overflowIdentities = nil;
        self.overflowNotice = nil;
        CGFloat width = 360, height = 340;
        NSView *root = [[NSView alloc] initWithFrame:NSMakeRect(0, 0, width, height)];
        [self configurePanelVisuals:root dark:dark];
        NSSearchField *field = [[NSSearchField alloc] initWithFrame:NSMakeRect(12, height - 40, width - 24, 28)];
        field.placeholderString = [self t:@"搜索菜单栏图标"];
        field.delegate = self;
        field.focusRingType = NSFocusRingTypeNone;
        [root addSubview:field];
        self.searchField = field;

        NSScrollView *scroll = [[NSScrollView alloc] initWithFrame:NSMakeRect(8, 8, width - 16, height - 56)];
        scroll.drawsBackground = NO;
        scroll.hasVerticalScroller = YES;
        NSView *doc = [[NSView alloc] initWithFrame:NSMakeRect(0, 0, width - 16, 10)];
        scroll.documentView = doc;
        [root addSubview:scroll];
        self.searchScrollView = scroll;
        self.searchResults = doc;
        self.searchResultIdentities = nil;
        self.searchResultNotice = nil;

        self.panel.contentView = root;
        [self positionPanel:NSMakeSize(width, height)];
        [self rebuildSearchResults:@""];
        return;
    }

    NSMutableArray<NSDictionary *> *hidden = [NSMutableArray new];
    NSMutableArray<NSArray *> *ids = [NSMutableArray new];
    for (NSDictionary *item in self.panelItems) {
        if ([item[@"section"] isEqual:@"hidden"]) {
            [hidden addObject:item];
            [ids addObject:@[item[@"id"] ?: @0, item[@"pid"] ?: @0]];
        }
    }
    if (!hidden.count) {
        self.overflowScrollView = nil;
        self.overflowIdentities = nil;
        self.overflowNotice = nil;
        NSString *msg = self.panelNotice.length ? self.panelNotice : [self t:@"此分区没有图标"];
        NSDictionary *attrs = @{NSFontAttributeName: [NSFont systemFontOfSize:12.5 weight:NSFontWeightMedium]};
        NSSize ts = [msg sizeWithAttributes:attrs];
        CGFloat w = MAX(180, MIN(420, ceil(ts.width) + 32)), h = 44;
        NSView *root = [[NSView alloc] initWithFrame:NSMakeRect(0, 0, w, h)];
        [self configurePanelVisuals:root dark:dark];
        NSTextField *label = [NSTextField labelWithString:msg];
        label.font = attrs[NSFontAttributeName];
        label.textColor = dark ? [NSColor colorWithWhite:1 alpha:0.86] : [NSColor colorWithWhite:0.1 alpha:0.86];
        label.alignment = NSTextAlignmentCenter;
        label.frame = NSMakeRect(12, (h - 18) / 2, w - 24, 18);
        [root addSubview:label];
        self.panel.contentView = root;
        [self positionPanel:NSMakeSize(w, h)];
        return;
    }

    CGFloat padX = 8, gap = 4, btnH = 32, x = padX;
    NSMutableArray<MBItemButton *> *buttons = [NSMutableArray new];
    for (NSDictionary *item in hidden) {
        NSImage *img = [self imageForItem:item];
        CGFloat imgW = img && img.size.width > 0 ? MIN(64, MAX(24, ceil(img.size.width * MBOverflowIconSize / MAX(1.0, img.size.height)) + 10)) : 32;
        MBItemButton *btn = [[MBItemButton alloc] initWithFrame:NSMakeRect(x, 6, imgW, btnH)];
        btn.bordered = NO;
        btn.imagePosition = img ? NSImageOnly : NSNoImage;
        btn.image = img;
        if (!img) btn.title = [[item[@"name"] ?: @"?" substringToIndex:MIN((NSUInteger)2, [item[@"name"] length])] uppercaseString];
        btn.toolTip = item[@"name"] ?: @"";
        btn.tag = [item[@"id"] integerValue];
        btn.itemPID = [item[@"pid"] intValue];
        btn.darkTheme = dark;
        btn.target = self;
        btn.action = @selector(panelItemClicked:);
        [buttons addObject:btn];
        x += imgW + gap;
    }
    CGFloat stripH = 44;
    CGFloat noticeH = self.panelNotice.length ? 24 : 0;
    CGFloat naturalW = MAX(160, x - gap + padX);
    if (self.panelNotice.length) {
        NSDictionary *nAttrs = @{NSFontAttributeName: [NSFont systemFontOfSize:11 weight:NSFontWeightMedium]};
        naturalW = MAX(naturalW, MIN(420, ceil([self.panelNotice sizeWithAttributes:nAttrs].width) + 28));
    }
    CGFloat h = stripH + noticeH;
    NSScreen *screen = self.control.button.window.screen ?: NSScreen.mainScreen;
    CGFloat maxW = screen ? MAX(160, screen.visibleFrame.size.width - 24) : 1200;
    CGFloat panelW = MIN(naturalW, maxW);
    NSView *root = [[NSView alloc] initWithFrame:NSMakeRect(0, 0, panelW, h)];
    [self configurePanelVisuals:root dark:dark];
    if (noticeH > 0) {
        NSTextField *banner = [NSTextField labelWithString:self.panelNotice];
        banner.font = [NSFont systemFontOfSize:11 weight:NSFontWeightMedium];
        banner.textColor = dark ? [NSColor colorWithSRGBRed:1 green:0.78 blue:0.42 alpha:0.95]
                                : [NSColor colorWithSRGBRed:0.72 green:0.38 blue:0.04 alpha:0.95];
        banner.alignment = NSTextAlignmentCenter;
        banner.lineBreakMode = NSLineBreakByTruncatingTail;
        banner.frame = NSMakeRect(10, stripH + 4, panelW - 20, 16);
        [root addSubview:banner];
    }
    NSScrollView *scroll = [[NSScrollView alloc] initWithFrame:NSMakeRect(0, 0, panelW, stripH)];
    scroll.drawsBackground = NO;
    scroll.borderType = NSNoBorder;
    scroll.hasHorizontalScroller = naturalW > panelW;
    scroll.hasVerticalScroller = NO;
    scroll.autohidesScrollers = YES;
    NSView *doc = [[NSView alloc] initWithFrame:NSMakeRect(0, 0, MAX(panelW, naturalW), stripH)];
    for (MBItemButton *btn in buttons) {
        [doc addSubview:btn];
        [self.panelButtons addObject:btn];
    }
    scroll.documentView = doc;
    [root addSubview:scroll];
    self.overflowScrollView = scroll;
    self.overflowIdentities = ids;
    self.overflowNotice = self.panelNotice;
    self.overflowDark = dark;
    self.panel.contentView = root;
    [self positionPanel:NSMakeSize(panelW, h)];
}

- (void)controlTextDidChange:(NSNotification *)notification {
    [self rebuildSearchResults:self.searchField.stringValue ?: @""];
    [self armRehide];
}

- (BOOL)control:(NSControl *)control textView:(NSTextView *)textView doCommandBySelector:(SEL)commandSelector {
    if (!self.panel.presented || !self.searchMode) return NO;
    if (textView.hasMarkedText) {
        [self armRehide];
        return NO;
    }
    if (commandSelector == @selector(moveDown:)) {
        if (self.searchMatches.count) {
            self.selectedSearchIndex = self.selectedSearchIndex < 0 ? 0 : (self.selectedSearchIndex + 1) % (NSInteger)self.searchMatches.count;
            [self updateSearchSelection];
        }
        [self armRehide];
        return YES;
    }
    if (commandSelector == @selector(moveUp:)) {
        if (self.searchMatches.count) {
            self.selectedSearchIndex = self.selectedSearchIndex < 0 ? (NSInteger)self.searchMatches.count - 1 : (self.selectedSearchIndex - 1 + (NSInteger)self.searchMatches.count) % (NSInteger)self.searchMatches.count;
            [self updateSearchSelection];
        }
        [self armRehide];
        return YES;
    }
    if (commandSelector == @selector(insertNewline:) || commandSelector == @selector(insertNewlineIgnoringFieldEditor:)) {
        if (self.selectedSearchIndex >= 0 && self.selectedSearchIndex < (NSInteger)self.searchMatches.count) {
            NSDictionary *item = self.searchMatches[self.selectedSearchIndex];
            [self.panel dismissSilently];
            rockshin_menubar_ui_event("panel-click", [item[@"id"] unsignedIntValue], [item[@"pid"] intValue], 1, self.lifecycleGen, 0);
        }
        return YES;
    }
    if (commandSelector == @selector(cancelOperation:)) {
        [self.panel dismiss];
        return YES;
    }
    return NO;
}

- (void)rebuildSearchResults:(NSString *)query {
    if (!self.searchResults) return;
    BOOL dark = self.panelIsDark;
    NSString *q = [query stringByTrimmingCharactersInSet:NSCharacterSet.whitespaceAndNewlineCharacterSet].lowercaseString;
    BOOL sameQuery = self.lastSearchQuery != nil && [self.lastSearchQuery isEqualToString:q];
    self.lastSearchQuery = q;
    NSMutableArray<NSDictionary *> *matches = [NSMutableArray new];
    NSMutableArray<NSArray *> *nextIds = [NSMutableArray new];
    for (NSDictionary *item in self.panelItems) {
        if ([item[@"toggle"] boolValue]) continue;
        NSString *name = item[@"name"] ?: @"";
        NSString *owner = item[@"owner"] ?: @"";
        if (!q.length || [name.lowercaseString containsString:q] || [owner.lowercaseString containsString:q]) {
            [matches addObject:item];
            [nextIds addObject:@[item[@"id"] ?: @0, item[@"pid"] ?: @0, name, owner, item[@"section"] ?: @""]];
        }
    }
    self.searchMatches = matches;
    NSInteger nextSelection = -1;
    if (sameQuery) {
        if (self.selectedSearchID != 0) {
            for (NSUInteger i = 0; i < matches.count; i++) {
                NSDictionary *item = matches[i];
                if ([item[@"id"] unsignedIntValue] == self.selectedSearchID && [item[@"pid"] intValue] == self.selectedSearchPID) {
                    nextSelection = (NSInteger)i;
                    break;
                }
            }
        }
    } else if (matches.count) {
        nextSelection = 0;
    }
    self.selectedSearchIndex = nextSelection;
    if (nextSelection >= 0 && nextSelection < (NSInteger)matches.count) {
        NSDictionary *sel = matches[nextSelection];
        self.selectedSearchID = [sel[@"id"] unsignedIntValue];
        self.selectedSearchPID = [sel[@"pid"] intValue];
    } else {
        self.selectedSearchID = 0;
        self.selectedSearchPID = 0;
    }

    // Preserve vertical scroll position when polling reconciles an unchanged result list.
    if (sameQuery && matches.count > 0 && self.searchResultIdentities &&
        [nextIds isEqualToArray:self.searchResultIdentities] &&
        [self.panelNotice isEqualToString:self.searchResultNotice ?: @""] &&
        dark == self.searchResultDark &&
        self.panelButtons.count == matches.count) {
        for (NSUInteger i = 0; i < matches.count; i++) {
            NSDictionary *item = matches[i];
            MBItemButton *btn = self.panelButtons[i];
            btn.selectedRow = (NSInteger)i == self.selectedSearchIndex;
            btn.itemTitle = item[@"name"] ?: @"";
            btn.itemSubtitle = item[@"owner"] ?: @"";
            btn.sectionTag = [self sectionLabel:item[@"section"]];
            NSImage *img = [self imageForItem:item];
            [self applyImage:img itemName:item[@"name"] toButton:btn];
        }
        return;
    }

    CGFloat savedScrollY = (sameQuery && self.searchScrollView) ? self.searchScrollView.contentView.bounds.origin.y : -1;
    [self.panelButtons removeAllObjects];
    for (NSView *v in self.searchResults.subviews.copy) [v removeFromSuperview];
    self.searchResultIdentities = nextIds;
    self.searchResultNotice = self.panelNotice ?: @"";
    self.searchResultDark = dark;

    CGFloat width = self.searchResults.frame.size.width;
    if (!matches.count) {
        self.searchResults.frame = NSMakeRect(0, 0, width, 44);
        NSString *emptyMsg = self.panelNotice.length ? self.panelNotice : [self t:@"没有匹配图标"];
        NSTextField *empty = [NSTextField labelWithString:emptyMsg];
        empty.alignment = NSTextAlignmentCenter;
        empty.textColor = self.panelNotice.length
            ? (dark ? [NSColor colorWithSRGBRed:1 green:0.78 blue:0.42 alpha:0.95] : [NSColor colorWithSRGBRed:0.72 green:0.38 blue:0.04 alpha:0.95])
            : NSColor.secondaryLabelColor;
        empty.frame = NSMakeRect(8, 12, width - 16, 20);
        [self.searchResults addSubview:empty];
        return;
    }
    CGFloat bannerH = self.panelNotice.length ? 26 : 0;
    CGFloat rowH = 40, gap = 2;
    CGFloat totalH = bannerH + matches.count * (rowH + gap) + 4;
    self.searchResults.frame = NSMakeRect(0, 0, width, totalH);
    if (bannerH > 0) {
        NSTextField *banner = [NSTextField labelWithString:self.panelNotice];
        banner.font = [NSFont systemFontOfSize:11 weight:NSFontWeightMedium];
        banner.textColor = dark ? [NSColor colorWithSRGBRed:1 green:0.78 blue:0.42 alpha:0.95]
                                : [NSColor colorWithSRGBRed:0.72 green:0.38 blue:0.04 alpha:0.95];
        banner.alignment = NSTextAlignmentCenter;
        banner.lineBreakMode = NSLineBreakByTruncatingTail;
        banner.frame = NSMakeRect(6, totalH - bannerH + 4, width - 12, 16);
        [self.searchResults addSubview:banner];
    }
    CGFloat rowsTop = totalH - bannerH;
    for (NSUInteger i = 0; i < matches.count; i++) {
        NSDictionary *item = matches[i];
        CGFloat y = rowsTop - (i + 1) * (rowH + gap);
        MBItemButton *btn = [[MBItemButton alloc] initWithFrame:NSMakeRect(2, y, width - 4, rowH)];
        btn.bordered = NO;
        btn.searchRow = YES;
        btn.selectedRow = (NSInteger)i == self.selectedSearchIndex;
        btn.darkTheme = dark;
        btn.image = [self imageForItem:item];
        btn.itemTitle = item[@"name"] ?: @"";
        btn.itemSubtitle = item[@"owner"] ?: @"";
        btn.sectionTag = [self sectionLabel:item[@"section"]];
        btn.tag = [item[@"id"] integerValue];
        btn.itemPID = [item[@"pid"] intValue];
        btn.target = self;
        btn.action = @selector(panelItemClicked:);
        [self.searchResults addSubview:btn];
        [self.panelButtons addObject:btn];
    }
    if (sameQuery && savedScrollY >= 0 && self.searchScrollView) {
        CGFloat maxScrollY = MAX(0, totalH - self.searchScrollView.contentView.bounds.size.height);
        [self.searchScrollView.contentView scrollToPoint:NSMakePoint(0, MIN(savedScrollY, maxScrollY))];
        [self.searchScrollView reflectScrolledClipView:self.searchScrollView.contentView];
    } else if (self.selectedSearchIndex >= 0 && self.selectedSearchIndex < (NSInteger)self.panelButtons.count) {
        MBItemButton *selBtn = self.panelButtons[self.selectedSearchIndex];
        [selBtn scrollRectToVisible:selBtn.bounds];
    }
}

- (void)updateSearchSelection {
    if (self.selectedSearchIndex >= 0 && self.selectedSearchIndex < (NSInteger)self.searchMatches.count) {
        NSDictionary *sel = self.searchMatches[self.selectedSearchIndex];
        self.selectedSearchID = [sel[@"id"] unsignedIntValue];
        self.selectedSearchPID = [sel[@"pid"] intValue];
    }
    for (NSUInteger i = 0; i < self.panelButtons.count; i++) {
        MBItemButton *btn = self.panelButtons[i];
        BOOL sel = (NSInteger)i == self.selectedSearchIndex;
        btn.selectedRow = sel;
        btn.needsDisplay = YES;
        if (sel) {
            [btn scrollRectToVisible:btn.bounds];
        }
    }
}

- (void)panelItemClicked:(MBItemButton *)sender {
    uint32_t wid = (uint32_t)sender.tag;
    pid_t pid = sender.itemPID;
    BOOL openMenu = self.searchMode;
    // The engine dismisses the panel once the item is found; a vanished item reconciles the open panel.
    rockshin_menubar_ui_event("panel-click", wid, pid, openMenu ? 1 : 0, self.lifecycleGen, 0);
}

@end

// --- C Entry Points Implemented by panel_darwin.m ---

char *rockshin_mb_capabilities(void) {
    @autoreleasepool {
        NSDictionary *caps = MBMain(^id {
            MBUIHost *host = [MBUIHost shared];
            return @{
                @"supported": @YES,
                @"agentLayout": MBJSONBool(MBUsesMenuBarAgent()),
                @"macOS26": MBJSONBool(MBIsMacOS26()),
                @"accessibility": MBJSONBool(AXIsProcessTrusted()),
                @"screenRecording": MBJSONBool(CGPreflightScreenCaptureAccess()),
                @"iceRunning": MBJSONBool(MBIceRunning()),
                @"barDark": MBJSONBool(host.panelIsDark),
                @"panelVisible": MBJSONBool(host.panelPresented),
                @"controlActive": MBJSONBool(host.control != nil),
                @"alwaysDividerActive": MBJSONBool(host.always != nil),
                @"ownPID": @(getpid()),
                @"ownBundleID": NSBundle.mainBundle.bundleIdentifier ?: @"",
                @"duplicateCopyConflict": MBJSONBool(MBDuplicateCopyConflict()),
                @"togglePNG": MBControlPNG(host.panelIsDark),
            };
        });
        return MBJSONCString(caps);
    }
}

char *rockshin_mb_apply_ui(const char *jsonPayload, uint64_t lifecycleGen, uint64_t uiGen) {
    @autoreleasepool {
        NSDictionary *payload = MBParseJSONCString(jsonPayload);
        if (![payload isKindOfClass:NSDictionary.class]) return strdup("invalid payload");
        NSString *err = MBMain(^id {
            MBUIHost *host = [MBUIHost shared];
            if (lifecycleGen < host.lifecycleGen) return @"stale lifecycle";
            if (lifecycleGen == host.lifecycleGen && uiGen < host.uiGeneration) return @"stale ui generation";
            host.lifecycleGen = lifecycleGen;
            host.uiGeneration = uiGen;
            [host applyUI:payload[@"settings"] strings:payload[@"strings"]];
            MBSetInputGate(lifecycleGen, host.control != nil);
            if (host.control != nil) {
                pthread_mutex_lock(&MBInputGateMutex);
                if (lifecycleGen >= MBCaptureLifecycleFloor) {
                    MBCaptureLifecycleFloor = lifecycleGen;
                    MBCaptureStopped = NO;
                }
                pthread_mutex_unlock(&MBInputGateMutex);
            }
            return nil;
        });
        return err.length ? strdup(err.UTF8String) : NULL;
    }
}

int rockshin_mb_stop_ui(uint64_t lifecycleGen, int drainTimeoutMs) {
    @autoreleasepool {
        // R8-P1-02, R8-P2-02 & R11-P2-2: Monotonically disable native synthetic input gate, advance
        // capture floor ONLY for current/newer lifecycles, and drain any already-admitted background
        // AX press / capture / gesture ops BEFORE tearing down UI. If drainTimeoutMs >= 0 expires
        // while an op is still active, return 0 without tearing down UI!
        pthread_mutex_lock(&MBInputGateMutex);
        if (lifecycleGen >= MBInputGateLifecycle) {
            MBInputGateLifecycle = lifecycleGen;
            MBInputGateActive = NO;
            MBInputGateRestoreToken = 0;
        }
        if (lifecycleGen >= MBCaptureLifecycleFloor) {
            MBCaptureLifecycleFloor = lifecycleGen;
            MBCaptureStopped = YES;
        }
        pthread_mutex_unlock(&MBInputGateMutex);
        if (!rockshin_mb_drain_ops(drainTimeoutMs)) {
            return 0;
        }
        MBMain(^id {
            MBUIHost *host = [MBUIHost shared];
            if (lifecycleGen < host.lifecycleGen) return nil;
            host.lifecycleGen = lifecycleGen;
            host.uiGeneration = 0;
            MBSetInputGate(lifecycleGen, NO);
            [host setMenusHidden:NO];
            [host stopUI];
            return nil;
        });
        return 1;
    }
}

void rockshin_mb_localize_ui(const char *jsonStrings) {
    @autoreleasepool {
        NSDictionary *strings = MBParseJSONCString(jsonStrings);
        if (![strings isKindOfClass:NSDictionary.class]) return;
        MBMain(^id {
            [[MBUIHost shared] localizeUI:strings];
            return nil;
        });
    }
}

char *rockshin_mb_request_permission(const char *permissionCStr) {
    @autoreleasepool {
        NSString *perm = [NSString stringWithUTF8String:permissionCStr ?: ""];
        NSString *err = MBMain(^id {
            if ([perm isEqual:@"accessibility"]) {
                NSDictionary *opts = @{(__bridge NSString *)kAXTrustedCheckOptionPrompt: @YES};
                if (!AXIsProcessTrustedWithOptions((__bridge CFDictionaryRef)opts)) {
                    NSURL *url = [NSURL URLWithString:@"x-apple.systempreferences:com.apple.preference.security?Privacy_Accessibility"];
                    if (url && ![NSWorkspace.sharedWorkspace openURL:url]) {
                        return [[MBUIHost shared] t:@"无法打开辅助功能设置，请在系统设置的隐私与安全性中打开。"];
                    }
                }
            } else if ([perm isEqual:@"screenRecording"]) {
                if (!CGPreflightScreenCaptureAccess()) {
                    CGRequestScreenCaptureAccess();
                    NSURL *url = [NSURL URLWithString:@"x-apple.systempreferences:com.apple.preference.security?Privacy_ScreenCapture"];
                    if (url) [NSWorkspace.sharedWorkspace openURL:url];
                }
            }
            return nil;
        });
        return err.length ? strdup(err.UTF8String) : NULL;
    }
}

void rockshin_mb_set_menus_hidden(int hidden, uint64_t lifecycleGen, uint64_t uiGen) {
    @autoreleasepool {
        MBMain(^id {
            [[MBUIHost shared] setMenusHidden:hidden != 0 lifecycleGen:lifecycleGen uiGen:uiGen];
            return nil;
        });
    }
}

void rockshin_mb_collapse_ui(uint64_t lifecycleGen, uint64_t uiGen) {
    @autoreleasepool {
        MBMain(^id {
            MBUIHost *host = [MBUIHost shared];
            if (![host acceptInteractionLifecycle:lifecycleGen uiGen:uiGen requireControl:NO]) return nil;
            [host.panel dismissSilently];
            [host cancelRehide];
            [host setMenusHidden:NO];
            if (host.control) {
                [host setDividerExpanded:NO showingAll:NO];
            }
            return nil;
        });
    }
}

void rockshin_mb_show_panel(int search, const char *jsonItems, const char *noticeCStr, uint64_t imageVersion, uint64_t snapshotVersion, uint64_t lifecycleGen, uint64_t uiGen) {
    @autoreleasepool {
        NSArray *items = MBParseJSONCString(jsonItems);
        NSString *notice = noticeCStr ? [NSString stringWithUTF8String:noticeCStr] : @"";
        MBMain(^id {
            MBUIHost *host = [MBUIHost shared];
            if (![host acceptInteractionLifecycle:lifecycleGen uiGen:uiGen requireControl:YES]) return nil;
            [host showPanelSearch:search != 0 items:items notice:notice imageVersion:imageVersion snapshotVersion:snapshotVersion];
            return nil;
        });
    }
}

void rockshin_mb_reconcile_panel(const char *jsonItems, const char *noticeCStr, uint64_t imageVersion, uint64_t snapshotVersion, uint64_t lifecycleGen) {
    @autoreleasepool {
        NSArray *items = MBParseJSONCString(jsonItems);
        NSString *notice = noticeCStr ? [NSString stringWithUTF8String:noticeCStr] : @"";
        MBMain(^id {
            [[MBUIHost shared] reconcilePanelItems:items notice:notice imageVersion:imageVersion snapshotVersion:snapshotVersion lifecycleGen:lifecycleGen];
            return nil;
        });
    }
}

// Seeds the storage tray's first-run position before MyGo creates it; AppKit owns later user ordering.
void rockshin_mb_seed_storage_item_position(void) {
    @autoreleasepool {
        NSUserDefaults *defaults = NSUserDefaults.standardUserDefaults;
        NSString *key = @"NSStatusItem Preferred Position rockshinops.storage";
        if (![defaults objectForKey:key]) [defaults setInteger:1 forKey:key];
    }
}

void rockshin_mb_dismiss_panel(uint64_t lifecycleGen, uint64_t uiGen) {
    @autoreleasepool {
        MBMain(^id {
            MBUIHost *host = [MBUIHost shared];
            if (![host acceptInteractionLifecycle:lifecycleGen uiGen:uiGen requireControl:NO]) return nil;
            [host.panel dismissSilently];
            return nil;
        });
    }
}

void rockshin_mb_arm_rehide(uint64_t lifecycleGen, uint64_t uiGen) {
    @autoreleasepool {
        MBMain(^id {
            MBUIHost *host = [MBUIHost shared];
            if (![host acceptInteractionLifecycle:lifecycleGen uiGen:uiGen requireControl:YES]) return nil;
            [host armRehide];
            return nil;
        });
    }
}

void rockshin_mb_cancel_rehide(uint64_t lifecycleGen, uint64_t uiGen) {
    @autoreleasepool {
        MBMain(^id {
            MBUIHost *host = [MBUIHost shared];
            if (![host acceptInteractionLifecycle:lifecycleGen uiGen:uiGen requireControl:NO]) return nil;
            [host cancelRehide];
            return nil;
        });
    }
}

void rockshin_mb_schedule_temp_check(double intervalSec, uint64_t lifecycleGen, uint64_t tempToken) {
    @autoreleasepool {
        MBMain(^id {
            MBUIHost *host = [MBUIHost shared];
            if (!host.control || (lifecycleGen != 0 && host.lifecycleGen != lifecycleGen)) return nil;
            [host scheduleTempCheck:intervalSec tempToken:tempToken];
            return nil;
        });
    }
}

void rockshin_mb_cancel_temp_check(uint64_t tempToken) {
    @autoreleasepool {
        MBMain(^id {
            [[MBUIHost shared] cancelTempCheck:tempToken];
            return nil;
        });
    }
}

void rockshin_mb_set_toggle_tooltip(const char *tipCStr) {
    @autoreleasepool {
        NSString *tip = tipCStr ? [NSString stringWithUTF8String:tipCStr] : @"";
        MBMain(^id {
            [MBUIHost shared].control.button.toolTip = tip;
            return nil;
        });
    }
}

void rockshin_mb_show_alert(const char *messageCStr, uint64_t lifecycleGen) {
    @autoreleasepool {
        NSString *msg = messageCStr ? [NSString stringWithUTF8String:messageCStr] : @"";
        dispatch_async(dispatch_get_main_queue(), ^{
            MBUIHost *host = [MBUIHost shared];
            if (!host.control || (lifecycleGen != 0 && host.lifecycleGen != lifecycleGen)) return;
            [host showAlert:msg];
        });
    }
}

int rockshin_mb_pressed_mouse_buttons(void) {
    return NSEvent.pressedMouseButtons != 0 ? 1 : 0;
}

char *rockshin_mb_visible_window_ids(int pid) {
    @autoreleasepool {
        NSMutableArray *ids = [NSMutableArray new];
        for (NSDictionary *w in MBOnscreenWindows()) {
            if ([w[(__bridge NSString *)kCGWindowOwnerPID] intValue] != pid) continue;
            NSNumber *num = w[(__bridge NSString *)kCGWindowNumber];
            if (num) [ids addObject:num];
        }
        return MBJSONCString(ids);
    }
}

int rockshin_mb_temp_menu_visible(int ownerPID, double x, double y, double w, double h, const char *jsonBaseline, int unknownPID, int agentMode) {
    @autoreleasepool {
        if (!ownerPID) return 0;
        CGRect anchor = CGRectMake(x, y, w, h);
        NSArray *baselineArr = MBParseJSONCString(jsonBaseline);
        NSSet *baseline = [NSSet setWithArray:[baselineArr isKindOfClass:NSArray.class] ? baselineArr : @[]];
        BOOL active = NSWorkspace.sharedWorkspace.frontmostApplication.processIdentifier == ownerPID;
        for (NSDictionary *win in MBOnscreenWindows()) {
            NSInteger layer = [win[(__bridge NSString *)kCGWindowLayer] integerValue];
            if ([win[(__bridge NSString *)kCGWindowOwnerPID] intValue] != ownerPID ||
                layer == NSStatusWindowLevel ||
                [baseline containsObject:win[(__bridge NSString *)kCGWindowNumber]]) continue;
            if (layer == NSPopUpMenuWindowLevel) return 1;
            if (unknownPID && layer > NSNormalWindowLevel) return 1;
            // A normal document or unrelated floating window opened by the app should not pin its icon indefinitely.
            CGRect frame = MBRect(win);
            if ((active || agentMode) && !CGRectIsEmpty(anchor) && layer > NSNormalWindowLevel &&
                CGRectGetMaxX(frame) >= CGRectGetMinX(anchor) &&
                CGRectGetMinX(frame) <= CGRectGetMaxX(anchor) &&
                fabs(CGRectGetMinY(frame) - CGRectGetMaxY(anchor)) <= anchor.size.height) {
                return 1;
            }
        }
        return 0;
    }
}

void rockshin_mb_update_panel_button_image(unsigned int wid, int pid, const char *dataURLCStr, uint64_t version, uint64_t lifecycleGen) {
    @autoreleasepool {
        if (!MBCaptureAllowed(lifecycleGen)) return;
        NSString *url = dataURLCStr ? [NSString stringWithUTF8String:dataURLCStr] : @"";
        dispatch_async(dispatch_get_main_queue(), ^{
            MBUIHost *host = [MBUIHost shared];
            // R7-P2-04 & R8-P2-02: Reject queued async image updates once lifecycle has stopped (including
            // during deferred temporary-restore handoff while host.control is still alive) or advanced.
            if (!MBCaptureAllowed(lifecycleGen)) return;
            if (lifecycleGen != 0 && (lifecycleGen != host.lifecycleGen || !host.control)) return;
            [host updatePanelButtonImageForID:wid pid:pid dataURL:url version:version];
        });
    }
}

void rockshin_mb_prune_cached_images(const char *jsonIdentities, uint64_t pruneVersion) {
    @autoreleasepool {
        NSArray *idents = MBParseJSONCString(jsonIdentities);
        if (![idents isKindOfClass:NSArray.class]) return;
        // R6-P2-09: Serialize prune on the main queue with updatePanelButtonImageForID / reconcilePanelItems
        // so prune and AppKit panelItems/button mutations never interleave across threads.
        dispatch_async(dispatch_get_main_queue(), ^{
            [[MBUIHost shared] pruneCachedImages:idents version:pruneVersion];
        });
    }
}

char *rockshin_mb_load_layout(void) {
    @autoreleasepool {
        NSDictionary *savedSec = [NSUserDefaults.standardUserDefaults dictionaryForKey:MBSections27Key];
        NSArray *savedOrder = [NSUserDefaults.standardUserDefaults arrayForKey:MBOrder27Key];
        return MBJSONCString(@{
            @"sections": [savedSec isKindOfClass:NSDictionary.class] ? savedSec : @{},
            @"order": [savedOrder isKindOfClass:NSArray.class] ? savedOrder : @[],
        });
    }
}

void rockshin_mb_save_layout(const char *jsonLayout) {
    @autoreleasepool {
        NSDictionary *layout = MBParseJSONCString(jsonLayout);
        if (![layout isKindOfClass:NSDictionary.class]) return;
        NSDictionary *sec = layout[@"sections"];
        NSArray *order = layout[@"order"];
        if ([sec isKindOfClass:NSDictionary.class]) {
            [NSUserDefaults.standardUserDefaults setObject:sec forKey:MBSections27Key];
        }
        if ([order isKindOfClass:NSArray.class]) {
            [NSUserDefaults.standardUserDefaults setObject:order forKey:MBOrder27Key];
        }
    }
}

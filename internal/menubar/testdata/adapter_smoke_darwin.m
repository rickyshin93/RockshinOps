#import <Cocoa/Cocoa.h>
#import <ApplicationServices/ApplicationServices.h>
#import "../platform_darwin.h"
#import "../events_darwin.h"

// Stub Go-exported symbols for standalone Obj-C adapter smoke verification.
static NSMutableArray<NSString *> *recordedUIEvents;
void rockshin_menubar_action(char *action) { (void)action; }
void rockshin_menubar_ui_event(char *kind, unsigned int wid, int pid, int openMenu, uint64_t lifecycleGen, uint64_t actionGen) {
    if (!recordedUIEvents) recordedUIEvents = [NSMutableArray new];
    [recordedUIEvents addObject:[NSString stringWithFormat:@"%s:%u:%d:%d:%llu:%llu", kind ?: "", wid, pid, openMenu, lifecycleGen, actionGen]];
}
void rockshin_menubar_assessment_result(uint64_t generation, int ok) {
    (void)generation; (void)ok;
}

static dispatch_semaphore_t testBarrierEntered = nil;
static dispatch_semaphore_t testBarrierRelease = nil;
static int testAXPressCount = 0;
static int testCaptureCount = 0;
static BOOL testBarrierTimedOut = NO;

static BOOL testBlockingAXPressHook(uint64_t handle) {
    (void)handle;
    testAXPressCount++;
    if (testBarrierEntered) dispatch_semaphore_signal(testBarrierEntered);
    if (testBarrierRelease && dispatch_semaphore_wait(testBarrierRelease, dispatch_time(DISPATCH_TIME_NOW, 5 * NSEC_PER_SEC)) != 0) {
        testBarrierTimedOut = YES;
    }
    return YES;
}

static CGImageRef testBlockingCaptureHook(unsigned int wid, CGRect rect) {
    (void)wid; (void)rect;
    testCaptureCount++;
    if (testBarrierEntered) dispatch_semaphore_signal(testBarrierEntered);
    if (testBarrierRelease && dispatch_semaphore_wait(testBarrierRelease, dispatch_time(DISPATCH_TIME_NOW, 5 * NSEC_PER_SEC)) != 0) {
        testBarrierTimedOut = YES;
    }
    return NULL;
}

static NSMutableArray<NSString *> *recordedInputEvents;
static NSMutableArray<NSString *> *orderedBarrierLog;
static uint64_t stopLifecycleOnDown = 0;
static const char *stopLifecycleOnKind = NULL;
static CGEventType stopLifecycleOnType = kCGEventLeftMouseDown;
static BOOL testReentrantStopOnDown = NO;
static int testReentrantStopResult = -1;
static dispatch_semaphore_t testDragPauseEntered = nil;
static dispatch_semaphore_t testDragPauseRelease = nil;
static void smokeInputSink(const char *kind, CGEventType type, CGPoint point, pid_t pid, BOOL compensating) {
    if (!recordedInputEvents) recordedInputEvents = [NSMutableArray new];
    [recordedInputEvents addObject:[NSString stringWithFormat:@"%s:%u:%.0f,%.0f:%d:%d",
        kind ?: "", (unsigned)type, point.x, point.y, (int)pid, compensating ? 1 : 0]];
    if (orderedBarrierLog && compensating) {
        @synchronized(orderedBarrierLog) {
            [orderedBarrierLog addObject:@"compensating-up"];
        }
    }
    if (testReentrantStopOnDown && type == kCGEventLeftMouseDown && !compensating) {
        testReentrantStopOnDown = NO;
        // R11-P2-1: Same-thread reentrant rockshin_mb_stop_ui MUST return 0 immediately (no self-deadlock AND no premature teardown!).
        testReentrantStopResult = rockshin_mb_stop_ui(stopLifecycleOnDown, -1);
        stopLifecycleOnDown = 0;
        return;
    }
    if (testDragPauseEntered && type == kCGEventLeftMouseDown && !compensating) {
        dispatch_semaphore_t entered = testDragPauseEntered;
        dispatch_semaphore_t release = testDragPauseRelease;
        testDragPauseEntered = nil;
        testDragPauseRelease = nil;
        if (orderedBarrierLog) {
            @synchronized(orderedBarrierLog) { [orderedBarrierLog addObject:@"drag-down"]; }
        }
        dispatch_semaphore_signal(entered);
        if (release && dispatch_semaphore_wait(release, dispatch_time(DISPATCH_TIME_NOW, 5 * NSEC_PER_SEC)) != 0) {
            testBarrierTimedOut = YES;
        }
        return;
    }
    if (stopLifecycleOnDown != 0 && type == stopLifecycleOnType && !compensating &&
        (!stopLifecycleOnKind || (kind && strcmp(kind, stopLifecycleOnKind) == 0))) {
        uint64_t nextGen = stopLifecycleOnDown;
        stopLifecycleOnDown = 0;
        stopLifecycleOnKind = NULL;
        stopLifecycleOnType = kCGEventLeftMouseDown;
        // Production mid-gesture revocation uses non-blocking rockshin_mb_revoke_input (StopUI waits for op exit).
        rockshin_mb_revoke_input(nextGen, 0, 1);
    }
}

@interface MBItemButton : NSButton
@property NSString *sectionTag;
@property NSString *itemTitle;
@property NSString *itemSubtitle;
@property pid_t itemPID;
@end

@interface MBUIHost (SmokeTestAccess)
+ (instancetype)shared;
- (NSMenu *)contextMenu;
- (void)setMenusHidden:(BOOL)hidden;
- (void)setMenusHidden:(BOOL)hidden lifecycleGen:(uint64_t)lifecycleGen uiGen:(uint64_t)uiGen;
- (void)rebuildSearchResults:(NSString *)query;
- (void)reconcileOverflowPanel;
- (void)applyImage:(NSImage *)img itemName:(NSString *)name toButton:(MBItemButton *)btn;
- (void)localizeUI:(NSDictionary *)strings;
- (BOOL)liveToggleAnchorX:(CGFloat *)outX;
- (void)positionPanel:(NSSize)size;
- (BOOL)control:(NSControl *)control textView:(NSTextView *)textView doCommandBySelector:(SEL)commandSelector;
- (void)updatePanelButtonImageForID:(uint32_t)wid pid:(pid_t)pid dataURL:(NSString *)dataURL version:(uint64_t)version;
- (NSArray<NSDictionary *> *)mergedPanelItems:(NSArray<NSDictionary *> *)items snapshotVersion:(uint64_t)snapshotVersion;
- (NSImage *)cachedImageForID:(uint32_t)wid pid:(pid_t)pid;
- (NSImage *)imageForItem:(NSDictionary *)item;
- (void)showPanelSearch:(BOOL)search items:(NSArray<NSDictionary *> *)items notice:(NSString *)notice imageVersion:(uint64_t)imageVersion snapshotVersion:(uint64_t)snapshotVersion;
- (void)pruneCachedImages:(NSArray<NSDictionary *> *)identities version:(uint64_t)pruneVersion;
@property(readwrite) id control;
@property(readwrite) NSDictionary *settings;
@property(readwrite) NSDictionary *strings;
@property NSTimer *rehideTimer;
@property NSTimer *revealTimer;
@property uint64_t revealTempToken;
@property NSMutableDictionary<NSArray *, NSNumber *> *panelImageVersions;
@property uint64_t panelImageTombstoneFloor;
@property uint64_t panelSnapshotVersion;
@property uint64_t panelContentSnapVer;
@property BOOL panelHasSnapshot;
@property NSScrollView *searchScrollView;
@property NSView *searchResults;
@property NSScrollView *overflowScrollView;
@property NSArray<NSArray *> *overflowIdentities;
@property NSString *overflowNotice;
@property BOOL overflowDark;
@property NSMutableArray<MBItemButton *> *panelButtons;
@property uint64_t lifecycleGen;
@property uint64_t uiGeneration;
@property NSArray<NSDictionary *> *panelItems;
@property NSArray<NSDictionary *> *searchMatches;
@property NSInteger selectedSearchIndex;
@property uint32_t selectedSearchID;
@property pid_t selectedSearchPID;
@property NSString *lastSearchQuery;
@property NSString *panelNotice;
@property BOOL searchMode;
@property id panel;
@property BOOL menusHidden;
@end

@interface MBStubTextView : NSTextView
@property BOOL stubMarkedText;
@end

@implementation MBStubTextView
- (BOOL)hasMarkedText { return self.stubMarkedText; }
@end

@interface MBStubPresentedPanel : NSObject
@property BOOL presented;
@property NSInteger dismissCalls;
@property NSInteger silentDismissCalls;
@property NSInteger windowNumber;
@property(copy) void (^onDismiss)(void);
@property NSRect frame;
@property NSAppearance *appearance;
@property NSView *contentView;
- (void)present;
- (void)dismiss;
- (void)dismissSilently;
- (void)setFrame:(NSRect)frameRect display:(BOOL)flag;
- (BOOL)makeFirstResponder:(NSResponder *)responder;
@end

@implementation MBStubPresentedPanel
- (void)present { self.presented = YES; }
- (void)dismiss {
    if (!self.presented) return;
    self.dismissCalls++;
    self.presented = NO;
    if (self.onDismiss) self.onDismiss();
}
- (void)dismissSilently {
    if (!self.presented) return;
    self.silentDismissCalls++;
    self.presented = NO;
}
- (void)setFrame:(NSRect)frameRect display:(BOOL)flag { (void)flag; self.frame = frameRect; }
- (BOOL)makeFirstResponder:(NSResponder *)responder { (void)responder; return YES; }
@end

static NSInteger smokeActivatorCalls = 0;
static NSInteger smokeInvalidatorCalls = 0;
static BOOL smokeActivatorFail = NO;
static void smokeFakeActivator(NSArray<NSString *> *sysIDs, NSArray<NSString *> *bundles, MBAssessmentCompleteBlock completion) {
    (void)sysIDs; (void)bundles;
    smokeActivatorCalls++;
    BOOL failNow = smokeActivatorFail;
    id token = [NSString stringWithFormat:@"fake-assertion-%ld", (long)smokeActivatorCalls];
    dispatch_async(dispatch_get_global_queue(QOS_CLASS_USER_INITIATED, 0), ^{
        if (failNow) {
            completion(nil, [NSError errorWithDomain:@"SmokeTest" code:1 userInfo:nil]);
        } else {
            completion(token, nil);
        }
    });
}
static void smokeFakeInvalidator(id assertion) {
    (void)assertion;
    smokeInvalidatorCalls++;
}

@interface MBStubControlButton : NSObject
@property NSWindow *window;
@property NSString *toolTip;
@property NSAppearance *effectiveAppearance;
@end
@implementation MBStubControlButton
@end

@interface MBStubControlItem : NSObject
@property MBStubControlButton *button;
@property NSString *autosaveName;
@property(getter=isVisible) BOOL visible;
@end
@implementation MBStubControlItem
- (instancetype)init { self = [super init]; _button = [MBStubControlButton new]; return self; }
@end

@interface MBStubRunningApp : NSObject
@property NSURL *bundleURL;
@property NSImage *icon;
@end
@implementation MBStubRunningApp
@end

static void fail(NSString *msg) {
    fprintf(stderr, "FAIL: %s\n", msg.UTF8String);
    exit(1);
}

static CGImageRef makeSyntheticMenuBarImage(size_t w, size_t h, BOOL colorful) {
    CGColorSpaceRef cs = CGColorSpaceCreateDeviceRGB();
    uint8_t *buf = (uint8_t *)calloc(w * h, 4);
    for (size_t y = 0; y < h; y++) {
        for (size_t x = 0; x < w; x++) {
            uint8_t *p = &buf[(y * w + x) * 4];
            // Frosted light-gray backdrop gradient (220 -> 208).
            uint8_t bg = (uint8_t)(220 - (12 * y) / MAX((size_t)1, h - 1));
            p[0] = bg; p[1] = bg; p[2] = bg; p[3] = 255;
            if (x >= w / 4 && x < (3 * w) / 4 && y >= h / 4 && y < (3 * h) / 4) {
                if (colorful) {
                    p[0] = 230; p[1] = 40; p[2] = 40; p[3] = 255;
                } else {
                    p[0] = 20; p[1] = 20; p[2] = 20; p[3] = 255;
                }
            }
        }
    }
    CGContextRef ctx = CGBitmapContextCreate(buf, w, h, 8, w * 4, cs,
        (CGBitmapInfo)kCGImageAlphaPremultipliedLast | kCGBitmapByteOrder32Big);
    CGImageRef img = CGBitmapContextCreateImage(ctx);
    CGContextRelease(ctx);
    CGColorSpaceRelease(cs);
    free(buf);
    return img;
}

static uint8_t alphaAt(CGImageRef img, size_t x, size_t y) {
    size_t w = CGImageGetWidth(img), h = CGImageGetHeight(img);
    uint8_t *buf = (uint8_t *)calloc(w * h, 4);
    CGColorSpaceRef cs = CGColorSpaceCreateDeviceRGB();
    CGContextRef ctx = CGBitmapContextCreate(buf, w, h, 8, w * 4, cs,
        (CGBitmapInfo)kCGImageAlphaPremultipliedLast | kCGBitmapByteOrder32Big);
    CGContextDrawImage(ctx, CGRectMake(0, 0, w, h), img);
    uint8_t a = buf[(y * w + x) * 4 + 3];
    CGContextRelease(ctx);
    CGColorSpaceRelease(cs);
    free(buf);
    return a;
}

static void checkApplicationIcon(CGImageRef artwork) {
    MBStubRunningApp *app = [MBStubRunningApp new];
    app.icon = MBControlImage();
    if (MBApplicationIcon((id)app) != app.icon) fail(@"missing bundle should use the system icon");

    // The Go harness builds this executable in t.TempDir().
    NSURL *dir = [NSURL fileURLWithPath:NSProcessInfo.processInfo.arguments.firstObject.stringByDeletingLastPathComponent];
    app.bundleURL = [dir URLByAppendingPathComponent:@"IconFixture.app"];
    NSURL *contents = [app.bundleURL URLByAppendingPathComponent:@"Contents"];
    NSURL *resources = [contents URLByAppendingPathComponent:@"Resources"];
    NSDictionary *info = @{@"CFBundleIconFile": @"Original.png"};
    NSBitmapImageRep *rep = [[NSBitmapImageRep alloc] initWithCGImage:artwork];
    NSData *png = [rep representationUsingType:NSBitmapImageFileTypePNG properties:@{}];
    if (![NSFileManager.defaultManager createDirectoryAtURL:resources withIntermediateDirectories:YES attributes:nil error:nil] ||
        ![info writeToURL:[contents URLByAppendingPathComponent:@"Info.plist"] atomically:YES] ||
        ![png writeToURL:[resources URLByAppendingPathComponent:@"Original.png"] atomically:YES]) {
        fail(@"could not create application icon fixture");
    }
    NSImage *icon = MBApplicationIcon((id)app);
    CGImageRef loaded = [icon CGImageForProposedRect:NULL context:nil hints:nil];
    if (icon == app.icon || !loaded || CGImageGetWidth(loaded) != 32 || CGImageGetHeight(loaded) != 32 ||
        alphaAt(loaded, 0, 0) != 0 || alphaAt(loaded, 16, 16) < 200) {
        fail(@"expected original transparent bundle artwork instead of system icon");
    }
}

static void checkPreview(NSString *url, BOOL dark, NSInteger width) {
    NSData *data = [[NSData alloc] initWithBase64EncodedString:[url componentsSeparatedByString:@","].lastObject options:0];
    NSBitmapImageRep *rep = [NSBitmapImageRep imageRepWithData:data];
    if (rep.pixelsWide != width || [rep colorAtX:0 y:0].alphaComponent > 0) fail(@"invalid preview size or background");
    BOOL visible = NO;
    for (NSInteger y = 0; y < rep.pixelsHigh; y++) {
        for (NSInteger x = 0; x < rep.pixelsWide; x++) {
            NSColor *pixel = [[rep colorAtX:x y:y] colorUsingColorSpace:NSColorSpace.deviceRGBColorSpace];
            if (pixel.alphaComponent < 0.75) continue;
            if (dark ? pixel.redComponent < 0.9 : pixel.redComponent > 0.2) fail(@"wrong preview contrast");
            visible = YES;
        }
    }
    if (!visible) fail(@"preview has no visible glyph");
}

int main(void) {
    @autoreleasepool {
        [NSApplication sharedApplication];
        // Prohibited policy guarantees this headless smoke test NEVER steals desktop focus or Dock presence.
        [NSApp setActivationPolicy:NSApplicationActivationPolicyProhibited];

        // 1. Control icon + PNG encoder contract.
        if (!MBControlImage()) fail(@"MBControlImage returned nil");
        NSString *ctrlPNG = MBControlPNG(NO);
        if (![ctrlPNG hasPrefix:@"data:image/png;base64,"] || ctrlPNG.length < 40) {
            fail(@"MBControlPNG did not produce a valid PNG data URL");
        }

        checkPreview(ctrlPNG, NO, 44);
        checkPreview(MBControlPNG(YES), YES, 44);

        // 2. Backdrop stripping & capture trimming contract (monochrome + colorful).
        CGImageRef mono = makeSyntheticMenuBarImage(32, 32, NO);
        CGImageRef monoClean = MBStripMenuBarBackground(mono, NO, NO);
        if (!monoClean) fail(@"MBStripMenuBarBackground(mono) returned NULL");
        if (alphaAt(monoClean, 0, 0) != 0) fail(@"expected monochrome backdrop corner stripped to alpha=0");
        if (alphaAt(monoClean, 16, 16) < 180) fail(@"expected monochrome glyph center preserved");
        NSImage *trimmed = MBCapturedIcon(monoClean);
        if (!trimmed || ![MBPNG(trimmed) hasPrefix:@"data:image/png;base64,"]) {
            fail(@"MBCapturedIcon/MBPNG failed on stripped monochrome icon");
        }
        CGImageRef white = MBStripMenuBarBackground(mono, NO, YES);
        NSImage *status = [[NSImage alloc] initWithCGImage:monoClean size:NSMakeSize(16, 16)];
        checkPreview(MBPNG([[NSImage alloc] initWithCGImage:white size:NSMakeSize(16, 16)]), YES, 32);
        CGImageRef darkInk = MBStripMenuBarBackground(white, NO, NO);
        checkPreview(MBPNG([[NSImage alloc] initWithCGImage:darkInk size:NSMakeSize(16, 16)]), NO, 32);
        CGImageRelease(darkInk);
        CGImageRelease(white);
        status.template = YES;
        checkPreview(MBPreviewPNG(status, status.size, YES), YES, 32);
        checkPreview(MBPreviewPNG(status, status.size, NO), NO, 32);
        CGImageRelease(monoClean);
        CGImageRelease(mono);

        CGImageRef color = makeSyntheticMenuBarImage(32, 32, YES);
        CGImageRef colorClean = MBStripMenuBarBackground(color, NO, YES);
        if (!colorClean) fail(@"MBStripMenuBarBackground(color) returned NULL");
        if (alphaAt(colorClean, 0, 0) != 0) fail(@"expected colorful backdrop corner stripped to alpha=0");
        if (alphaAt(colorClean, 16, 16) < 200) fail(@"expected colorful glyph center preserved");
        NSImage *art = [[NSImage alloc] initWithCGImage:colorClean size:NSMakeSize(16, 16)];
        if (![MBPreviewPNG(art, art.size, YES) isEqual:MBPNG(art)] || ![MBPreviewPNG(art, art.size, NO) isEqual:MBPNG(art)]) {
            fail(@"non-template status image was tinted");
        }
        CGImageRef unchanged = MBStripMenuBarBackground(colorClean, NO, NO);
        if (unchanged != colorClean) fail(@"transparent color artwork was tinted");
        CGImageRelease(unchanged);
        checkApplicationIcon(colorClean);
        CGImageRelease(colorClean);
        CGImageRelease(color);

        // 3. Agent blank-area hit-test contract.
        NSArray *slots = @[
            @{@"x": @100, @"y": @0, @"width": @24, @"height": @24, @"bounds": [NSValue valueWithRect:NSMakeRect(98, 0, 28, 24)],
              @"pid": @123456, @"bundle": @"com.example.fixture", @"title": @"Fixture"}
        ];
        if (MBAgentPointIsBlank(CGPointMake(110, 12), slots)) fail(@"expected point inside slot NOT blank");
        if (!MBAgentPointIsBlank(CGPointMake(50, 12), slots)) fail(@"expected point outside slots blank");

        // 4. Capabilities JSON shape contract (read-only, non-invasive).
        char *capsRaw = rockshin_mb_capabilities();
        if (!capsRaw) fail(@"rockshin_mb_capabilities returned NULL");
        NSDictionary *caps = MBParseJSONCString(capsRaw);
        free(capsRaw);
        if (![caps isKindOfClass:NSDictionary.class] || ![caps[@"supported"] boolValue]) {
            fail(@"rockshin_mb_capabilities returned invalid JSON");
        }

        // 5. NSUserDefaults layout store round-trip (preserving existing user defaults).
        NSUserDefaults *ud = NSUserDefaults.standardUserDefaults;
        id origSec = [ud objectForKey:@"RockshinOps.MenuBar.Sections27"];
        id origOrd = [ud objectForKey:@"RockshinOps.MenuBar.Order27"];
        rockshin_mb_save_layout("{\"sections\":{\"app:com.test.smoke\":\"hidden\"},\"order\":[\"app:com.test.smoke::0\"]}");
        char *loadedRaw = rockshin_mb_load_layout();
        NSDictionary *loaded = MBParseJSONCString(loadedRaw);
        free(loadedRaw);
        if (origSec) [ud setObject:origSec forKey:@"RockshinOps.MenuBar.Sections27"];
        else [ud removeObjectForKey:@"RockshinOps.MenuBar.Sections27"];
        if (origOrd) [ud setObject:origOrd forKey:@"RockshinOps.MenuBar.Order27"];
        else [ud removeObjectForKey:@"RockshinOps.MenuBar.Order27"];
        if (![loaded[@"sections"][@"app:com.test.smoke"] isEqual:@"hidden"]) {
            fail(@"NSUserDefaults layout store round-trip failed");
        }

        // 6. Verify events_darwin symbol links cleanly.
        MBEventDeliveryOutcome (*volatile deliverFn)(CGEventRef, pid_t, uint64_t) = MBDeliverMenuBarEvent;
        if (!deliverFn) fail(@"MBDeliverMenuBarEvent missing");

        // 7. P1-01, R3-P1-01 & R4-P1-01: setMenusHidden:, dismissPanel, armRehide/cancelRehide,
        //    and StopUI lifecycle separation tested with BOTH active control and inactive control!
        MBUIHost *host = [MBUIHost shared];
        NSMenu *origMenu = [[NSMenu alloc] initWithTitle:@"Orig"];
        NSApp.mainMenu = origMenu;
        [host setMenusHidden:YES];
        if (!host.menusHidden) fail(@"setMenusHidden:YES did not set menusHidden");
        [host setMenusHidden:NO];
        if (host.menusHidden) fail(@"setMenusHidden:NO did not clear menusHidden");
        if (NSApp.mainMenu != origMenu) fail(@"setMenusHidden:NO did not restore NSApp.mainMenu");

        // Active-control positive & negative lifecycle/action generation guards (zero NSStatusBar side effects).
        MBStubControlItem *stubControl = [MBStubControlItem new];
        host.control = stubControl;
        // Exercise production encoders without touching real status items or reading other apps' AX trees.
        stubControl.visible = YES;
        char *active = rockshin_mb_capabilities();
        char *agent = MBAgentSnapshotJSON(slots);
        char *ws = MBWindowServerSnapshotJSON(@[@{
            (__bridge NSString *)kCGWindowBounds: CFBridgingRelease(CGRectCreateDictionaryRepresentation(CGRectMake(100, 0, 24, 24))),
            (__bridge NSString *)kCGWindowName: @"Fixture",
            (__bridge NSString *)kCGWindowIsOnscreen: @YES,
        }]);
        if (!active || !agent || !ws) fail(@"missing menu bar snapshot");
        printf("{\"caps\":%s,\"agent\":%s,\"ws\":%s}\n", active, agent, ws);
        free(active);
        free(agent);
        free(ws);
        host.lifecycleGen = 20;
        host.uiGeneration = 1;
        host.settings = @{@"rehideDelay": @5.0};
        // Newer action (lifecycle=20, uiGen=2) MUST be accepted on active control!
        rockshin_mb_set_menus_hidden(1, 20, 2);
        if (!host.menusHidden) fail(@"R3-P1-01: active control must accept valid (lifecycle=20, uiGen=2) setMenusHidden:YES");
        // Stale uiGen (lifecycle=20, uiGen=1 < 2) MUST be rejected while control is active!
        rockshin_mb_set_menus_hidden(0, 20, 1);
        if (!host.menusHidden) fail(@"R3-P1-01: stale uiGen=1 cleared menusHidden while control is active");
        // Stale lifecycle (lifecycle=19, uiGen=999) MUST be rejected while control is active!
        rockshin_mb_set_menus_hidden(0, 19, 999);
        if (!host.menusHidden) fail(@"R3-P1-01: stale lifecycleGen=19 cleared menusHidden while control is active");
        // Valid newer action (lifecycle=20, uiGen=3) MUST clear menusHidden!
        rockshin_mb_set_menus_hidden(0, 20, 3);
        if (host.menusHidden) fail(@"R3-P1-01: valid (lifecycle=20, uiGen=3) failed to clear menusHidden");

        // DismissPanel, CollapseUI (P1-03 silent dismiss!), & ArmRehide/CancelRehide active-control generation guards!
        MBStubPresentedPanel *genPanel = [MBStubPresentedPanel new];
        genPanel.presented = YES;
        __block NSInteger panelDismissCallbackCount = 0;
        genPanel.onDismiss = ^{ panelDismissCallbackCount++; };
        host.panel = genPanel;
        rockshin_mb_dismiss_panel(20, 2); // stale uiGen < 3 -> MUST NOT dismiss!
        if (!genPanel.presented || genPanel.silentDismissCalls != 0) {
            fail(@"R3-P1-01: stale dismiss_panel(20, 2) dismissed panel");
        }
        rockshin_mb_dismiss_panel(19, 999); // stale lifecycle -> MUST NOT dismiss!
        if (!genPanel.presented || genPanel.silentDismissCalls != 0) {
            fail(@"R3-P1-01: stale lifecycle dismiss_panel(19, 999) dismissed panel");
        }
        rockshin_mb_dismiss_panel(20, 4); // valid -> MUST dismiss silently (ZERO onDismiss callback)!
        if (genPanel.presented || genPanel.silentDismissCalls != 1 || panelDismissCallbackCount != 0) {
            fail(@"R5-P1-03: programmatic dismiss_panel must dismiss silently without firing onDismiss");
        }
        // Atomic CollapseUI: re-present panel + arm rehide + hide menus, then rockshin_mb_collapse_ui clears all three silently!
        genPanel.presented = YES;
        rockshin_mb_set_menus_hidden(1, 20, 5);
        rockshin_mb_arm_rehide(20, 5);
        if (!host.menusHidden || !host.rehideTimer || !host.rehideTimer.valid) {
            fail(@"expected menusHidden and rehideTimer active before CollapseUI");
        }
        rockshin_mb_collapse_ui(20, 6);
        if (genPanel.presented || genPanel.silentDismissCalls != 2 || panelDismissCallbackCount != 0 ||
            host.menusHidden || host.rehideTimer != nil) {
            fail(@"R5-P1-03: rockshin_mb_collapse_ui did not atomically & silently collapse panel/rehide/menus");
        }
        // Verify stale snapshotVersion is rejected by BOTH reconcile_panel AND show_panel (R5-P2-09 & R6-P2-08)!
        genPanel.presented = YES;
        host.searchMode = NO;
        host.panelItems = @[@{@"id": @501, @"pid": @501, @"name": @"FreshItem", @"section": @"hidden"}];
        rockshin_mb_reconcile_panel("[{\"id\":501,\"pid\":501,\"name\":\"FreshItem\",\"section\":\"hidden\"}]", "", 1, 10, 20);
        rockshin_mb_reconcile_panel("[{\"id\":999,\"pid\":999,\"name\":\"StaleItem\",\"section\":\"hidden\"}]", "", 1, 9, 20);
        if (host.panelItems.count != 1 || [host.panelItems[0][@"id"] unsignedIntValue] != 501 || host.panelContentSnapVer != 10) {
            fail(@"R5-P2-09: stale snapshotVersion (9 < 10) overwrote newer panel items");
        }
        // R6-P2-08: showPanelSearch with stale snapshotVersion=9 MUST switch searchMode=YES while preserving v10 items and panelContentSnapVer=10!
        [host showPanelSearch:YES items:@[@{@"id": @998, @"pid": @998, @"name": @"StaleShowItem", @"section": @"hidden"}] notice:@"stale" imageVersion:1 snapshotVersion:9];
        if (!host.searchMode || host.panelContentSnapVer != 10 || host.panelItems.count != 1 || [host.panelItems[0][@"id"] unsignedIntValue] != 501) {
            fail(@"R6-P2-08: showPanelSearch regressed snapshotVersion or overwrote newer panel items");
        }
        // R7-P2-05: Newer legitimate EMPTY snapshot v11 MUST NOT allow delayed non-empty v10 ShowPanel to regress!
        rockshin_mb_reconcile_panel("[]", "", 1, 11, 20);
        if (!host.panelHasSnapshot || host.panelContentSnapVer != 11 || host.panelItems.count != 0) {
            fail(@"R7-P2-05: legitimate empty snapshot v11 did not update panelContentSnapVer=11 and panelItems=[]");
        }
        [host showPanelSearch:NO items:@[@{@"id": @501, @"pid": @501, @"name": @"OldNonEmptyV10", @"section": @"hidden"}] notice:@"old" imageVersion:1 snapshotVersion:10];
        if (host.searchMode || host.panelContentSnapVer != 11 || host.panelItems.count != 0) {
            fail([NSString stringWithFormat:@"R7-P2-05: older non-empty ShowPanel(v10) regressed newer empty snapshot(v11): snapVer=%llu count=%lu", host.panelContentSnapVer, (unsigned long)host.panelItems.count]);
        }
        // R6-P2-12: Verify stale lifecycle is rejected by rockshin_mb_schedule_temp_check WITH positive control AND token cancel guard!
        rockshin_mb_cancel_temp_check(0);
        host.revealTempToken = 0;
        rockshin_mb_schedule_temp_check(5.0, 19, 1); // stale lifecycle != 20 -> MUST NOT schedule!
        if (host.revealTimer != nil) {
            fail(@"R6-P2-12: stale lifecycle schedule_temp_check(19) created revealTimer");
        }
        rockshin_mb_schedule_temp_check(5.0, 20, 2); // valid lifecycle=20, token=2 -> MUST schedule!
        if (!host.revealTimer || !host.revealTimer.valid || host.revealTempToken != 2) {
            fail(@"R6-P2-12: valid schedule_temp_check(20, token=2) did not create revealTimer");
        }
        rockshin_mb_cancel_temp_check(1); // stale token 1 < 2 -> MUST NOT cancel token 2!
        if (!host.revealTimer || !host.revealTimer.valid) {
            fail(@"R6-P2-03: stale cancel_temp_check(1) canceled newer temp check (token=2)");
        }
        rockshin_mb_cancel_temp_check(2); // matching token 2 -> MUST cancel!
        if (host.revealTimer != nil) {
            fail(@"R6-P2-03: matching cancel_temp_check(2) did not cancel revealTimer");
        }
        host.panel = nil;

        rockshin_mb_arm_rehide(20, 7);
        if (!host.rehideTimer || !host.rehideTimer.valid) {
            fail(@"R3-P1-01: valid arm_rehide(20, 7) did not arm timer");
        }
        rockshin_mb_cancel_rehide(20, 6); // stale uiGen < 7 -> MUST NOT cancel!
        if (!host.rehideTimer || !host.rehideTimer.valid) {
            fail(@"R3-P1-01: stale cancel_rehide(20, 6) canceled newer rehide timer");
        }
        rockshin_mb_cancel_rehide(20, 8); // valid -> MUST cancel!
        if (host.rehideTimer != nil) {
            fail(@"R3-P1-01: valid cancel_rehide(20, 8) did not cancel timer");
        }

        // R6-P1-01 & R6-P2-12: Positive control BEFORE Stop, mid-gesture Stop after MouseDown, and post-Stop rejection!
        rockshin_mb_set_test_input_sink(smokeInputSink);
        rockshin_mb_test_set_input_gate(20, 1);
        if (!MBInputAllowed(20)) {
            fail(@"R6-P2-12: positive control failed — MBInputAllowed(20) must be YES before Stop");
        }
        recordedInputEvents = [NSMutableArray new];
        stopLifecycleOnDown = 0;
        if (!MBRunAgentDragSequence(CGPointMake(100, 12), CGPointMake(180, 12), CGPointMake(50, 50), 20, NO)) {
            fail(@"R6-P1-01: positive control MBRunAgentDragSequence failed while active");
        }
        // Expect: 1 down + 8 drag + 1 up + 1 warp = 11 events!
        if (recordedInputEvents.count != 11) {
            fail([NSString stringWithFormat:@"R6-P1-01: positive drag expected 11 events, got %lu: %@", (unsigned long)recordedInputEvents.count, recordedInputEvents]);
        }

        // Mid-drag Stop (R6-P1-01 & R11-P2-1):
        // 1) Reentrant same-thread rockshin_mb_stop_ui(21, -1) on MouseDown MUST revoke gate, return 0
        //    (refusing to claim drained or tear down UI while its own op is active!), emit ONLY down +
        //    compensating MouseUp, and leave host.lifecycleGen untouched until real post-exit stop_ui(21, -1)!
        rockshin_mb_set_menus_hidden(1, 20, 999);
        if (!host.menusHidden) fail(@"expected setMenusHidden(1, 20, 999) to hide menus");
        host.control = nil; // detach stub before stopUI calls removeStatusItem:
        recordedInputEvents = [NSMutableArray new];
        stopLifecycleOnDown = 21;
        testReentrantStopOnDown = YES;
        testReentrantStopResult = -1;
        if (MBRunAgentDragSequence(CGPointMake(100, 12), CGPointMake(180, 12), CGPointMake(50, 50), 20, NO)) {
            fail(@"R6-P1-01: MBRunAgentDragSequence must return NO when Stop fires on MouseDown");
        }
        if (testReentrantStopResult != 0) {
            fail([NSString stringWithFormat:@"R11-P2-1: same-thread reentrant rockshin_mb_stop_ui returned %d instead of 0!", testReentrantStopResult]);
        }
        if (host.lifecycleGen != 20) {
            fail([NSString stringWithFormat:@"R11-P2-1: same-thread reentrant rockshin_mb_stop_ui tore down UI mid-drag (lifecycleGen=%llu)!", host.lifecycleGen]);
        }
        if (recordedInputEvents.count != 2 ||
            ![recordedInputEvents[0] hasPrefix:@"hid:1:100,12:0:0"] ||
            ![recordedInputEvents[1] hasPrefix:@"hid:2:100,12:0:1"]) {
            fail([NSString stringWithFormat:@"R6-P1-01: mid-drag Stop emitted unexpected events (expected only down + compensating up, zero drag/warp): %@", recordedInputEvents]);
        }
        // Now that the drag has exited and emitted its compensating MouseUp, real rockshin_mb_stop_ui(21, -1) tears down cleanly!
        if (rockshin_mb_stop_ui(21, -1) != 1) {
            fail(@"R11-P2-1: post-drag rockshin_mb_stop_ui(21, -1) failed after op exited");
        }
        if (host.menusHidden) fail(@"R3-P1-01: stop_ui(21) did not override high uiGen=999 from lifecycle 20");
        if (host.lifecycleGen != 21) fail(@"R3-P1-01: stop_ui(21) did not advance lifecycleGen to 21");

        // 2) True cross-thread mid-drag Stop ordering proof (R11-P2-1 & R12-P2-D):
        //    Causal invariant: drag-down -> compensating-up (logged strictly before MBEndInputOp) -> stop-returned!
        host.lifecycleGen = 21;
        rockshin_mb_test_set_input_gate(21, 1);
        recordedInputEvents = [NSMutableArray new];
        orderedBarrierLog = [NSMutableArray new];
        testBarrierTimedOut = NO;
        testDragPauseEntered = dispatch_semaphore_create(0);
        testDragPauseRelease = dispatch_semaphore_create(0);
        dispatch_semaphore_t dragEnteredLocal = testDragPauseEntered;
        dispatch_semaphore_t dragReleaseLocal = testDragPauseRelease;
        dispatch_semaphore_t crossDragDone = dispatch_semaphore_create(0);
        dispatch_async(dispatch_get_global_queue(QOS_CLASS_USER_INITIATED, 0), ^{
            (void)MBRunAgentDragSequence(CGPointMake(100, 12), CGPointMake(180, 12), CGPointMake(50, 50), 21, NO);
            dispatch_semaphore_signal(crossDragDone);
        });
        if (dispatch_semaphore_wait(dragEnteredLocal, dispatch_time(DISPATCH_TIME_NOW, 2 * NSEC_PER_SEC)) != 0) {
            fail(@"R11-P2-1: timed out waiting for cross-thread drag MouseDown");
        }
        dispatch_semaphore_t crossStopDone = dispatch_semaphore_create(0);
        __block int crossStopRes = 0;
        dispatch_async(dispatch_get_global_queue(QOS_CLASS_USER_INITIATED, 0), ^{
            crossStopRes = rockshin_mb_stop_ui(21, -1);
            @synchronized(orderedBarrierLog) { [orderedBarrierLog addObject:@"stop-returned"]; }
            dispatch_semaphore_signal(crossStopDone);
        });
        // R13-P2-3: Deterministically wait until rockshin_mb_stop_ui(21, -1) has actually entered and
        // closed the native input gate BEFORE asserting it stays blocked in drain_ops and releasing drag!
        NSDate *gateDeadline = [NSDate dateWithTimeIntervalSinceNow:2.0];
        while (MBInputAllowed(21)) {
            if ([gateDeadline timeIntervalSinceNow] <= 0) {
                fail(@"R13-P2-3: timed out waiting for cross-thread rockshin_mb_stop_ui to close input gate");
            }
            usleep(1000);
        }
        if (dispatch_semaphore_wait(crossStopDone, dispatch_time(DISPATCH_TIME_NOW, 20 * NSEC_PER_MSEC)) == 0) {
            fail(@"R11-P2-1: cross-thread rockshin_mb_stop_ui(-1) returned BEFORE drag finished!");
        }
        dispatch_semaphore_signal(dragReleaseLocal);
        NSDate *crossDeadline = [NSDate dateWithTimeIntervalSinceNow:2.0];
        while (dispatch_semaphore_wait(crossStopDone, DISPATCH_TIME_NOW) != 0) {
            if ([crossDeadline timeIntervalSinceNow] <= 0) {
                fail(@"R11-P2-1: cross-thread rockshin_mb_stop_ui(-1) did not complete after drag exited");
            }
            [[NSRunLoop mainRunLoop] runUntilDate:[NSDate dateWithTimeIntervalSinceNow:0.01]];
        }
        if (dispatch_semaphore_wait(crossDragDone, dispatch_time(DISPATCH_TIME_NOW, 2 * NSEC_PER_SEC)) != 0) {
            fail(@"R11-P2-1: cross-thread drag did not exit");
        }
        if (testBarrierTimedOut) fail(@"R11-P2-1: drag pause hook timed out instead of being explicitly released");
        NSArray<NSString *> *wantOrder = @[@"drag-down", @"compensating-up", @"stop-returned"];
        if (crossStopRes != 1 || ![orderedBarrierLog isEqualToArray:wantOrder]) {
            fail([NSString stringWithFormat:@"R11-P2-1: wrong cross-thread drag/stop ordering (res=%d): got %@, want %@",
                  crossStopRes, orderedBarrierLog, wantOrder]);
        }
        orderedBarrierLog = nil;
        if (MBInputAllowed(20) || MBInputAllowed(21)) {
            fail(@"R5-P1-02: MBInputAllowed must return NO after rockshin_mb_stop_ui");
        }
        recordedInputEvents = [NSMutableArray new];
        if (rockshin_mb_ws_deliver_move(1, 1, 0, 0, 10, 10, 2, 5, 5, 0.05, 20) != 0 ||
            rockshin_mb_ws_click_point(10, 10, 20) != 0 ||
            rockshin_mb_agent_drag(0, 0, 10, 10, 1, 20, 10, 20) != 0 ||
            rockshin_mb_agent_press(0, 0, 0, 10, 10, 1, 20) != 0 ||
            recordedInputEvents.count != 0) {
            fail(@"R5-P1-02: native input functions must reject stale lifecycle after stop_ui without synthesizing OS events");
        }
        // Mid-click Stop on ws_click_point AND mid-move Stop on ws_deliver_move!
        host.lifecycleGen = 22;
        rockshin_mb_test_set_input_gate(22, 1);
        recordedInputEvents = [NSMutableArray new];
        stopLifecycleOnDown = 23;
        if (rockshin_mb_ws_click_point(40, 12, 22) != 0) {
            fail(@"R6-P1-01: ws_click_point must return 0 when Stop fires on MouseDown");
        }
        if (recordedInputEvents.count != 2 ||
            ![recordedInputEvents[0] hasPrefix:@"hid:1:40,12:0:0"] ||
            ![recordedInputEvents[1] hasPrefix:@"hid:2:40,12:0:1"]) {
            fail([NSString stringWithFormat:@"R6-P1-01: mid-click Stop emitted unexpected events (no warp allowed): %@", recordedInputEvents]);
        }
        // R7-P1-01: Test ALL real two-stage WindowServer protocol cases!
        // Case A: Full positive two-stage move (wake->session->pid Down + wake->session->pid Up + warp = 7 events, 0 compensations)!
        rockshin_mb_set_test_delivery_mode(MBTestDeliveryComplete);
        rockshin_mb_set_test_frame_change(YES);
        host.lifecycleGen = 24;
        rockshin_mb_test_set_input_gate(24, 1);
        recordedInputEvents = [NSMutableArray new];
        stopLifecycleOnDown = 0;
        if (rockshin_mb_ws_deliver_move(10, 77, 100, 0, 20, 24, 11, 200, 12, 0.05, 24) != 1) {
            fail(@"R7-P1-01 Case A: positive full two-stage ws_deliver_move failed");
        }
        if (recordedInputEvents.count != 7 ||
            ![recordedInputEvents[0] hasPrefix:@"pid:0:"] ||
            ![recordedInputEvents[1] hasPrefix:@"session:1:20000,20000:0:0"] ||
            ![recordedInputEvents[2] hasPrefix:@"pid:1:20000,20000:77:0"] ||
            ![recordedInputEvents[3] hasPrefix:@"pid:0:"] ||
            ![recordedInputEvents[4] hasPrefix:@"session:2:200,12:0:0"] ||
            ![recordedInputEvents[5] hasPrefix:@"pid:2:200,12:77:0"] ||
            ![recordedInputEvents[6] hasPrefix:@"warp:"]) {
            fail([NSString stringWithFormat:@"R7-P1-01 Case A: positive two-stage ws_deliver_move unexpected events: %@", recordedInputEvents]);
        }

        // Case B (R7-P1-01 Path B): Frame-change wait times out AFTER Down+Up both succeeded -> ZERO duplicate MouseUps!
        rockshin_mb_set_test_frame_change(NO);
        recordedInputEvents = [NSMutableArray new];
        if (rockshin_mb_ws_deliver_move(10, 77, 100, 0, 20, 24, 11, 200, 12, 0.05, 24) != 1) {
            fail(@"R7-P1-01 Case B: completed gesture with frame-change timeout failed unexpectedly");
        }
        if (recordedInputEvents.count != 7) {
            fail([NSString stringWithFormat:@"R7-P1-01 Case B: frame-change timeout emitted duplicate compensating MouseUp! events=%@", recordedInputEvents]);
        }
        rockshin_mb_set_test_frame_change(YES);

        // Case C (R7-P1-01 Path A1 — Stage 1 session MouseDown sent, Stage 2 PID times out):
        // MUST emit ONLY 1 compensating session MouseUp (ZERO stray PID MouseUp, ZERO target Up)!
        rockshin_mb_set_test_delivery_mode(MBTestDeliveryTimeoutAfterSession);
        recordedInputEvents = [NSMutableArray new];
        if (rockshin_mb_ws_deliver_move(10, 77, 100, 0, 20, 24, 11, 200, 12, 0.05, 24) != 0) {
            fail(@"R7-P1-01 Case C: Stage-2 timeout must return 0");
        }
        if (recordedInputEvents.count != 4 ||
            ![recordedInputEvents[0] hasPrefix:@"pid:0:"] ||
            ![recordedInputEvents[1] hasPrefix:@"session:1:20000,20000:0:0"] ||
            ![recordedInputEvents[2] hasPrefix:@"session:2:110,12:0:1"] ||
            ![recordedInputEvents[3] hasPrefix:@"warp:"]) {
            fail([NSString stringWithFormat:@"R7-P1-01 Case C: Stage-2 timeout emitted wrong events (expected only 1 compensating session Up, zero PID Up): %@", recordedInputEvents]);
        }
        rockshin_mb_set_test_delivery_mode(MBTestDeliveryComplete);

        // Case D (R7-P1-01 Path A2 — Stop fires IMMEDIATELY after Stage 1 session MouseDown, before Stage 2 PID):
        // MUST emit ONLY 1 compensating session MouseUp, ZERO PID Up, ZERO warp!
        recordedInputEvents = [NSMutableArray new];
        stopLifecycleOnDown = 25;
        stopLifecycleOnKind = "session";
        stopLifecycleOnType = kCGEventLeftMouseDown;
        if (rockshin_mb_ws_deliver_move(10, 77, 100, 0, 20, 24, 11, 200, 12, 0.05, 24) != 0) {
            fail(@"R7-P1-01 Case D: Stop after Stage 1 session MouseDown must return 0");
        }
        if (recordedInputEvents.count != 3 ||
            ![recordedInputEvents[0] hasPrefix:@"pid:0:"] ||
            ![recordedInputEvents[1] hasPrefix:@"session:1:20000,20000:0:0"] ||
            ![recordedInputEvents[2] hasPrefix:@"session:2:110,12:0:1"]) {
            fail([NSString stringWithFormat:@"R7-P1-01 Case D: Stop after Stage 1 emitted wrong events: %@", recordedInputEvents]);
        }

        // Case E: Stop fires after BOTH Down stages complete (on Stage 2 PID MouseDown):
        // MUST emit compensating PID Up + compensating Session Up, ZERO target Up, ZERO warp!
        host.lifecycleGen = 26;
        rockshin_mb_test_set_input_gate(26, 1);
        recordedInputEvents = [NSMutableArray new];
        stopLifecycleOnDown = 27;
        stopLifecycleOnKind = "pid";
        stopLifecycleOnType = kCGEventLeftMouseDown;
        if (rockshin_mb_ws_deliver_move(10, 77, 100, 0, 20, 24, 11, 200, 12, 0.05, 26) != 0) {
            fail(@"R7-P1-01 Case E: Stop after Stage 2 PID MouseDown must return 0");
        }
        if (recordedInputEvents.count != 5 ||
            ![recordedInputEvents[0] hasPrefix:@"pid:0:"] ||
            ![recordedInputEvents[1] hasPrefix:@"session:1:20000,20000:0:0"] ||
            ![recordedInputEvents[2] hasPrefix:@"pid:1:20000,20000:77:0"] ||
            ![recordedInputEvents[3] hasPrefix:@"pid:2:110,12:77:1"] ||
            ![recordedInputEvents[4] hasPrefix:@"session:2:110,12:0:1"]) {
            fail([NSString stringWithFormat:@"R7-P1-01 Case E: Stop after Stage 2 Down emitted wrong events: %@", recordedInputEvents]);
        }

        // Case F: Stop fires during Up AFTER Stage 1 session MouseUp posted, BEFORE Stage 2 PID MouseUp:
        // Session is ALREADY released -> MUST emit ONLY 1 compensating PID Up, ZERO duplicate session Up, ZERO warp!
        host.lifecycleGen = 28;
        rockshin_mb_test_set_input_gate(28, 1);
        recordedInputEvents = [NSMutableArray new];
        stopLifecycleOnDown = 29;
        stopLifecycleOnKind = "session";
        stopLifecycleOnType = kCGEventLeftMouseUp;
        if (rockshin_mb_ws_deliver_move(10, 77, 100, 0, 20, 24, 11, 200, 12, 0.05, 28) != 0) {
            fail(@"R7-P1-01 Case F: Stop after Stage 1 session MouseUp must return 0");
        }
        if (recordedInputEvents.count != 6 ||
            ![recordedInputEvents[0] hasPrefix:@"pid:0:"] ||
            ![recordedInputEvents[1] hasPrefix:@"session:1:20000,20000:0:0"] ||
            ![recordedInputEvents[2] hasPrefix:@"pid:1:20000,20000:77:0"] ||
            ![recordedInputEvents[3] hasPrefix:@"pid:0:"] ||
            ![recordedInputEvents[4] hasPrefix:@"session:2:200,12:0:0"] ||
            ![recordedInputEvents[5] hasPrefix:@"pid:2:110,12:77:1"]) {
            fail([NSString stringWithFormat:@"R7-P1-01 Case F: Stop after Stage 1 Up emitted wrong events (must emit ONLY PID Up, zero duplicate session Up): %@", recordedInputEvents]);
        }

        // Case G (R8-P2-08): Wrong markers ONLY -> production MBProcessEvent / MBSessionEvent ignore them completely
        // and the RunLoop MUST time out (kCFRunLoopRunTimedOut), NOT stop prematurely!
        stopLifecycleOnDown = 0;
        host.lifecycleGen = 30;
        rockshin_mb_test_set_input_gate(30, 1);
        rockshin_mb_set_test_delivery_mode(MBTestDeliveryWrongMarkerOnly);
        recordedInputEvents = [NSMutableArray new];
        if (rockshin_mb_ws_deliver_move(10, 77, 100, 0, 20, 24, 11, 200, 12, 0.05, 30) != 0) {
            fail(@"R8-P2-08 Case G: wrong-marker-only delivery must return 0");
        }
        if (rockshin_mb_last_test_runloop_result() != kCFRunLoopRunTimedOut) {
            fail([NSString stringWithFormat:@"R8-P2-08 Case G: expected kCFRunLoopRunTimedOut, got %d", (int)rockshin_mb_last_test_runloop_result()]);
        }
        if (recordedInputEvents.count != 1 || ![recordedInputEvents[0] hasPrefix:@"pid:0:"]) {
            fail([NSString stringWithFormat:@"R8-P2-08 Case G: wrong markers must NOT trigger session/pid posts or compensations: %@", recordedInputEvents]);
        }

        // Case G2 (R8-P2-08): Valid Stage-1 marker followed by WRONG Stage-2 marker -> Stage 1 posts to session,
        // MBSessionEvent independently rejects wrong Stage-2 marker (RunLoop times out, pidPosted=NO, session-only Up compensation).
        rockshin_mb_set_test_delivery_mode(MBTestDeliveryWrongStage2MarkerOnly);
        recordedInputEvents = [NSMutableArray new];
        if (rockshin_mb_ws_deliver_move(10, 77, 100, 0, 20, 24, 11, 200, 12, 0.05, 30) != 0) {
            fail(@"R8-P2-08 Case G2: wrong Stage-2 marker delivery must return 0");
        }
        if (rockshin_mb_last_test_runloop_result() != kCFRunLoopRunTimedOut) {
            fail([NSString stringWithFormat:@"R8-P2-08 Case G2: expected kCFRunLoopRunTimedOut on wrong Stage-2 marker, got %d", (int)rockshin_mb_last_test_runloop_result()]);
        }
        if (recordedInputEvents.count != 4 ||
            ![recordedInputEvents[0] hasPrefix:@"pid:0:"] ||
            ![recordedInputEvents[1] hasPrefix:@"session:1:20000,20000:0:0"] ||
            ![recordedInputEvents[2] hasPrefix:@"session:2:110,12:0:1"] ||
            ![recordedInputEvents[3] hasPrefix:@"warp:0:"]) {
            fail([NSString stringWithFormat:@"R8-P2-08 Case G2: wrong Stage-2 marker emitted unexpected events: %@", recordedInputEvents]);
        }

        // Case H (R8-P2-08): Wrong Stage-1 and Stage-2 markers followed by real markers -> exact 7-event delivery
        // and production CFRunLoopStop MUST return kCFRunLoopRunStopped!
        rockshin_mb_set_test_delivery_mode(MBTestDeliveryWrongMarkerThenComplete);
        recordedInputEvents = [NSMutableArray new];
        if (rockshin_mb_ws_deliver_move(10, 77, 100, 0, 20, 24, 11, 200, 12, 0.05, 30) != 1 || recordedInputEvents.count != 7) {
            fail([NSString stringWithFormat:@"R8-P2-08 Case H: wrong-then-real markers unexpected events: %@", recordedInputEvents]);
        }
        if (rockshin_mb_last_test_runloop_result() != kCFRunLoopRunStopped) {
            fail([NSString stringWithFormat:@"R8-P2-08 Case H: expected kCFRunLoopRunStopped from production CFRunLoopStop, got %d", (int)rockshin_mb_last_test_runloop_result()]);
        }

        // Case I (R8-P2-08): Out-of-order Stage 2 before Stage 1 AND duplicate late Stage 2 after completion -> ignored cleanly
        // and production CFRunLoopStop MUST return kCFRunLoopRunStopped!
        rockshin_mb_set_test_delivery_mode(MBTestDeliveryOutOfOrderAndLateSession);
        recordedInputEvents = [NSMutableArray new];
        if (rockshin_mb_ws_deliver_move(10, 77, 100, 0, 20, 24, 11, 200, 12, 0.05, 30) != 1 || recordedInputEvents.count != 7) {
            fail([NSString stringWithFormat:@"R8-P2-08 Case I: out-of-order/late Stage 2 leaked extra events: %@", recordedInputEvents]);
        }
        if (rockshin_mb_last_test_runloop_result() != kCFRunLoopRunStopped) {
            fail([NSString stringWithFormat:@"R8-P2-08 Case I: expected kCFRunLoopRunStopped from production CFRunLoopStop, got %d", (int)rockshin_mb_last_test_runloop_result()]);
        }
        // R8-P1-02: Verify immediate rockshin_mb_revoke_input rejects normal lifecycle while allowing ONLY the dedicated restore token!
        uint64_t stopTok = (1ULL << 63) | 7ULL;
        rockshin_mb_revoke_input(30, stopTok, 1);
        if (MBInputAllowed(30)) fail(@"R8-P1-02: normal lifecycleGen 30 still allowed after rockshin_mb_revoke_input");
        if (!MBInputAllowed(stopTok)) fail(@"R8-P1-02: authorized one-shot restoreToken rejected after rockshin_mb_revoke_input");
        if (MBCaptureAllowed(30)) fail(@"R8-P2-02: MBCaptureAllowed(30) still YES after terminal rockshin_mb_revoke_input");
        rockshin_mb_revoke_input(30, 0, 1);
        if (MBInputAllowed(stopTok)) fail(@"R8-P1-02: restoreToken still allowed after final revocation");

        // R8-P1-02 & R10-P1-4: Multi-threaded revocable + waitable admission barrier proofs for AX Press
        // exercising PRODUCTION rockshin_mb_stop_ui timeout (must return 0 and skip UI teardown) AND blocking wait (-1)!
        host.lifecycleGen = 32;
        rockshin_mb_test_set_input_gate(32, 1);
        testAXPressCount = 0;
        testBarrierEntered = dispatch_semaphore_create(0);
        testBarrierRelease = dispatch_semaphore_create(0);
        rockshin_mb_set_test_ax_press_hook(testBlockingAXPressHook);
        dispatch_semaphore_t pressFinished = dispatch_semaphore_create(0);
        dispatch_async(dispatch_get_global_queue(QOS_CLASS_USER_INITIATED, 0), ^{
            (void)rockshin_mb_agent_press(999, 0, 0, 0, 0, 10, 32);
            dispatch_semaphore_signal(pressFinished);
        });
        if (dispatch_semaphore_wait(testBarrierEntered, dispatch_time(DISPATCH_TIME_NOW, 2 * NSEC_PER_SEC)) != 0) {
            fail(@"R8-P1-02: timed out waiting for AX press barrier entry");
        }
        // Production rockshin_mb_stop_ui(33, 30ms) MUST close gate, return 0 on timeout, and NOT tear down UI (lifecycleGen stays 32)!
        if (rockshin_mb_stop_ui(33, 30) != 0) {
            fail(@"R10-P1-4: production rockshin_mb_stop_ui returned 1 while AX press was still executing");
        }
        if (host.lifecycleGen != 32) {
            fail([NSString stringWithFormat:@"R10-P1-4: production rockshin_mb_stop_ui tore down UI despite drain timeout (lifecycleGen=%llu)", host.lifecycleGen]);
        }
        if (rockshin_mb_agent_press(999, 0, 0, 0, 0, 10, 32) != 0 || testAXPressCount != 1) {
            fail([NSString stringWithFormat:@"R8-P1-02: post-stop AX press bypassed admission barrier (count=%d)", testAXPressCount]);
        }
        // Production rockshin_mb_stop_ui(33, -1) on a background thread MUST stay blocked until AX press exits, then tear down UI!
        dispatch_semaphore_t stopAXDone = dispatch_semaphore_create(0);
        __block int stopAXResult = 0;
        dispatch_async(dispatch_get_global_queue(QOS_CLASS_USER_INITIATED, 0), ^{
            stopAXResult = rockshin_mb_stop_ui(33, -1);
            dispatch_semaphore_signal(stopAXDone);
        });
        if (dispatch_semaphore_wait(stopAXDone, dispatch_time(DISPATCH_TIME_NOW, 40 * NSEC_PER_MSEC)) == 0) {
            fail(@"R10-P1-4: blocking rockshin_mb_stop_ui(-1) returned before in-flight AX press exited");
        }
        dispatch_semaphore_signal(testBarrierRelease);
        // Pump main runloop briefly so MBMain inside rockshin_mb_stop_ui executes on the main queue!
        NSDate *axWaitDeadline = [NSDate dateWithTimeIntervalSinceNow:2.0];
        while (dispatch_semaphore_wait(stopAXDone, DISPATCH_TIME_NOW) != 0) {
            if ([axWaitDeadline timeIntervalSinceNow] <= 0) {
                fail(@"R10-P1-4: blocking rockshin_mb_stop_ui(-1) did not complete after AX press exited");
            }
            [[NSRunLoop mainRunLoop] runUntilDate:[NSDate dateWithTimeIntervalSinceNow:0.01]];
        }
        if (stopAXResult != 1 || host.lifecycleGen != 33) {
            fail([NSString stringWithFormat:@"R10-P1-4: blocking rockshin_mb_stop_ui(-1) did not finish teardown cleanly (res=%d lc=%llu)", stopAXResult, host.lifecycleGen]);
        }
        if (dispatch_semaphore_wait(pressFinished, dispatch_time(DISPATCH_TIME_NOW, 2 * NSEC_PER_SEC)) != 0) {
            fail(@"R11-P2-1: AX press worker did not exit");
        }
        if (testBarrierTimedOut) fail(@"R11-P2-1: AX press hook timed out before explicit release");
        rockshin_mb_set_test_ax_press_hook(NULL);

        // Same multi-threaded production rockshin_mb_stop_ui barrier proof for native WindowServer + Agent Capture (R8-P2-02 & R10-P1-4)!
        host.lifecycleGen = 33;
        rockshin_mb_test_set_input_gate(33, 1);
        testCaptureCount = 0;
        testBarrierTimedOut = NO;
        testBarrierEntered = dispatch_semaphore_create(0);
        testBarrierRelease = dispatch_semaphore_create(0);
        rockshin_mb_set_test_capture_hook(testBlockingCaptureHook);
        dispatch_semaphore_t capFinished = dispatch_semaphore_create(0);
        dispatch_async(dispatch_get_global_queue(QOS_CLASS_USER_INITIATED, 0), ^{
            int unsup = 0;
            char *res = rockshin_mb_ws_capture(10, 77, 33, &unsup);
            if (res) free(res);
            dispatch_semaphore_signal(capFinished);
        });
        if (dispatch_semaphore_wait(testBarrierEntered, dispatch_time(DISPATCH_TIME_NOW, 2 * NSEC_PER_SEC)) != 0) {
            fail(@"R8-P2-02: timed out waiting for capture barrier entry");
        }
        if (rockshin_mb_stop_ui(34, 30) != 0) {
            fail(@"R10-P1-4: production rockshin_mb_stop_ui returned 1 while capture was still executing");
        }
        if (host.lifecycleGen != 33) {
            fail([NSString stringWithFormat:@"R10-P1-4: production rockshin_mb_stop_ui tore down UI despite capture drain timeout (lifecycleGen=%llu)", host.lifecycleGen]);
        }
        int unsupAfter = 0;
        if (rockshin_mb_ws_capture(10, 77, 33, &unsupAfter) != NULL ||
            rockshin_mb_agent_capture(10, 0, 0, 20, 20, 0, 0, 10, 77, 33, &unsupAfter) != NULL ||
            testCaptureCount != 1) {
            fail([NSString stringWithFormat:@"R8-P2-02: post-stop capture bypassed admission barrier (count=%d)", testCaptureCount]);
        }
        dispatch_semaphore_t stopCapDone = dispatch_semaphore_create(0);
        __block int stopCapResult = 0;
        dispatch_async(dispatch_get_global_queue(QOS_CLASS_USER_INITIATED, 0), ^{
            stopCapResult = rockshin_mb_stop_ui(34, -1);
            dispatch_semaphore_signal(stopCapDone);
        });
        if (dispatch_semaphore_wait(stopCapDone, dispatch_time(DISPATCH_TIME_NOW, 40 * NSEC_PER_MSEC)) == 0) {
            fail(@"R10-P1-4: blocking rockshin_mb_stop_ui(-1) returned before in-flight capture exited");
        }
        dispatch_semaphore_signal(testBarrierRelease);
        NSDate *capWaitDeadline = [NSDate dateWithTimeIntervalSinceNow:2.0];
        while (dispatch_semaphore_wait(stopCapDone, DISPATCH_TIME_NOW) != 0) {
            if ([capWaitDeadline timeIntervalSinceNow] <= 0) {
                fail(@"R10-P1-4: blocking rockshin_mb_stop_ui(-1) did not complete after capture exited");
            }
            [[NSRunLoop mainRunLoop] runUntilDate:[NSDate dateWithTimeIntervalSinceNow:0.01]];
        }
        if (stopCapResult != 1 || host.lifecycleGen != 34) {
            fail([NSString stringWithFormat:@"R10-P1-4: blocking rockshin_mb_stop_ui(-1) did not finish capture teardown cleanly (res=%d lc=%llu)", stopCapResult, host.lifecycleGen]);
        }
        if (dispatch_semaphore_wait(capFinished, dispatch_time(DISPATCH_TIME_NOW, 2 * NSEC_PER_SEC)) != 0) {
            fail(@"R11-P2-1: capture worker did not exit");
        }
        if (testBarrierTimedOut) fail(@"R11-P2-1: capture hook timed out before explicit release");
        rockshin_mb_set_test_capture_hook(NULL);
        testBarrierEntered = nil;
        testBarrierRelease = nil;

        rockshin_mb_set_test_delivery_mode(MBTestDeliveryComplete);
        rockshin_mb_set_test_input_sink(NULL);
        // Host is already at stopped lifecycle=34 via real rockshin_mb_stop_ui(34, -1); verify stale ApplyUI(33) is rejected!
        if (rockshin_mb_stop_ui(34, -1) != 1) fail(@"rockshin_mb_stop_ui(34, -1) returned 0 when idle");
        char *staleApplyErr = rockshin_mb_apply_ui("{\"settings\":{\"enabled\":true},\"strings\":{}}", 33, 1000);
        if (!staleApplyErr) fail(@"R4-P1-01: stale rockshin_mb_apply_ui(lifecycle=33) after stop_ui(34) was not rejected");
        free(staleApplyErr);
        // Inactive control MUST refuse setMenusHidden:YES even at current lifecycle!
        rockshin_mb_set_menus_hidden(1, 34, 5);
        if (host.menusHidden) fail(@"R3-P1-01: setMenusHidden:YES hid menus while control is inactive");

        // 8. P2-11: contextMenu toggle item must dispatch expand-toggle rather than duplicating UsePanel toggle.
        NSMenu *ctxMenu = [host contextMenu];
        if (ctxMenu.itemArray.count < 2) fail(@"contextMenu missing items");
        if (![[ctxMenu itemAtIndex:0].representedObject isEqualToString:@"expand-toggle"]) {
            fail([NSString stringWithFormat:@"expected first contextMenu item representedObject='expand-toggle', got '%@'", [ctxMenu itemAtIndex:0].representedObject]);
        }

        // 9. P2-12 & P2-13: search selection clears explicitly when selected item disappears, and IME hasMarkedText blocks Enter activation.
        recordedUIEvents = [NSMutableArray new];
        MBStubPresentedPanel *stubPanel = [MBStubPresentedPanel new];
        stubPanel.presented = YES;
        host.panel = stubPanel;
        host.searchMode = YES;
        host.searchResults = [[NSView alloc] initWithFrame:NSMakeRect(0, 0, 344, 260)];
        host.lastSearchQuery = nil;
        host.panelNotice = @"";
        host.panelItems = @[
            @{@"id": @10, @"pid": @101, @"name": @"Alpha", @"owner": @"AppA", @"section": @"hidden"},
            @{@"id": @20, @"pid": @102, @"name": @"Beta", @"owner": @"AppB", @"section": @"hidden"},
        ];
        [host rebuildSearchResults:@""];
        // Select Beta (index 1), then reconcile after Beta disappears with the same query.
        MBStubTextView *tv = [[MBStubTextView alloc] initWithFrame:NSMakeRect(0, 0, 100, 20)];
        tv.stubMarkedText = NO;
        [host control:nil textView:tv doCommandBySelector:@selector(moveDown:)];
        if (host.selectedSearchIndex != 1 || host.selectedSearchID != 20) {
            fail([NSString stringWithFormat:@"expected selection on Beta (idx=1, id=20), got idx=%ld id=%u", (long)host.selectedSearchIndex, host.selectedSearchID]);
        }
        host.panelItems = @[
            @{@"id": @10, @"pid": @101, @"name": @"Alpha", @"owner": @"AppA", @"section": @"hidden"},
        ];
        [host rebuildSearchResults:@""];
        if (host.selectedSearchIndex != -1 || host.selectedSearchID != 0) {
            fail([NSString stringWithFormat:@"P2-12: disappeared item must clear selection (-1/0), got idx=%ld id=%u", (long)host.selectedSearchIndex, host.selectedSearchID]);
        }
        // Pressing Enter with no selection must NOT activate Alpha!
        [host control:nil textView:tv doCommandBySelector:@selector(insertNewline:)];
        if (recordedUIEvents.count != 0) {
            fail([NSString stringWithFormat:@"P2-12: Enter with cleared selection fired unexpected event: %@", recordedUIEvents]);
        }
        // Select Alpha, enable IME marked text -> Enter must return NO and NOT activate Alpha!
        [host control:nil textView:tv doCommandBySelector:@selector(moveDown:)];
        if (host.selectedSearchIndex != 0) fail(@"expected moveDown from -1 to select index 0");
        tv.stubMarkedText = YES;
        BOOL consumed = [host control:nil textView:tv doCommandBySelector:@selector(insertNewline:)];
        if (consumed || recordedUIEvents.count != 0) {
            fail(@"P2-13: IME marked text Enter must NOT be consumed or activate item");
        }
        host.panel = nil;
        host.searchResults = nil;

        // 10. P2-15, P2-16 & R3-P2-08: monotonic image version rejects stale updates,
        //     updates panelItems, and prune tombstone blocks late capture resurrection.
        NSString *pngV5 = ctrlPNG;
        NSString *pngOld = @"data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNkYAAAAAYAAjCB0C8AAAAASUVORK5CYII=";
        host.panelItems = @[@{@"id": @77, @"pid": @701, @"name": @"Clock", @"owner": @"Clock", @"section": @"hidden", @"image": pngOld}];
        [host updatePanelButtonImageForID:77 pid:701 dataURL:pngV5 version:5];
        if (![host.panelItems[0][@"image"] isEqualToString:pngV5]) {
            fail(@"P2-15: updatePanelButtonImageForID must update panelItems authoritative source");
        }
        // Older version (2 < 5) must be ignored!
        [host updatePanelButtonImageForID:77 pid:701 dataURL:pngOld version:2];
        if (![host.panelItems[0][@"image"] isEqualToString:pngV5]) {
            fail(@"P2-15: stale image version overwrote newer cached image");
        }
        // Reconcile snapshot with older snapshotVersion (3 < 5) must preserve fresh v5 image!
        NSArray<NSDictionary *> *merged = [host mergedPanelItems:@[@{@"id": @77, @"pid": @701, @"name": @"Clock", @"image": pngOld}] snapshotVersion:3];
        if (![merged[0][@"image"] isEqualToString:pngV5]) {
            fail(@"P2-15: older panel snapshot overwrote newer async capture");
        }
        [host pruneCachedImages:@[@{@"id": @77, @"pid": @701}] version:6];
        if ([host cachedImageForID:77 pid:701] != nil) {
            fail(@"P2-16: pruneCachedImages did not evict cached image");
        }
        // Late async capture at version 6 (<= tombstone 6) must NOT resurrect evicted image!
        [host updatePanelButtonImageForID:77 pid:701 dataURL:pngV5 version:6];
        if ([host cachedImageForID:77 pid:701] != nil) {
            fail(@"R3-P2-08: late capture resurrected tombstoned pruned image");
        }
        // Newer live item at version 7 (> tombstone 6) is accepted!
        [host updatePanelButtonImageForID:77 pid:701 dataURL:pngV5 version:7];
        if ([host cachedImageForID:77 pid:701] == nil) {
            fail(@"R3-P2-08: newer capture after tombstone was unexpectedly rejected");
        }
        // Out-of-order stale prune at version 6 (< current v7) MUST NOT evict the v7 image!
        [host pruneCachedImages:@[@{@"id": @77, @"pid": @701}] version:6];
        if ([host cachedImageForID:77 pid:701] == nil) {
            fail(@"R3-P2-08: stale out-of-order prune (v6 < v7) wiped newer cached image");
        }
        // Newer prune at version 8 (>= v7) MUST evict and block <= v8!
        [host pruneCachedImages:@[@{@"id": @77, @"pid": @701}] version:8];
        if ([host cachedImageForID:77 pid:701] != nil) {
            fail(@"R3-P2-08: newer prune (v8) did not evict cached image");
        }
        [host updatePanelButtonImageForID:77 pid:701 dataURL:pngV5 version:8];
        if ([host cachedImageForID:77 pid:701] != nil) {
            fail(@"R3-P2-08: capture at tombstone v8 resurrected pruned image");
        }
        // R6-P2-09 & R7-P2-06: imageForItem returns nil AND live overflow/search buttons + panelItems clear stale NSImage on prune & reuse!
        host.panelSnapshotVersion = 8;
        if ([host imageForItem:@{@"id": @77, @"pid": @701, @"image": pngV5}] != nil) {
            fail(@"R6-P2-09: imageForItem resurrected tombstoned image on search/panel rebuild");
        }
        // Real overflow button prune + reuse clearing test (R8-P2-12: dark-mode independent — explicitly test BOTH reuse AND appearance-mismatch rebuild!):
        NSView *ovRoot = [[NSView alloc] initWithFrame:NSMakeRect(0, 0, 200, 44)];
        NSScrollView *ovScroll = [[NSScrollView alloc] initWithFrame:NSMakeRect(0, 0, 200, 44)];
        [ovRoot addSubview:ovScroll];
        host.searchMode = NO;
        host.overflowScrollView = ovScroll;
        host.overflowIdentities = @[@[@78, @702]];
        host.overflowNotice = @"";
        host.panelNotice = @"";
        BOOL currentDark = host.panelIsDark;
        host.overflowDark = currentDark;
        host.panelItems = @[@{@"id": @78, @"pid": @702, @"name": @"Audio", @"owner": @"Audio", @"section": @"hidden", @"image": pngV5}];
        MBItemButton *ovBtn = [[MBItemButton alloc] initWithFrame:NSMakeRect(0, 0, 32, 32)];
        ovBtn.tag = 78;
        ovBtn.itemPID = 702;
        ovBtn.toolTip = @"Audio";
        [host.panelButtons removeAllObjects];
        [host.panelButtons addObject:ovBtn];
        [host updatePanelButtonImageForID:78 pid:702 dataURL:pngV5 version:10];
        if (ovBtn.image == nil) fail(@"R7-P2-06: positive control failed — overflow button should have NSImage after update");
        if (ovBtn.imagePosition != NSImageOnly) fail(@"asynchronous capture switched overflow button to native image sizing");
        [host applyImage:nil itemName:@"Audio" toButton:ovBtn];
        for (int n = 0; n < 2; n++) {
            [host applyImage:art itemName:@"Audio" toButton:ovBtn];
            if (ovBtn.imagePosition != NSImageOnly || ovBtn.title.length) fail(@"overflow refresh changed icon layout");
        }
        [host pruneCachedImages:@[@{@"id": @78, @"pid": @702}] version:11];
        if (ovBtn.image != nil || ovBtn.imagePosition != NSNoImage || ![ovBtn.title isEqualToString:@"AU"] || host.panelItems[0][@"image"] != nil) {
            fail(@"R7-P2-06: pruneCachedImages did not clear overflow button image/placeholder or panelItems entry");
        }
        // Path 1 (Reuse): matching appearance MUST reuse the exact ovBtn instance AND clear stale NSImage!
        host.panelSnapshotVersion = 11;
        host.panelItems = @[@{@"id": @78, @"pid": @702, @"name": @"Audio", @"owner": @"Audio", @"section": @"hidden", @"image": pngV5}];
        ovBtn.image = [NSImage imageWithSystemSymbolName:@"circle" accessibilityDescription:nil]; // simulate stale retained NSImage
        [host reconcileOverflowPanel];
        if (host.panelButtons.count != 1 || host.panelButtons[0] != ovBtn) {
            fail(@"R8-P2-12: matching-appearance reconcileOverflowPanel did not reuse existing button instance");
        }
        if (ovBtn.image != nil || ovBtn.imagePosition != NSNoImage) {
            fail(@"R7-P2-06: reconcileOverflowPanel reused button failed to clear stale NSImage when imageForItem returned nil");
        }
        // Path 2 (Appearance change rebuild): inverted overflowDark MUST rebuild panel with a fresh button and nil image!
        host.overflowDark = !currentDark;
        [host reconcileOverflowPanel];
        if (host.panelButtons.count != 1 || host.panelButtons[0] == ovBtn || host.panelButtons[0].image != nil || host.overflowDark != currentDark) {
            fail(@"R8-P2-12: appearance-mismatch reconcileOverflowPanel failed to rebuild fresh button cleanly");
        }
        host.overflowScrollView = nil;
        host.overflowIdentities = nil;

        // Real search row button prune + reuse clearing test:
        NSScrollView *srScroll = [[NSScrollView alloc] initWithFrame:NSMakeRect(0, 0, 344, 120)];
        NSView *srDoc = [[NSView alloc] initWithFrame:NSMakeRect(0, 0, 344, 120)];
        srScroll.documentView = srDoc;
        host.searchScrollView = srScroll;
        host.searchResults = srDoc;
        host.lastSearchQuery = nil;
        host.panelNotice = @"";
        host.panelSnapshotVersion = 12;
        host.panelItems = @[@{@"id": @79, @"pid": @703, @"name": @"Wifi", @"owner": @"ControlCenter", @"section": @"hidden", @"image": pngV5}];
        [host updatePanelButtonImageForID:79 pid:703 dataURL:pngV5 version:12];
        [host rebuildSearchResults:@""];
        if (host.panelButtons.count != 1 || host.panelButtons[0].image == nil) {
            fail(@"R7-P2-06: positive control failed — search row button should have NSImage");
        }
        [host pruneCachedImages:@[@{@"id": @79, @"pid": @703}] version:13];
        if (host.panelButtons[0].image != nil) {
            fail(@"R7-P2-06: pruneCachedImages did not clear search row button image");
        }
        host.panelSnapshotVersion = 13;
        host.panelItems = @[@{@"id": @79, @"pid": @703, @"name": @"Wifi", @"owner": @"ControlCenter", @"section": @"hidden", @"image": pngV5}];
        host.panelButtons[0].image = [NSImage imageWithSystemSymbolName:@"circle" accessibilityDescription:nil];
        [host rebuildSearchResults:@""]; // same query "" -> button reuse fast path!
        if (host.panelButtons[0].image != nil) {
            fail(@"R7-P2-06: rebuildSearchResults button reuse failed to clear stale NSImage when imageForItem returned nil");
        }
        // R7-P2-04 & R8-P2-09: rockshin_mb_update_panel_button_image — test BOTH negative (stale/stopped) AND positive valid-lifecycle control!
        host.lifecycleGen = 35;
        host.control = stubControl;
        rockshin_mb_test_set_input_gate(35, 1);
        rockshin_mb_update_panel_button_image(79, 703, pngV5.UTF8String, 99, 34); // stale lifecycle 34 != 35
        [[NSRunLoop mainRunLoop] runUntilDate:[NSDate dateWithTimeIntervalSinceNow:0.02]];
        if ([host cachedImageForID:79 pid:703] != nil) {
            fail(@"R7-P2-04: stale lifecycleGen queued update_panel_button_image was not dropped");
        }
        // Positive control: active lifecycleGen 35 MUST populate cachedImageForID!
        rockshin_mb_update_panel_button_image(79, 703, pngV5.UTF8String, 100, 35);
        [[NSRunLoop mainRunLoop] runUntilDate:[NSDate dateWithTimeIntervalSinceNow:0.02]];
        if ([host cachedImageForID:79 pid:703] == nil) {
            fail(@"R8-P2-09: positive control failed — valid active lifecycleGen 35 rockshin_mb_update_panel_button_image did not update cache");
        }
        [host pruneCachedImages:@[@{@"id": @79, @"pid": @703}] version:101];
        // Terminal RevokeInput MUST drop queued update_panel_button_image even while host.control is still alive (deferred quit restore)!
        rockshin_mb_revoke_input(35, (1ULL << 63) | 1, 1);
        rockshin_mb_update_panel_button_image(79, 703, pngV5.UTF8String, 102, 35);
        [[NSRunLoop mainRunLoop] runUntilDate:[NSDate dateWithTimeIntervalSinceNow:0.02]];
        if ([host cachedImageForID:79 pid:703] != nil) {
            fail(@"R8-P2-02: terminal RevokeInput did not block queued update_panel_button_image");
        }
        host.control = nil;
        rockshin_mb_update_panel_button_image(79, 703, pngV5.UTF8String, 103, 35); // stopped (!host.control)
        [[NSRunLoop mainRunLoop] runUntilDate:[NSDate dateWithTimeIntervalSinceNow:0.02]];
        if ([host cachedImageForID:79 pid:703] != nil) {
            fail(@"R7-P2-04: stopped host accepted queued update_panel_button_image");
        }
        host.searchScrollView = nil;
        host.searchResults = nil;
        [host.panelButtons removeAllObjects];
        // R5-P2-11 & R6-P2-12: Pruning >512 tombstones with strictly increasing versions guarantees
        // the oldest tombstone (9000, v100) is ACTUALLY evicted from panelImageVersions while advancing
        // panelImageTombstoneFloor so stale late captures <= floor are STILL rejected and > floor accepted!
        for (int i = 0; i < 550; i++) {
            [host pruneCachedImages:@[@{@"id": @(9000 + i), @"pid": @(9000 + i)}] version:(uint64_t)(100 + i)];
        }
        if (host.panelImageVersions[@[@9000, @9000]] != nil) {
            fail(@"R6-P2-12: expected oldest tombstone (9000, v100) to be evicted from panelImageVersions during compaction");
        }
        if (host.panelImageTombstoneFloor < 100) {
            fail([NSString stringWithFormat:@"R6-P2-12: expected panelImageTombstoneFloor >= 100 after compaction, got %llu", host.panelImageTombstoneFloor]);
        }
        uint64_t floorVer = host.panelImageTombstoneFloor;
        [host updatePanelButtonImageForID:9000 pid:9000 dataURL:pngV5 version:floorVer];
        if ([host cachedImageForID:9000 pid:9000] != nil) {
            fail(@"R5-P2-11: evicted tombstone allowed stale capture (<= floor) to resurrect");
        }
        [host updatePanelButtonImageForID:9000 pid:9000 dataURL:pngV5 version:floorVer + 1];
        if ([host cachedImageForID:9000 pid:9000] == nil) {
            fail(@"R5-P2-11: newer capture (> floor) was rejected after tombstone compaction");
        }

        // 11. R3-P2-10 & R4-P2-04: search scroll position is preserved AND sectionTag relocalizes on button reuse!
        NSScrollView *scroll = [[NSScrollView alloc] initWithFrame:NSMakeRect(0, 0, 344, 120)];
        NSView *doc = [[NSView alloc] initWithFrame:NSMakeRect(0, 0, 344, 400)];
        scroll.documentView = doc;
        host.searchScrollView = scroll;
        host.searchResults = doc;
        host.lastSearchQuery = nil;
        host.panelNotice = @"";
        host.strings = @{@"隐藏": @"隐藏"};
        NSMutableArray *many = [NSMutableArray new];
        for (int i = 1; i <= 12; i++) {
            [many addObject:@{@"id": @(i), @"pid": @(200 + i), @"name": [NSString stringWithFormat:@"Item%d", i], @"owner": @"Owner", @"section": @"hidden"}];
        }
        host.panelItems = many;
        [host rebuildSearchResults:@""];
        if (host.panelButtons.count != 12 || ![host.panelButtons[0].sectionTag isEqualToString:@"隐藏"]) {
            fail([NSString stringWithFormat:@"R4-P2-04: expected initial Chinese sectionTag='隐藏', got '%@'", host.panelButtons.firstObject.sectionTag]);
        }
        [scroll.contentView scrollToPoint:NSMakePoint(0, 96)];
        [scroll reflectScrolledClipView:scroll.contentView];
        CGFloat beforeY = scroll.contentView.bounds.origin.y;
        // Switch UI language to English and reconcile unchanged result list: scroll MUST stay AND sectionTag MUST update!
        host.strings = @{@"隐藏": @"Hidden"};
        [host rebuildSearchResults:@""];
        CGFloat afterY = scroll.contentView.bounds.origin.y;
        if (fabs(afterY - beforeY) > 1.0) {
            fail([NSString stringWithFormat:@"R3-P2-10: poll reconcile reset search scroll y from %.1f to %.1f", beforeY, afterY]);
        }
        if (![host.panelButtons[0].sectionTag isEqualToString:@"Hidden"]) {
            fail([NSString stringWithFormat:@"R4-P2-04: reused search button kept stale sectionTag '%@' instead of 'Hidden'", host.panelButtons[0].sectionTag]);
        }
        host.searchScrollView = nil;
        host.searchResults = nil;

        // 12. R3-P2-12, R3-P2-13 & R3-P2-16: own-names JSON, early AX pin API, and ACTIVE-control
        //     assessment generation guard (stale gen rejected AND fresh gen accepted while control != nil!).
        char *ownNamesRaw = rockshin_mb_agent_own_names();
        if (!ownNamesRaw) fail(@"R3-P2-12: rockshin_mb_agent_own_names returned NULL");
        id ownNames = MBParseJSONCString(ownNamesRaw);
        free(ownNamesRaw);
        if (![ownNames isKindOfClass:NSArray.class]) {
            fail(@"R3-P2-12: rockshin_mb_agent_own_names did not return JSON array");
        }
        // Early AX pin contract: pinning unknown/0 handle returns 0 safely and unpinning is a safe no-op.
        if (rockshin_mb_agent_pin_handle(0) != 0) fail(@"R3-P2-13: pin_handle(0) must return 0");
        if (rockshin_mb_agent_pin_handle(999999) != 0) fail(@"R3-P2-13: pin_handle(missing) must return 0");
        rockshin_mb_agent_unpin_handle(999999);

        // R5-P2-15: Inject isolated in-process fake activator so smoke tests NEVER touch live OS MenuBarAgent!
        smokeActivatorCalls = 0;
        smokeInvalidatorCalls = 0;
        rockshin_mb_agent_set_test_activator(smokeFakeActivator, smokeFakeInvalidator);

        // Active control: stale gen=15 MUST return 0, fresh gen=21 MUST return 1 (and call fake activator once)!
        host.control = stubControl;
        rockshin_mb_agent_clear_assessment(20);
        int staleApply = rockshin_mb_agent_apply_assessment("{\"allowedSystem\":[],\"allowedBundles\":[]}", 15, 0.05, 0);
        if (staleApply != 0 || smokeActivatorCalls != 0) {
            fail(@"R3-P2-16: stale rockshin_mb_agent_apply_assessment(gen=15 <= 20) with active control must return 0");
        }
        int freshApply = rockshin_mb_agent_apply_assessment("{\"allowedSystem\":[],\"allowedBundles\":[]}", 21, 0.05, 0);
        if (freshApply != 1 || smokeActivatorCalls != 1) {
            fail(@"R3-P2-16: fresh rockshin_mb_agent_apply_assessment(gen=21 > 20) with active control must return 1");
        }
        // Drain main queue so async fake completion commits mbActiveAssessment, then clear -> invalidator MUST run!
        [[NSRunLoop mainRunLoop] runUntilDate:[NSDate dateWithTimeIntervalSinceNow:0.02]];
        rockshin_mb_agent_clear_assessment(22);
        if (smokeInvalidatorCalls < 1) {
            fail(@"R5-P2-15: rockshin_mb_agent_clear_assessment did not invalidate fake assertion");
        }
        // R7-P1-06: Exercise wait=1 on background thread for BOTH async accept (returns 1) AND async reject (returns 0)!
        __block int waitAcceptRes = -1, waitRejectRes = -1;
        dispatch_semaphore_t waitSem = dispatch_semaphore_create(0);
        smokeActivatorFail = NO;
        dispatch_async(dispatch_get_global_queue(QOS_CLASS_USER_INITIATED, 0), ^{
            waitAcceptRes = rockshin_mb_agent_apply_assessment("{\"allowedSystem\":[],\"allowedBundles\":[]}", 23, 0.5, 1);
            dispatch_semaphore_signal(waitSem);
        });
        while (dispatch_semaphore_wait(waitSem, DISPATCH_TIME_NOW) != 0) {
            [[NSRunLoop mainRunLoop] runUntilDate:[NSDate dateWithTimeIntervalSinceNow:0.005]];
        }
        if (waitAcceptRes != 1) {
            fail([NSString stringWithFormat:@"R7-P1-06: wait=1 async accept expected 1, got %d", waitAcceptRes]);
        }
        smokeActivatorFail = YES;
        dispatch_async(dispatch_get_global_queue(QOS_CLASS_USER_INITIATED, 0), ^{
            waitRejectRes = rockshin_mb_agent_apply_assessment("{\"allowedSystem\":[],\"allowedBundles\":[]}", 24, 0.5, 1);
            dispatch_semaphore_signal(waitSem);
        });
        while (dispatch_semaphore_wait(waitSem, DISPATCH_TIME_NOW) != 0) {
            [[NSRunLoop mainRunLoop] runUntilDate:[NSDate dateWithTimeIntervalSinceNow:0.005]];
        }
        smokeActivatorFail = NO;
        if (waitRejectRes != 0) {
            fail([NSString stringWithFormat:@"R7-P1-06: wait=1 async reject expected 0, got %d", waitRejectRes]);
        }
        rockshin_mb_agent_clear_assessment(25);
        host.control = nil;
        int inactiveApply = rockshin_mb_agent_apply_assessment("{\"allowedSystem\":[],\"allowedBundles\":[]}", 26, 0.05, 0);
        if (inactiveApply != 0 || smokeActivatorCalls != 3) {
            fail(@"R3-P2-16: rockshin_mb_agent_apply_assessment without active control must return 0");
        }
        rockshin_mb_agent_set_test_activator(NULL, NULL);

        // 13. R3-P2-11: cached non-live toggle item must NOT be used as live panel anchor even if width > 0!
        CGFloat anchorX = 123.0;
        host.panelItems = @[@{@"toggle": @YES, @"live": @NO, @"x": @900.0, @"width": @28.0}];
        if ([host liveToggleAnchorX:&anchorX] || fabs(anchorX - 123.0) > 0.1) {
            fail(@"R3-P2-11: non-live cached toggle item was erroneously used as anchor");
        }
        host.panelItems = @[@{@"toggle": @YES, @"live": @YES, @"x": @900.0, @"width": @28.0}];
        if (![host liveToggleAnchorX:&anchorX] || fabs(anchorX - 914.0) > 0.1) {
            fail([NSString stringWithFormat:@"R3-P2-11: live toggle item anchor expected 914.0, got %.1f", anchorX]);
        }

        // 14. R11-P1-3 REAL AppKit main-thread native fixture:
        // Background thread calls rockshin_mb_stop_ui(90, -1), which parks inside MBMain waiting on
        // dispatch_get_main_queue(). Directly ON THE MAIN THREAD (without pumping the runloop!),
        // simulate SessionEnding calling rockshin_mb_stop_ui(91, -1): MUST execute immediately on
        // the main thread without deadlocking, advance lifecycleGen to 91, and leave the later
        // unblocked background stop_ui(90, -1) as a monotonic no-op!
        dispatch_semaphore_t bgStopStarted = dispatch_semaphore_create(0);
        dispatch_semaphore_t bgStopFinished = dispatch_semaphore_create(0);
        __block int bgStopRes = 0;
        dispatch_async(dispatch_get_global_queue(QOS_CLASS_USER_INITIATED, 0), ^{
            dispatch_semaphore_signal(bgStopStarted);
            bgStopRes = rockshin_mb_stop_ui(90, -1);
            dispatch_semaphore_signal(bgStopFinished);
        });
        if (dispatch_semaphore_wait(bgStopStarted, dispatch_time(DISPATCH_TIME_NOW, 2 * NSEC_PER_SEC)) != 0) {
            fail(@"R11-P1-3: background stop thread did not start");
        }
        [NSThread sleepForTimeInterval:0.03]; // allow background thread to block on dispatch_sync(main_queue)
        if (!NSThread.isMainThread) fail(@"R11-P1-3: smoke fixture must run on the AppKit main thread");
        if (rockshin_mb_stop_ui(91, -1) != 1 || host.lifecycleGen != 91) {
            fail([NSString stringWithFormat:@"R11-P1-3: main-thread SessionEnding stop_ui(91) failed (lc=%llu)", host.lifecycleGen]);
        }
        NSDate *bgStopDeadline = [NSDate dateWithTimeIntervalSinceNow:2.0];
        while (dispatch_semaphore_wait(bgStopFinished, DISPATCH_TIME_NOW) != 0) {
            if ([bgStopDeadline timeIntervalSinceNow] <= 0) {
                fail(@"R11-P1-3: parked background stop_ui(90) did not complete after main runloop resumed");
            }
            [[NSRunLoop mainRunLoop] runUntilDate:[NSDate dateWithTimeIntervalSinceNow:0.01]];
        }
        if (bgStopRes != 1 || host.lifecycleGen != 91) {
            fail([NSString stringWithFormat:@"R11-P1-3: stale background stop_ui(90) regressed lifecycleGen to %llu (res=%d)", host.lifecycleGen, bgStopRes]);
        }
        // R11-P2-2 & R12-P2-B native check: after a newer lifecycle 92 activates input & capture,
        // neither stale stop_ui(90) NOR stale revoke_input(90, 0, 1) may disable lifecycle 92's gates!
        host.lifecycleGen = 92;
        rockshin_mb_test_set_input_gate(92, 1);
        rockshin_mb_revoke_input(90, 0, 1);
        if (!MBCaptureAllowed(92) || !MBInputAllowed(92)) {
            fail([NSString stringWithFormat:@"R12-P2-B: stale revoke_input(90) clobbered newer lifecycle 92 (cap=%d inp=%d)",
                  MBCaptureAllowed(92), MBInputAllowed(92)]);
        }
        if (rockshin_mb_stop_ui(90, -1) != 1) {
            fail(@"R11-P2-2: stale stop_ui(90) unexpectedly returned 0");
        }
        if (!MBCaptureAllowed(92) || !MBInputAllowed(92) || host.lifecycleGen != 92) {
            fail([NSString stringWithFormat:@"R11-P2-2: stale stop_ui(90) clobbered newer lifecycle 92 (cap=%d inp=%d lc=%llu)",
                  MBCaptureAllowed(92), MBInputAllowed(92), host.lifecycleGen]);
        }

        return 0;
    }
}

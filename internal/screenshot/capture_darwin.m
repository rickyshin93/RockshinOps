#import "shot.h"
#import <ScreenCaptureKit/ScreenCaptureKit.h>

bool shotPermission(bool request, bool declined) {
    BOOL allowed = CGPreflightScreenCaptureAccess();
    if (!request || (allowed && !declined))
        return allowed;
    if (allowed || !CGRequestScreenCaptureAccess()) {
        [NSWorkspace.sharedWorkspace
            openURL:
                [NSURL URLWithString:@"x-apple.systempreferences:com.apple.preference.security?Privacy_ScreenCapture"]];
        return false;
    }
    return CGPreflightScreenCaptureAccess();
}

bool shotShiftPressed(void) {
    return (NSEvent.modifierFlags & NSEventModifierFlagShift) != 0;
}

@interface RSCapture : NSObject
@property(nonatomic) RSCaptureMode mode;
@property(nonatomic, copy) NSDictionary *recording;
@property(nonatomic) uint64_t owner;
@property(nonatomic, copy) NSDictionary *labels;
@property(nonatomic, copy) NSArray *languages;
@property(nonatomic) NSUInteger maxScrollPixels, scrollIntervalMs;
@property(nonatomic, strong) NSMutableArray<RSOverlay *> *panels;
@property(nonatomic, strong) NSMutableDictionary<NSNumber *, RSBitmap *> *frames;
@property(nonatomic, copy) NSArray<NSValue *> *windows;
@property(nonatomic, strong) NSRunningApplication *previous;
@property(nonatomic, strong) id displayObserver;
@property(nonatomic, strong) id activationObserver;
@end
@implementation RSCapture
@end

static RSCapture *active;

void shotDismiss(uint64_t owner) {
    if (active.owner != owner)
        return;
    RSCapture *session = active;
    active = nil;
    [NSNotificationCenter.defaultCenter removeObserver:session.displayObserver];
    if (session.activationObserver)
        [NSWorkspace.sharedWorkspace.notificationCenter removeObserver:session.activationObserver];
    BOOL ownsFocus = NSApp.active && [NSApp.keyWindow isKindOfClass:RSOverlay.class];
    for (RSOverlay *panel in session.panels) {
        [panel orderOut:nil];
        panel.contentView = nil;
        [panel close];
    }
    NSRunningApplication *previous = session.previous;
    if (ownsFocus && previous && !previous.terminated && !previous.active &&
        [NSWorkspace.sharedWorkspace.frontmostApplication isEqual:NSRunningApplication.currentApplication]) {
        [previous activateWithOptions:0];
    }
}

static void fail(uint64_t owner, NSString *key) {
    if (active.owner != owner)
        return;
    NSString *message = active.labels[key];
    goShotEnd(owner);
    RSNotice(message);
}

static void failCapture(uint64_t owner, NSError *error) {
    BOOL denied = [error.domain isEqual:SCStreamErrorDomain] && error.code == SCStreamErrorUserDeclined;
    if (denied && active.owner == owner)
        goShotDenied(owner);
    fail(owner, denied ? @"请在设置中允许屏幕录制后再截图" : @"截图失败，请重试");
}

static NSArray *windowRects(NSSet *excluded) {
    NSArray *windows = CFBridgingRelease(CGWindowListCopyWindowInfo(
        kCGWindowListOptionOnScreenOnly | kCGWindowListExcludeDesktopElements, kCGNullWindowID));
    NSMutableArray *rects = [NSMutableArray array];
    for (NSDictionary *info in windows) {
        if ([excluded containsObject:info[(id)kCGWindowNumber]] || [info[(id)kCGWindowAlpha] doubleValue] <= 0 ||
            [info[(id)kCGWindowLayer] integerValue] != 0)
            continue;
        CGRect r;
        if (CGRectMakeWithDictionaryRepresentation((__bridge CFDictionaryRef)info[(id)kCGWindowBounds], &r) &&
            !CGRectIsEmpty(r))
            [rects addObject:[NSValue valueWithRect:r]];
    }
    return rects;
}

static NSNumber *displayID(NSScreen *screen) { return screen.deviceDescription[@"NSScreenNumber"]; }

static void present(uint64_t owner) {
    if (active.owner != owner || !goShotReady(owner))
        return;
    NSPoint mouse = NSEvent.mouseLocation;
    RSOverlay *key = nil;
    for (NSScreen *screen in NSScreen.screens) {
        NSRect f = screen.frame;
        RSBitmap *image = active.frames[displayID(screen)];
        if (!image) {
            failCapture(owner, nil);
            return;
        }
        RSOverlay *panel =
            [[RSOverlay alloc] initWithContentRect:f
                                         styleMask:NSWindowStyleMaskBorderless | NSWindowStyleMaskNonactivatingPanel
                                           backing:NSBackingStoreBuffered
                                             defer:NO];
        panel.releasedWhenClosed = NO;
        panel.level = NSStatusWindowLevel + 1;
        panel.becomesKeyOnlyIfNeeded = NO;
        panel.hidesOnDeactivate = NO;
        panel.hasShadow = NO;
        panel.animationBehavior = NSWindowAnimationBehaviorNone;
        panel.collectionBehavior = NSWindowCollectionBehaviorCanJoinAllSpaces |
                                   NSWindowCollectionBehaviorFullScreenAuxiliary | NSWindowCollectionBehaviorStationary;
        panel.acceptsMouseMovedEvents = YES;
        [panel setFrame:f display:NO];
        RSCanvas *view = [[RSCanvas alloc] initWithFrame:(NSRect){NSZeroPoint, f.size}];
        view.owner = owner;
        view.labels = active.labels;
        view.capturePanels = active.panels;
        view.captureMode = active.mode;
        view.recording = active.recording;
        view.languages = active.languages;
        view.maxScrollPixels = active.maxScrollPixels;
        view.scrollIntervalMs = active.scrollIntervalMs;
        view.frameImage = image;
        view.windows = active.windows;
        view.primaryTop = NSMaxY(NSScreen.screens.firstObject.frame);
        panel.contentView = view;
        [active.panels addObject:panel];
        if (NSPointInRect(mouse, f))
            key = panel;
    }
    [active.frames removeAllObjects];
    // A nonactivating panel can take focus later through its text editor.
    if (!NSApp.active) {
        NSWorkspace *workspace = NSWorkspace.sharedWorkspace;
        active.previous = workspace.frontmostApplication;
        active.activationObserver = [workspace.notificationCenter
            addObserverForName:NSWorkspaceDidActivateApplicationNotification
                        object:nil
                         queue:NSOperationQueue.mainQueue
                    usingBlock:^(NSNotification *note) {
                        NSRunningApplication *app = note.userInfo[NSWorkspaceApplicationKey];
                        if (active.owner == owner && ![app isEqual:NSRunningApplication.currentApplication])
                            active.previous = nil;
                    }];
    }
    for (RSOverlay *panel in active.panels)
        [panel orderFrontRegardless];
    if (!key)
        key = active.panels.firstObject;
    [key makeKeyWindow];
    RSCanvas *canvas = (RSCanvas *)key.contentView;
    [key makeFirstResponder:canvas];
    [canvas track:[canvas convertPoint:key.mouseLocationOutsideOfEventStream fromView:nil]];
}

static void requestFrames(uint64_t owner, SCShareableContent *content, NSSet *excluded) {
    NSArray<NSScreen *> *screens = NSScreen.screens;
    if (!screens.count) {
        failCapture(owner, nil);
        return;
    }
    NSMutableArray *skip = [NSMutableArray array];
    for (SCWindow *w in content.windows)
        if ([excluded containsObject:@(w.windowID)])
            [skip addObject:w];
    active.windows = windowRects(excluded);
    for (NSScreen *screen in screens) {
        NSNumber *identifier = displayID(screen);
        SCDisplay *display = nil;
        for (SCDisplay *d in content.displays)
            if (d.displayID == identifier.unsignedIntValue) {
                display = d;
                break;
            }
        if (!display) {
            failCapture(owner, nil);
            return;
        }
        SCContentFilter *filter = [[SCContentFilter alloc] initWithDisplay:display excludingWindows:skip];
        filter.includeMenuBar = YES;
        SCStreamConfiguration *cfg = [SCStreamConfiguration new];
        cfg.width = llround(filter.contentRect.size.width * filter.pointPixelScale);
        cfg.height = llround(filter.contentRect.size.height * filter.pointPixelScale);
        cfg.showsCursor = NO;
        cfg.captureDynamicRange = SCCaptureDynamicRangeSDR;
        cfg.colorSpaceName =
            CGColorSpaceIsWideGamutRGB(screen.colorSpace.CGColorSpace) ? kCGColorSpaceDisplayP3 : kCGColorSpaceSRGB;
        NSSize size = screen.frame.size;
        [SCScreenshotManager captureImageWithFilter:filter
                                      configuration:cfg
                                  completionHandler:^(CGImageRef cg, NSError *error) {
                                      RSBitmap *image = [[RSBitmap alloc] initWithImage:cg size:size];
                                      dispatch_async(dispatch_get_main_queue(), ^{
                                          if (owner != active.owner)
                                              return;
                                          if (error || !image) {
                                              failCapture(owner, error);
                                              return;
                                          }
                                          active.frames[identifier] = image;
                                          if (active.frames.count == screens.count)
                                              present(owner);
                                      });
                                  }];
    }
}

void shotStart(uint64_t owner, uintptr_t launcher, const char *config) {
    NSDictionary *options = [NSJSONSerialization JSONObjectWithData:[NSData dataWithBytes:config length:strlen(config)]
                                                            options:0
                                                              error:nil];
    active = [RSCapture new];
    active.owner = owner;
    active.mode = [options[@"mode"] isEqual:@"record"] ? RSRecordMode :
                  [options[@"mode"] isEqual:@"scroll"] ? RSScrollMode : RSStillMode;
    active.recording = options[@"recording"];
    active.labels = options[@"labels"];
    active.languages = options[@"languages"];
    active.maxScrollPixels = [options[@"maxScrollPixels"] unsignedIntegerValue];
    active.scrollIntervalMs = [options[@"scrollIntervalMs"] unsignedIntegerValue];
    active.panels = [NSMutableArray array];
    active.frames = [NSMutableDictionary dictionary];
    active.displayObserver =
        [NSNotificationCenter.defaultCenter addObserverForName:NSApplicationDidChangeScreenParametersNotification
                                                        object:nil
                                                         queue:NSOperationQueue.mainQueue
                                                    usingBlock:^(NSNotification *note) {
                                                        fail(owner, @"显示器发生变化，请重新截图");
                                                    }];
    NSMutableSet *excluded = [RSExcludedWindows() mutableCopy];
    if (launcher)
        [excluded addObject:@([(__bridge NSWindow *)(void *)launcher windowNumber])];
    [SCShareableContent getShareableContentExcludingDesktopWindows:NO
                                               onScreenWindowsOnly:NO
                                                 completionHandler:^(SCShareableContent *content, NSError *error) {
                                                     dispatch_async(dispatch_get_main_queue(), ^{
                                                         if (active.owner != owner)
                                                             return;
                                                         if (error || !content) {
                                                             failCapture(owner, error);
                                                             return;
                                                         }
                                                         requestFrames(owner, content, excluded);
                                                     });
                                                 }];
}

NSPanel *RSFloatingPanel(NSWindow *window, NSRect frame) {
    NSPanel *panel = [[NSPanel alloc] initWithContentRect:frame
        styleMask:NSWindowStyleMaskBorderless | NSWindowStyleMaskNonactivatingPanel
        backing:NSBackingStoreBuffered defer:NO];
    panel.level = window.level + 1;
    panel.collectionBehavior = window.collectionBehavior;
    panel.hidesOnDeactivate = NO;
    panel.releasedWhenClosed = NO;
    panel.opaque = NO;
    panel.backgroundColor = NSColor.clearColor;
    panel.animationBehavior = NSWindowAnimationBehaviorNone;
    panel.contentView.appearance = [NSAppearance appearanceNamed:NSAppearanceNameAqua];
    panel.contentView.wantsLayer = YES;
    panel.contentView.layer.backgroundColor = NSColor.whiteColor.CGColor;
    panel.contentView.layer.cornerRadius = 8;
    return panel;
}

void RSRegion(RSCanvas *canvas, NSRect crop, NSArray<NSPanel *> *controls,
              void (^ready)(SCContentFilter *, SCStreamConfiguration *)) {
    uint64_t owner = canvas.owner;
    NSScreen *screen = canvas.window.screen;
    NSNumber *identifier = displayID(screen);
    NSRect pixels = [canvas.frameImage pixels:crop];
    NSMutableSet *overlays = [NSMutableSet setWithObject:@(canvas.window.windowNumber)];
    for (NSPanel *panel in controls)
        [overlays addObject:@(panel.windowNumber)];
    [SCShareableContent getShareableContentExcludingDesktopWindows:NO onScreenWindowsOnly:NO
        completionHandler:^(SCShareableContent *content, NSError *error) {
            dispatch_async(dispatch_get_main_queue(), ^{
                NSMutableArray *skip = [NSMutableArray array];
                NSSet *pins = RSExcludedWindows();
                for (SCWindow *w in content.windows) {
                    NSNumber *key = @(w.windowID);
                    if ([overlays containsObject:key] || [pins containsObject:key])
                        [skip addObject:w];
                    [overlays removeObject:key];
                }
                SCDisplay *display = nil;
                for (SCDisplay *d in content.displays)
                    if (d.displayID == identifier.unsignedIntValue)
                        display = d;
                if (error || !display || overlays.count) {
                    if ([error.domain isEqual:SCStreamErrorDomain] && error.code == SCStreamErrorUserDeclined)
                        goShotDenied(owner);
                    ready(nil, nil);
                    return;
                }
                SCContentFilter *filter = [[SCContentFilter alloc] initWithDisplay:display excludingWindows:skip];
                filter.includeMenuBar = YES;
                SCStreamConfiguration *cfg = [SCStreamConfiguration new];
                cfg.sourceRect = crop;
                cfg.width = NSWidth(pixels);
                cfg.height = NSHeight(pixels);
                cfg.showsCursor = NO;
                cfg.captureDynamicRange = SCCaptureDynamicRangeSDR;
                cfg.colorSpaceName = CGColorSpaceIsWideGamutRGB(screen.colorSpace.CGColorSpace)
                                         ? kCGColorSpaceDisplayP3 : kCGColorSpaceSRGB;
                ready(filter, cfg);
            });
        }];
}

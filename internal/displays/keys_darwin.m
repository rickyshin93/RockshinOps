#import <Cocoa/Cocoa.h>
#import <CoreAudio/CoreAudio.h>
#import <IOKit/hidsystem/ev_keymap.h>
#import <IOKit/hidsystem/IOLLEvent.h>
#import <stdatomic.h>

extern int rockshinDisplayKey(uint32_t, int, int);
extern void rockshinDisplayChanged(void);

static CFMachPortRef tap;
static CFRunLoopSourceRef source;
static atomic_uint held;
static const AudioObjectPropertyAddress outputProperty = {
    kAudioHardwarePropertyDefaultOutputDevice, kAudioObjectPropertyScopeGlobal, kAudioObjectPropertyElementMain
};

static void screensChanged(CGDirectDisplayID display, CGDisplayChangeSummaryFlags flags, void *ctx) {
    if (!(flags & kCGDisplayBeginConfigurationFlag)) rockshinDisplayChanged();
}

static OSStatus outputChanged(AudioObjectID object, UInt32 count, const AudioObjectPropertyAddress *props, void *ctx) {
    rockshinDisplayChanged();
    return noErr;
}

static bool handleKey(uint32_t data, CGEventFlags flags) {
    int key = data >> 16, state = (data >> 8) & 0xff;
    int code, direction;
    switch (key) {
        case NX_KEYTYPE_BRIGHTNESS_UP:   code = 0x10; direction = 1; break;
        case NX_KEYTYPE_BRIGHTNESS_DOWN: code = 0x10; direction = -1; break;
        case NX_KEYTYPE_SOUND_UP:        code = 0x62; direction = 1; break;
        case NX_KEYTYPE_SOUND_DOWN:      code = 0x62; direction = -1; break;
        case NX_KEYTYPE_MUTE:            code = 0x62; direction = 0; break;
        default: return false;
    }
    unsigned mask = 1u << key;
    if (state == NX_KEYUP) return (atomic_fetch_and(&held, ~mask) & mask) != 0;
    if (state != NX_KEYDOWN) return false;
    bool repeat = data & 1;
    if (!repeat) atomic_fetch_and(&held, ~mask);
    if (flags & (kCGEventFlagMaskShift | kCGEventFlagMaskControl | kCGEventFlagMaskAlternate | kCGEventFlagMaskCommand)) return false;
    if (repeat && !(atomic_load(&held) & mask)) return false;
    if (repeat && !direction) return true;
    CGDirectDisplayID number = 0;
    if (code == 0x10) {
        // A system-defined keyboard event can have a zero location. Read the actual pointer.
        CGPoint point = NSEvent.mouseLocation;
        point.y = CGRectGetHeight(CGDisplayBounds(CGMainDisplayID())) - point.y;
        uint32_t count = 0;
        if (CGGetDisplaysWithPoint(point, 1, &number, &count) || !count) return false;
    }
    if (!rockshinDisplayKey(number, code, direction)) return false;
    atomic_fetch_or(&held, mask);
    return true;
}

static CGEventRef mediaKey(CGEventTapProxy proxy, CGEventType type, CGEventRef event, void *ctx) {
    if (type == kCGEventTapDisabledByTimeout || type == kCGEventTapDisabledByUserInput) {
        @synchronized (NSProcessInfo.processInfo) {
            if (tap) CGEventTapEnable(tap, true);
        }
        return event;
    }
    if (type != NX_SYSDEFINED) return event;
    @autoreleasepool {
        NSEvent *key = [NSEvent eventWithCGEvent:event];
        if (key.subtype == NX_SUBTYPE_AUX_CONTROL_BUTTONS &&
            handleKey((uint32_t)key.data1, CGEventGetFlags(event))) return NULL;
    }
    return event;
}

int display_access(void) { return AXIsProcessTrusted(); }

int display_listen(int on) {
    @autoreleasepool {
        @synchronized (NSProcessInfo.processInfo) {
            if (!on && tap) {
                CGDisplayRemoveReconfigurationCallback(screensChanged, NULL);
                AudioObjectRemovePropertyListener(kAudioObjectSystemObject, &outputProperty, outputChanged, NULL);
                CFRunLoopRemoveSource(CFRunLoopGetMain(), source, kCFRunLoopCommonModes);
                CFRelease(source);
                CFMachPortInvalidate(tap);
                CFRelease(tap);
                tap = NULL;
                atomic_store(&held, 0);
            }
            if (!on) return 0;
            if (tap) return CGEventTapIsEnabled(tap);
            CFMachPortRef next = CGEventTapCreate(kCGSessionEventTap, kCGHeadInsertEventTap,
                kCGEventTapOptionDefault, CGEventMaskBit(NX_SYSDEFINED), mediaKey, NULL);
            if (!next) return 0;
            if (CGDisplayRegisterReconfigurationCallback(screensChanged, NULL)) {
                CFRelease(next);
                return 0;
            }
            if (AudioObjectAddPropertyListener(kAudioObjectSystemObject, &outputProperty, outputChanged, NULL)) {
                CGDisplayRemoveReconfigurationCallback(screensChanged, NULL);
                CFRelease(next);
                return 0;
            }
            tap = next;
            source = CFMachPortCreateRunLoopSource(NULL, tap, 0);
            CFRunLoopAddSource(CFRunLoopGetMain(), source, kCFRunLoopCommonModes);
            CGEventTapEnable(tap, true);
            return CGEventTapIsEnabled(tap);
        }
    }
}

// Display feedback without activating RockshinOps or taking keyboard focus.
void display_feedback(int brightness, int value) {
    dispatch_async(dispatch_get_main_queue(), ^{
        static NSPanel *panel;
        static NSImageView *icon;
        static NSTextField *label;
        static NSTimer *timer;
        if (!panel) {
            panel = [[NSPanel alloc] initWithContentRect:NSMakeRect(0, 0, 116, 48)
                styleMask:NSWindowStyleMaskBorderless | NSWindowStyleMaskNonactivatingPanel
                backing:NSBackingStoreBuffered defer:NO];
            panel.opaque = NO;
            panel.backgroundColor = NSColor.clearColor;
            panel.ignoresMouseEvents = YES;
            panel.level = NSStatusWindowLevel;
            panel.collectionBehavior = NSWindowCollectionBehaviorCanJoinAllSpaces | NSWindowCollectionBehaviorFullScreenAuxiliary;
            NSVisualEffectView *view = [[NSVisualEffectView alloc] initWithFrame:panel.contentView.bounds];
            view.material = NSVisualEffectMaterialHUDWindow;
            view.state = NSVisualEffectStateActive;
            view.wantsLayer = YES;
            view.layer.cornerRadius = 14;
            view.layer.masksToBounds = YES;
            panel.contentView = view;
            icon = [[NSImageView alloc] initWithFrame:NSMakeRect(16, 12, 24, 24)];
            icon.imageScaling = NSImageScaleProportionallyUpOrDown;
            label = [NSTextField labelWithString:@""];
            label.font = [NSFont monospacedDigitSystemFontOfSize:17 weight:NSFontWeightMedium];
            label.frame = NSMakeRect(48, 13, 60, 22);
            [view addSubview:icon];
            [view addSubview:label];
        }
        NSString *symbol = brightness ? @"sun.max.fill" : (value ? @"speaker.wave.2.fill" : @"speaker.slash.fill");
        icon.image = [NSImage imageWithSystemSymbolName:symbol accessibilityDescription:nil];
        label.stringValue = value < 0 ? @"—" : [NSString stringWithFormat:@"%d%%", value];
        NSScreen *screen = NSScreen.mainScreen;
        for (NSScreen *s in NSScreen.screens) {
            if (NSPointInRect(NSEvent.mouseLocation, s.frame)) screen = s;
        }
        [panel setFrameOrigin:NSMakePoint(NSMidX(screen.frame) - 58, NSMinY(screen.visibleFrame) + 60)];
        [panel orderFrontRegardless];
        [timer invalidate];
        timer = [NSTimer scheduledTimerWithTimeInterval:1 repeats:NO block:^(NSTimer *t) { [panel orderOut:nil]; }];
    });
}

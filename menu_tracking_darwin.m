#import <AppKit/AppKit.h>
#import <QuartzCore/QuartzCore.h>
#include <stdatomic.h>

extern void rockshin_menu_did_end_tracking(void);

static id menuBeginObserver;
static id menuEndObserver;
static _Atomic int32_t menuTrackingDepth;
static BOOL menuFlushScheduled;

// Standalone CALayer sublayers on custom NSMenuItem views (such as MyGo's KeepOpen
// highlight backdrop) inherit Core Animation's 0.25s implicit CATransition on hidden
// and backgroundColor changes unless explicit null actions are installed.
static void disableKeepOpenImplicitAnimations(id menuObj) {
    if (![menuObj isKindOfClass:NSMenu.class]) return;
    static NSDictionary<NSString *, id<CAAction>> *noActions;
    if (!noActions) {
        noActions = [@{
            @"hidden": NSNull.null,
            @"backgroundColor": NSNull.null,
            @"onOrderIn": NSNull.null,
            @"onOrderOut": NSNull.null,
            @"bounds": NSNull.null,
            @"position": NSNull.null,
            @"opacity": NSNull.null,
        } retain];
    }
    NSMenu *menu = (NSMenu *)menuObj;
    for (NSMenuItem *item in menu.itemArray) {
        NSView *view = item.view;
        if (!view) continue;
        CALayer *layer = view.layer;
        for (CALayer *sublayer in layer.sublayers) {
            if (sublayer.delegate == nil && sublayer.actions != noActions) {
                sublayer.actions = noActions;
            }
        }
    }
}

void rockshin_observe_menu_tracking(void) {
    if (menuBeginObserver) return;
    NSNotificationCenter *nc = NSNotificationCenter.defaultCenter;
    menuBeginObserver = [[nc
        addObserverForName:NSMenuDidBeginTrackingNotification
                    object:nil
                     queue:nil
                usingBlock:^(NSNotification *note) {
                    atomic_fetch_add_explicit(&menuTrackingDepth, 1, memory_order_relaxed);
                    disableKeepOpenImplicitAnimations(note.object);
                }] retain];
    menuEndObserver = [[nc
        addObserverForName:NSMenuDidEndTrackingNotification
                    object:nil
                     queue:nil
                usingBlock:^(NSNotification *note) {
                    (void)note;
                    int32_t current = atomic_load_explicit(&menuTrackingDepth, memory_order_relaxed);
                    if (current > 0) {
                        current = atomic_fetch_sub_explicit(&menuTrackingDepth, 1, memory_order_relaxed) - 1;
                    }
                    if (current <= 0 && !menuFlushScheduled) {
                        menuFlushScheduled = YES;
                        CFRunLoopRef mainLoop = CFRunLoopGetMain();
                        CFRunLoopPerformBlock(mainLoop, kCFRunLoopDefaultMode, ^{
                            menuFlushScheduled = NO;
                            if (atomic_load_explicit(&menuTrackingDepth, memory_order_relaxed) <= 0) {
                                rockshin_menu_did_end_tracking();
                            }
                        });
                        CFRunLoopWakeUp(mainLoop);
                    }
                }] retain];
}

int rockshin_is_menu_tracking(void) {
    if (atomic_load_explicit(&menuTrackingDepth, memory_order_relaxed) > 0) return 1;
    NSRunLoopMode mode = NSRunLoop.mainRunLoop.currentMode;
    return (mode != nil && [mode isEqualToString:NSEventTrackingRunLoopMode]) ? 1 : 0;
}

int rockshin_is_menu_tracking_atomic(void) {
    return atomic_load_explicit(&menuTrackingDepth, memory_order_relaxed) > 0 ? 1 : 0;
}

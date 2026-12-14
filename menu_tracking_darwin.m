#import <AppKit/AppKit.h>

extern void rockshin_menu_did_end_tracking(void);

static id menuBeginObserver;
static id menuEndObserver;
static NSInteger menuTrackingDepth;
static BOOL menuFlushScheduled;

void rockshin_observe_menu_tracking(void) {
    if (menuBeginObserver) return;
    NSNotificationCenter *nc = NSNotificationCenter.defaultCenter;
    menuBeginObserver = [[nc
        addObserverForName:NSMenuDidBeginTrackingNotification
                    object:nil
                     queue:nil
                usingBlock:^(NSNotification *note) {
                    (void)note;
                    menuTrackingDepth++;
                }] retain];
    menuEndObserver = [[nc
        addObserverForName:NSMenuDidEndTrackingNotification
                    object:nil
                     queue:nil
                usingBlock:^(NSNotification *note) {
                    (void)note;
                    if (menuTrackingDepth > 0) {
                        menuTrackingDepth--;
                    }
                    if (menuTrackingDepth == 0 && !menuFlushScheduled) {
                        menuFlushScheduled = YES;
                        CFRunLoopRef mainLoop = CFRunLoopGetMain();
                        CFRunLoopPerformBlock(mainLoop, kCFRunLoopDefaultMode, ^{
                            menuFlushScheduled = NO;
                            if (menuTrackingDepth == 0) {
                                rockshin_menu_did_end_tracking();
                            }
                        });
                        CFRunLoopWakeUp(mainLoop);
                    }
                }] retain];
}

int rockshin_is_menu_tracking(void) {
    if (menuTrackingDepth > 0) return 1;
    NSRunLoopMode mode = NSRunLoop.mainRunLoop.currentMode;
    return (mode != nil && [mode isEqualToString:NSEventTrackingRunLoopMode]) ? 1 : 0;
}

#import <AppKit/AppKit.h>

extern void rockshin_app_did_hide(void);

static id appHideObserver;
static uint64_t dockGeneration;

void rockshin_observe_app_hide(void) {
    if (appHideObserver) return;
    appHideObserver = [[NSNotificationCenter.defaultCenter
        addObserverForName:NSApplicationDidHideNotification
                    object:NSApp
                     queue:NSOperationQueue.mainQueue
                usingBlock:^(NSNotification *note) {
                    (void)note;
                    rockshin_app_did_hide();
                }] retain];
}

int rockshin_is_dock_hidden(void) {
    return [NSApp activationPolicy] != NSApplicationActivationPolicyRegular ? 1 : 0;
}

void rockshin_unhide_without_activation(void) {
    if ([NSApp isHidden]) {
        [NSApp unhideWithoutActivation];
    }
}

void rockshin_cancel_dock_confirm(void) {
    dockGeneration++;
}

void rockshin_confirm_dock_visible(int wasAccessory) {
    uint64_t gen = ++dockGeneration;
    if (!wasAccessory) return;
    // Re-assert Regular policy after didFinishLaunching or NSMenu tracking unwinds,
    // avoiding the macOS race where Dock misses an immediate Accessory -> Regular switch.
    dispatch_after(dispatch_time(DISPATCH_TIME_NOW, (int64_t)(80 * NSEC_PER_MSEC)), dispatch_get_main_queue(), ^{
        if (dockGeneration != gen) return;
        [NSApp setActivationPolicy:NSApplicationActivationPolicyRegular];
        [NSApp activateIgnoringOtherApps:YES];
    });
}

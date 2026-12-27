#import <AppKit/AppKit.h>

extern void rockshin_progress_closed(uintptr_t owner);

@interface ROCUpdateProgress : NSWindow <NSWindowDelegate>
@property(nonatomic) uintptr_t owner;
@property(nonatomic, assign) NSTextField *headline;
@property(nonatomic, assign) NSTextField *detail;
@property(nonatomic, assign) NSProgressIndicator *indicator;
@property(nonatomic, assign) NSButton *cancelButton;
@end

@implementation ROCUpdateProgress
- (void)windowWillClose:(NSNotification *)notification {
    self.delegate = nil;
    [self.indicator stopAnimation:nil];
    rockshin_progress_closed(self.owner);
}
@end

uintptr_t roc_progress_create(uintptr_t owner, const char *cancel) {
    ROCUpdateProgress *window = [[ROCUpdateProgress alloc]
        initWithContentRect:NSMakeRect(0, 0, 420, 148)
                  styleMask:NSWindowStyleMaskTitled | NSWindowStyleMaskClosable | NSWindowStyleMaskMiniaturizable
                    backing:NSBackingStoreBuffered defer:NO];
    window.releasedWhenClosed = YES;
    window.collectionBehavior = NSWindowCollectionBehaviorFullScreenNone;
    window.owner = owner;
    window.delegate = window;

    window.headline = [NSTextField labelWithString:@""];
    window.headline.frame = NSMakeRect(20, 108, 380, 20);
    window.headline.font = [NSFont boldSystemFontOfSize:13];
    [window.contentView addSubview:window.headline];

    window.detail = [NSTextField labelWithString:@""];
    window.detail.frame = NSMakeRect(20, 84, 380, 18);
    window.detail.textColor = NSColor.secondaryLabelColor;
    window.detail.font = [NSFont systemFontOfSize:12];
    [window.contentView addSubview:window.detail];

    window.cancelButton = [NSButton buttonWithTitle:@(cancel) target:window action:@selector(performClose:)];
    window.cancelButton.frame = NSMakeRect(314, 12, 92, 32);
    window.cancelButton.keyEquivalent = @"\e";
    [window.contentView addSubview:window.cancelButton];
    [window center];
    return (uintptr_t)window;
}

void roc_progress_set(uintptr_t handle, const char *title, const char *message, double progress) {
    ROCUpdateProgress *window = (ROCUpdateProgress *)handle;
    window.title = window.headline.stringValue = @(title);
    window.detail.stringValue = @(message);
    BOOL indeterminate = progress < 0;
    NSProgressIndicator *indicator = window.indicator;
    if (!indicator || indicator.isIndeterminate != indeterminate) {
        // AppKit can keep drawing the previous animation after switching to a known value.
        [indicator stopAnimation:nil];
        [indicator removeFromSuperview];
        indicator = [[[NSProgressIndicator alloc] initWithFrame:NSMakeRect(20, 58, 380, 18)] autorelease];
        indicator.indeterminate = indeterminate;
        indicator.maxValue = 1;
        [window.contentView addSubview:indicator];
        window.indicator = indicator;
        if (indeterminate) [indicator startAnimation:nil];
    }
    if (!indeterminate) indicator.doubleValue = progress;
}

void roc_progress_show(uintptr_t window) {
    [(NSWindow *)window makeKeyAndOrderFront:nil];
    [NSApp activate];
}

void roc_progress_close(uintptr_t window) {
    [(NSWindow *)window close];
}

#import <AppKit/AppKit.h>
#import <ApplicationServices/ApplicationServices.h>
#import <Carbon/Carbon.h>

// AppKit main thread only. An NSRunningApplication identifies a launch, even
// when the PID is later reused. A nonactivating Launcher leaves it in front.
static NSRunningApplication *pasteTarget;
static int pasteVersion;

static void rememberTarget(NSRunningApplication *app) {
    if (!app || app.processIdentifier == getpid() || [app isEqual:pasteTarget]) return;
    [pasteTarget release];
    pasteTarget = [app retain];
    pasteVersion++;
}

void rockshin_observe_paste_targets(void) {
    NSWorkspace *workspace = NSWorkspace.sharedWorkspace;
    rememberTarget(workspace.frontmostApplication);
    [workspace.notificationCenter addObserverForName:NSWorkspaceDidActivateApplicationNotification
        object:nil queue:NSOperationQueue.mainQueue usingBlock:^(NSNotification *note) {
            rememberTarget(note.userInfo[NSWorkspaceApplicationKey]);
        }];
}

int rockshin_paste_target(char **name, int *accessible) {
    *accessible = AXIsProcessTrusted();
    if (!pasteTarget || pasteTarget.terminated) return 0;
    *name = strdup((pasteTarget.localizedName ?: @"").UTF8String);
    return pasteVersion;
}

int rockshin_target_active(int version) {
    return version == pasteVersion && pasteTarget && !pasteTarget.terminated &&
        [NSWorkspace.sharedWorkspace.frontmostApplication isEqual:pasteTarget];
}

int rockshin_activate_target(int version) {
    if (rockshin_target_active(version)) return 1;
    if (version != pasteVersion || pasteTarget.terminated ||
        NSWorkspace.sharedWorkspace.frontmostApplication.processIdentifier != getpid()) return 0;
    if (@available(macOS 14.0, *)) [NSApp yieldActivationToApplication:pasteTarget];
    return [pasteTarget activateWithOptions:0];
}

int rockshin_send_paste(int version) {
    if (!rockshin_target_active(version) || !AXIsProcessTrusted()) return 0;
    CGEventRef down = CGEventCreateKeyboardEvent(NULL, kVK_ANSI_V, true);
    CGEventRef up = CGEventCreateKeyboardEvent(NULL, kVK_ANSI_V, false);
    if (down && up) {
        CGEventSetFlags(down, kCGEventFlagMaskCommand);
        CGEventSetFlags(up, kCGEventFlagMaskCommand);
        CGEventPostToPid(pasteTarget.processIdentifier, down);
        CGEventPostToPid(pasteTarget.processIdentifier, up);
    }
    if (down) CFRelease(down);
    if (up) CFRelease(up);
    return down && up;
}

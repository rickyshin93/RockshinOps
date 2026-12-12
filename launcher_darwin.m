#import <AppKit/AppKit.h>
#include <stdint.h>

extern void rockshin_launcher_open_app_completed(uintptr_t token, char *message);

void rockshin_launcher_open_app(const char *path, uintptr_t token) {
    @autoreleasepool {
        NSURL *url = [NSURL fileURLWithFileSystemRepresentation:path isDirectory:YES relativeToURL:nil];
        [NSWorkspace.sharedWorkspace openApplicationAtURL:url
                                            configuration:NSWorkspaceOpenConfiguration.configuration
                                        completionHandler:^(NSRunningApplication *app, NSError *error) {
            const char *message = error ? error.localizedDescription.UTF8String : app ? NULL : "macOS returned no running application";
            rockshin_launcher_open_app_completed(token, (char *)message);
        }];
    }
}

#import <ApplicationServices/ApplicationServices.h>
#import <Carbon/Carbon.h>

int rockshin_lock_screen(void) {
    if (!AXIsProcessTrusted()) return 0;
    CGEventRef down = CGEventCreateKeyboardEvent(NULL, kVK_ANSI_Q, true);
    CGEventRef up = CGEventCreateKeyboardEvent(NULL, kVK_ANSI_Q, false);
    if (down && up) {
        CGEventSetFlags(down, kCGEventFlagMaskCommand | kCGEventFlagMaskControl);
        CGEventSetFlags(up, kCGEventFlagMaskCommand | kCGEventFlagMaskControl);
        CGEventPost(kCGHIDEventTap, down);
        CGEventPost(kCGHIDEventTap, up);
    }
    if (down) CFRelease(down);
    if (up) CFRelease(up);
    return down && up;
}

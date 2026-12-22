#import <AppKit/AppKit.h>
#include <stdint.h>
#include <string.h>

extern void rockshin_launcher_open_completed(uintptr_t token, char *message);

void rockshin_launcher_open_item(const char *path, int application, uintptr_t token) {
    @autoreleasepool {
        void (^completed)(NSRunningApplication *, NSError *) = ^(NSRunningApplication *app, NSError *error) {
            const char *message = error ? error.localizedDescription.UTF8String : app ? NULL : "macOS returned no running application";
            rockshin_launcher_open_completed(token, (char *)message);
        };
        NSWorkspaceOpenConfiguration *config = NSWorkspaceOpenConfiguration.configuration;
        if (application) {
            NSURL *url = [NSURL fileURLWithFileSystemRepresentation:path isDirectory:YES relativeToURL:nil];
            [NSWorkspace.sharedWorkspace openApplicationAtURL:url configuration:config completionHandler:completed];
        } else {
            NSString *file = [NSFileManager.defaultManager stringWithFileSystemRepresentation:path length:strlen(path)];
            [NSWorkspace.sharedWorkspace openURL:[NSURL fileURLWithPath:file] configuration:config completionHandler:completed];
        }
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

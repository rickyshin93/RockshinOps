#import <Cocoa/Cocoa.h>
#import <ApplicationServices/ApplicationServices.h>

static NSDictionary *window26(int wid, int pid, NSString *ownerName, NSString *name, CGFloat x) {
    NSMutableDictionary *w = [@{
        (__bridge NSString *)kCGWindowNumber: @(wid),
        (__bridge NSString *)kCGWindowOwnerPID: @(pid),
        (__bridge NSString *)kCGWindowOwnerName: ownerName,
        (__bridge NSString *)kCGWindowLayer: @(NSStatusWindowLevel),
        (__bridge NSString *)kCGWindowBounds: CFBridgingRelease(CGRectCreateDictionaryRepresentation(CGRectMake(x, 0, 24, 24)))
    } mutableCopy];
    if (name) w[(__bridge NSString *)kCGWindowName] = name;
    return w;
}

@interface Screen26 : NSObject
@end
@implementation Screen26
- (NSRect)frame { return NSMakeRect(0, 0, 1440, 900); }
@end

@interface NSScreen (MacOS26Fixture)
+ (NSArray<NSScreen *> *)fixture26Screens;
@end
@implementation NSScreen (MacOS26Fixture)
+ (NSArray<NSScreen *> *)fixture26Screens { return @[(id)[Screen26 new]]; }
@end

@interface App26 : NSObject
@property NSString *bundleIdentifier;
@property NSString *localizedName;
@end
@implementation App26
@end

@interface NSRunningApplication (MacOS26Fixture)
+ (id)fixture26AppForPID:(pid_t)pid;
+ (NSArray *)fixture26AppsWithBundleID:(NSString *)bundle;
@end
@implementation NSRunningApplication (MacOS26Fixture)
+ (id)fixture26AppForPID:(pid_t)pid {
    App26 *app = [App26 new];
    if (pid == 500) {
        app.bundleIdentifier = @"com.apple.controlcenter";
        app.localizedName = @"Control Center";
    } else {
        app.bundleIdentifier = @"com.example.other";
        app.localizedName = @"Other";
    }
    return app;
}
+ (NSArray *)fixture26AppsWithBundleID:(NSString *)bundle { return @[]; }
@end

static int axScanCalls = 0;
#define MB_CUSTOM_AX_EXTRAS 1
static NSArray<NSDictionary *> *MBAXExtrasList(void) {
    axScanCalls++;
    return @[
        @{@"x": @200.5, @"y": @0.0, @"pid": @801, @"owner": @"WeChat", @"title": @"WeChat"},
        @{@"x": @240.0, @"y": @2.0, @"pid": @802, @"owner": @"AlDente", @"title": @""},
    ];
}

#define screens fixture26Screens
#define runningApplicationWithProcessIdentifier fixture26AppForPID
#define runningApplicationsWithBundleIdentifier fixture26AppsWithBundleID
#define AXIsProcessTrusted() YES
#define CGPreflightScreenCaptureAccess() YES
#import "../native_darwin.m"

void rockshin_menubar_action(char *s) {}
void rockshin_menubar_image(unsigned int wid, int pid, const char *s) {}

@interface Toggle26 : NSObject
@end
@implementation Toggle26
- (id)button { return self; }
- (id)window { return self; }
- (NSInteger)windowNumber { return 6; }
@end

int main(void) {
    @autoreleasepool {
        MBManager *subject = [MBManager new];
        subject.control=(id)[Toggle26 new];
        NSArray *windows = @[
            window26(6, getpid(), @"RockshinOps", nil, 320),
            // Third-party items misattributed to Control Center on macOS 26 (Tahoe)
            window26(1, 500, @"Control Center", @"Item-0", 200),
            window26(2, 500, @"Control Center", nil, 240),
            // Real Control Center items must stay Control Center and keep fixed/movable rules
            window26(3, 500, @"Control Center", @"WiFi", 300),
            window26(4, 500, @"Control Center", @"BentoBox-0", 340),
            window26(5, 500, @"Control Center", @"Clock", 380),
        ];
        NSArray *items = [subject itemsFromWindows:windows];
        if (items.count != 6 || ![items[3][@"toggle"] boolValue] || ![items[3][@"movable"] boolValue]
            || ![items[3][@"section"] isEqual:@"visible"]) {
            fprintf(stderr, "expected the movable toggle between Wi-Fi and Control Center\n"); return 1;
        }
        // Lazily scanned only once per itemsFromWindows call
        if (axScanCalls != 1) { fprintf(stderr, "expected 1 lazy AX scan, got %d\n", axScanCalls); return 2; }
        if (![items[0][@"owner"] isEqual:@"WeChat"] || ![items[0][@"name"] isEqual:@"WeChat"] || ![items[0][@"movable"] boolValue]) {
            fprintf(stderr, "WeChat attribution failed: %s\n", [items[0] description].UTF8String); return 3;
        }
        if (![items[1][@"owner"] isEqual:@"AlDente"] || ![items[1][@"name"] isEqual:@"AlDente"] || ![items[1][@"movable"] boolValue]) {
            fprintf(stderr, "AlDente attribution failed: %s\n", [items[1] description].UTF8String); return 4;
        }
        if (![items[2][@"owner"] isEqual:@"Control Center"] || ![items[2][@"name"] isEqual:@"WiFi"] || ![items[2][@"movable"] boolValue]) {
            fprintf(stderr, "WiFi item altered: %s\n", [items[2] description].UTF8String); return 5;
        }
        if (![items[4][@"owner"] isEqual:@"Control Center"] || [items[4][@"movable"] boolValue]) {
            fprintf(stderr, "BentoBox should stay fixed: %s\n", [items[4] description].UTF8String); return 6;
        }
        if (![items[5][@"name"] isEqual:@"Clock"] || [items[5][@"movable"] boolValue]) {
            fprintf(stderr, "Clock should stay fixed: %s\n", [items[5] description].UTF8String); return 7;
        }
    }
    return 0;
}

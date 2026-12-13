#import <Cocoa/Cocoa.h>
#import <ApplicationServices/ApplicationServices.h>
#import <ScreenCaptureKit/ScreenCaptureKit.h>
#import <dlfcn.h>

static NSArray *fixtureWindows;
static CFArrayRef fixtureWindowList(CGWindowListOption option, CGWindowID wid) {
    return (__bridge_retained CFArrayRef)fixtureWindows;
}
static BOOL listAvailable=YES;
static int32_t fixtureConnection(void) { return 1; }
static CGError fixtureMenuList(int32_t connection,int32_t target,int32_t capacity,CGWindowID *out,int32_t *count) {
    if(!listAvailable)return kCGErrorFailure;
    for(CGWindowID i=1;i<=5;i++)out[(*count)++]=i;
    return kCGErrorSuccess;
}
static void *fixtureSymbol(void *handle,const char *name) {
    if(!strcmp(name,"CGSMainConnectionID"))return (void *)fixtureConnection;
    if(!strcmp(name,"CGSGetProcessMenuBarWindowList"))return (void *)fixtureMenuList;
    return dlsym(handle,name);
}
#define dlsym fixtureSymbol
#define AXIsProcessTrusted() YES
#define CGPreflightScreenCaptureAccess() NO
#define CGEventPost(tap,event) abort() // No input may be posted by a stale action.
#define CGWindowListCopyWindowInfo fixtureWindowList
@interface NSEvent (MenuBarFixture)
@property(class,readonly) NSUInteger fixtureButtons;
@end
@implementation NSEvent (MenuBarFixture)
+ (NSUInteger)fixtureButtons { return 0; }
@end
#define pressedMouseButtons fixtureButtons
static BOOL iceRunning=NO;
@interface NSRunningApplication (MenuBarFixture)
+ (NSArray<NSRunningApplication *> *)fixtureRunningAppsWithBundleID:(NSString *)bundleID;
@end
@implementation NSRunningApplication (MenuBarFixture)
+ (NSArray<NSRunningApplication *> *)fixtureRunningAppsWithBundleID:(NSString *)bundleID {
    return iceRunning ? @[(id)@YES] : @[];
}
@end
#define runningApplicationsWithBundleIdentifier fixtureRunningAppsWithBundleID
#import "../native_darwin.m"
void rockshin_menubar_action(char *action) {}
void rockshin_menubar_image(unsigned int wid, int pid, const char *image) {}

static NSDictionary *window(NSInteger wid, NSString *title, CGFloat x, BOOL onScreen) {
    NSMutableDictionary *value=[@{
        (__bridge NSString *)kCGWindowNumber:@(wid),
        (__bridge NSString *)kCGWindowOwnerPID:@(getpid()),
        (__bridge NSString *)kCGWindowOwnerName:@"Fixture App",
        (__bridge NSString *)kCGWindowLayer:@(NSStatusWindowLevel),
        (__bridge NSString *)kCGWindowIsOnscreen:@(onScreen),
        (__bridge NSString *)kCGWindowBounds:CFBridgingRelease(CGRectCreateDictionaryRepresentation(CGRectMake(x,0,24,24)))
    } mutableCopy];
    if(title)value[(__bridge NSString *)kCGWindowName]=title;
    return value;
}

@interface FixtureStatusItem : NSObject
@end
@implementation FixtureStatusItem
- (NSStatusBarButton *)button { return nil; }
@end

int main(int argc, const char **argv) { @autoreleasepool {
    [NSApplication sharedApplication];
    fixtureWindows=@[
        window(1,@"Item-0",100,YES),
        window(2,@"",200,YES), // secondary-display replica
        window(3,@"",300,NO), // offscreen replica
        window(4,@"Item-0",-500,NO), // real hidden item, same owner/name
        window(5,nil,400,YES), // title unavailable without capture permission
        window(6,@"Item-0",-500,NO) // detached window with the same owner, title and bounds as item 4
    ];
    if(argc>1 && !strcmp(argv[1],"--responses")) {
        iceRunning=NO;
        char *applyDisabled=rockshin_menubar_request("{\"action\":\"apply\",\"payload\":{\"settings\":{\"enabled\":false},\"strings\":{}}}");
        iceRunning=YES;
        char *applyIce=rockshin_menubar_request("{\"action\":\"apply\",\"payload\":{\"settings\":{\"enabled\":true},\"strings\":{}}}");
        char *stateIce=rockshin_menubar_request("{\"action\":\"state\"}");
        iceRunning=NO;
        char *stateNormal=rockshin_menubar_request("{\"action\":\"state\"}");
        printf("%s\n%s\n%s\n%s\n",applyDisabled,applyIce,stateIce,stateNormal);
        free(applyDisabled);free(applyIce);free(stateIce);free(stateNormal);
        return 0;
    }
    NSArray *items=[[MBManager new] items];
    NSArray *ids=[items valueForKey:@"id"];
    if(![ids isEqual:@[@4,@1,@5]]) {
        NSLog(@"FAIL: expected real/hidden/permission-redacted items only, got %@",ids);
        return 1;
    }
    MBManager *subject=[MBManager new];
    subject.control=(id)[FixtureStatusItem new];
    NSNumber *pid=@(getpid());
    NSString *error=[subject showItem:@1 pid:@(getpid()+1) click:YES];
    if(![error isEqual:@"此图标已不在当前菜单栏中，请重新选择。"]) {
        NSLog(@"FAIL: a reused window ID must reject the stale owner's open action: %@",error);
        return 1;
    }
    NSDictionary *payload=@{@"id":@1,@"pid":pid,@"section":@"visible",@"before":@5,@"beforePID":pid};
    if(MBVerifyMove(items,payload,NO,@{}) || !MBVerifyMove(items.reverseObjectEnumerator.allObjects,payload,NO,@{})
        || !MBVerifyMove(items,@{@"id":@7,@"pid":pid,@"section":@"visible"},NO,@{})
        || !MBVerifyMove(items,@{@"id":@1,@"pid":pid,@"section":@"visible"},YES,@{})) {
        puts("FAIL: moves must verify the observed owner, section and order");
        return 1;
    }
    [subject localize:@{@"此图标已不在当前菜单栏中，请重新选择。":@"Choose again"}];
    if(![[subject showItem:@1 pid:@(getpid()+1) click:YES] isEqual:@"Choose again"]) {
        puts("FAIL: native errors must use the current locale");
        return 1;
    }
    listAvailable=NO;
    NSDictionary *failed=[subject state];
    if([failed[@"items"] count] || ![failed[@"error"] isEqual:@"无法读取系统菜单栏图标列表，请稍后刷新。"]){puts("FAIL missing registration must be explicit");return 1;}
    // The original window is detached, but that cannot be known until the list recovers.
    subject.temporaryItem=@{@"id":@6,@"pid":pid,@"section":@"hidden"};
    subject.revealTimer=[NSTimer timerWithTimeInterval:1 repeats:YES block:^(NSTimer *timer){}];
    NSDictionary *disable=@{@"enabled":@NO};
    if(![subject prepareLayoutChange:disable] || !subject.temporaryItem || !subject.revealTimer.valid){
        puts("FAIL: transient lookup loss must preserve the return position and timer");return 1;
    }
    listAvailable=YES;
    NSMutableDictionary *popup=[window(9,@"Popup",100,YES) mutableCopy];
    popup[(__bridge NSString *)kCGWindowLayer]=@(NSPopUpMenuWindowLevel);
    fixtureWindows=[fixtureWindows arrayByAddingObject:popup];
    if(![[subject prepareLayoutChange:disable] isEqual:@"请先关闭当前图标菜单，再操作其他图标。"] || !subject.temporaryItem){
        puts("FAIL: a live popup must still protect the temporary item");return 1;
    }
    popup[(__bridge NSString *)kCGWindowLayer]=@(NSNormalWindowLevel);
    if([subject prepareLayoutChange:disable] || subject.temporaryItem || subject.revealTimer || subject.activating){
        puts("FAIL: detached items must no longer block disable after recovery");return 1;
    }
    puts("PASS: replicas excluded; real hidden and permission-redacted items retained");
    return 0;
} }

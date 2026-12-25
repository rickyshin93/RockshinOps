#import <Cocoa/Cocoa.h>
#import <ApplicationServices/ApplicationServices.h>
#import <ScreenCaptureKit/ScreenCaptureKit.h>
#import <dlfcn.h>

static NSArray *fixtureWindows;
static CFArrayRef fixtureWindowList(CGWindowListOption option, CGWindowID wid) {
    return (__bridge_retained CFArrayRef)fixtureWindows;
}
static BOOL listAvailable=YES;
static pid_t controlCenterPID=0;
static int32_t fixtureConnection(void) { return 1; }
static CGError fixtureMenuList(int32_t connection,int32_t target,int32_t capacity,CGWindowID *out,int32_t *count) {
    if(!listAvailable)return kCGErrorFailure;
    if(controlCenterPID) {
        CGWindowID fixed[]={1,5,10,11};
        for(size_t i=0;i<sizeof(fixed)/sizeof(fixed[0]);i++)out[(*count)++]=fixed[i];
        return kCGErrorSuccess;
    }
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
static NSPoint fixtureCursor;
@interface NSEvent (MenuBarFixture)
@property(class,readonly) NSUInteger fixtureButtons;
@property(class,readonly) NSPoint fixtureMouseLocation;
@end
@implementation NSEvent (MenuBarFixture)
+ (NSUInteger)fixtureButtons { return 0; }
+ (NSPoint)fixtureMouseLocation { return fixtureCursor; }
@end
#define pressedMouseButtons fixtureButtons
#define mouseLocation fixtureMouseLocation
static BOOL iceRunning=NO;
@interface FixtureControlCenterApp : NSObject
@end
@implementation FixtureControlCenterApp
- (NSString *)bundleIdentifier { return @"com.apple.controlcenter"; }
- (NSString *)localizedName { return @"控制中心"; }
@end
@interface NSRunningApplication (MenuBarFixture)
+ (NSArray<NSRunningApplication *> *)fixtureRunningAppsWithBundleID:(NSString *)bundleID;
+ (nullable instancetype)fixtureAppWithProcessIdentifier:(pid_t)pid;
@end
@implementation NSRunningApplication (MenuBarFixture)
+ (NSArray<NSRunningApplication *> *)fixtureRunningAppsWithBundleID:(NSString *)bundleID {
    return iceRunning ? @[(id)@YES] : @[];
}
+ (nullable instancetype)fixtureAppWithProcessIdentifier:(pid_t)pid {
    if(controlCenterPID && pid==controlCenterPID)return (id)[FixtureControlCenterApp new];
    return [self runningApplicationWithProcessIdentifier:pid];
}
@end
#define runningApplicationsWithBundleIdentifier fixtureRunningAppsWithBundleID
#define runningApplicationWithProcessIdentifier fixtureAppWithProcessIdentifier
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
@property BOOL hasWindow;
@end
@implementation FixtureStatusItem
- (NSStatusBarButton *)button { return self.hasWindow ? (id)self : nil; }
- (NSWindow *)window { return (id)self; }
- (NSInteger)windowNumber { return 7; }
@end

// Exercise the motion monitor without showing a window or moving the user's mouse.
@interface FixturePanel : MBPanel
@end
@implementation FixturePanel
- (BOOL)presented { return YES; }
@end

static void movePointer(MBManager *manager, NSPoint point) {
    fixtureCursor=[manager.panel convertPointToScreen:point];
    [manager event:[NSEvent mouseEventWithType:NSEventTypeMouseMoved location:point modifierFlags:0
        timestamp:0 windowNumber:manager.panel.windowNumber context:nil eventNumber:1 clickCount:0 pressure:0]];
}

@interface FixtureIcon : NSImage
@property NSRect drawnRect;
@end
@implementation FixtureIcon
- (void)drawInRect:(NSRect)rect fromRect:(NSRect)src operation:(NSCompositingOperation)op
          fraction:(CGFloat)fraction respectFlipped:(BOOL)flipped hints:(NSDictionary *)hints {
    self.drawnRect=rect;
}
@end

static int checkPanelHover(void) {
    MBManager *manager=[MBManager new];
    manager.panel=[[FixturePanel alloc] initWithContentRect:NSMakeRect(0,0,600,70)
        styleMask:NSWindowStyleMaskBorderless|NSWindowStyleMaskNonactivatingPanel backing:NSBackingStoreBuffered defer:NO];
    NSMutableArray *items=[NSMutableArray new];
    for(int i=1;i<=11;i++)[items addObject:@{@"id":@(i),@"pid":@42,@"name":@(i).stringValue,
        @"owner":@"App",@"section":@"hidden",@"width":@(i==1?24:38)}];
    [items addObject:@{@"id":@12,@"pid":@42,@"name":@"Disk",@"owner":@"App",@"section":@"visible",@"width":@60}];
    manager.panelItems=items;
    [manager renderPanel];
    [manager.panel.contentView layoutSubtreeIfNeeded];
    if(manager.panelButtons.count!=11){puts("FAIL: unexpected panel item count");return 1;}
    MBItemButton *icon=manager.panelButtons.firstObject;
    FixtureIcon *art=[[FixtureIcon alloc] initWithSize:NSMakeSize(24,24)];
    icon.image=art;
    [icon drawRect:icon.bounds];
    if(!NSEqualRects(art.drawnRect,NSMakeRect(6,10,20,20)) || !NSEqualSizes(icon.bounds.size,NSMakeSize(32,40))) {
        NSLog(@"FAIL: overflow icon %@, button %@",NSStringFromRect(art.drawnRect),NSStringFromSize(icon.bounds.size));return 1;
    }
    for(MBItemButton *button in manager.panelButtons) {
        NSPoint center=[button convertPoint:NSMakePoint(NSMidX(button.bounds),NSMidY(button.bounds)) toView:nil];
        [button mouseEntered:nil];
        movePointer(manager,center);
        [button updateTrackingAreas];
        if(manager.hoveredButton!=button || !button.hovered) {
            NSLog(@"FAIL: motion over button %ld highlighted %ld",button.tag,manager.hoveredButton.tag);return 1;
        }
    }
    MBItemButton *last=manager.panelButtons.lastObject;
    NSMutableArray *fresh=items.mutableCopy;
    fresh[11]=@{@"id":@12,@"pid":@42,@"name":@"Disk updated",@"owner":@"App",@"section":@"visible",@"width":@64};
    [manager reconcilePanel:fresh.copy];
    if(manager.hoveredButton!=last || !last.hovered){puts("FAIL: visible item update reset panel hover");return 1;}
    // Same percentage and width, different plug artwork. Keep the active hit target.
    NSImage *plug=[[FixtureIcon alloc] initWithSize:NSMakeSize(24,24)];
    manager.images[@[@11,@42]]=plug;
    [manager reconcilePanel:fresh.copy];
    if(manager.hoveredButton!=last || last.image!=plug || !last.hovered){puts("FAIL: stale panel artwork");return 1;}
    fresh[10]=@{@"id":@11,@"pid":@42,@"name":@"Updated",@"owner":@"App",@"section":@"hidden",@"width":@38};
    [manager reconcilePanel:fresh.copy];
    if(![manager.hoveredButton.itemTitle isEqual:@"Updated"] || !manager.hoveredButton.hovered || last.hovered) {
        puts("FAIL: reloading a hidden item lost the stationary pointer");return 1;
    }
    movePointer(manager,NSMakePoint(-1,10));
    if(manager.hoveredButton){puts("FAIL: leaving the panel retained hover");return 1;}
    MBItemButton *first=manager.panelButtons.firstObject;
    movePointer(manager,[first convertPoint:NSMakePoint(10,10) toView:nil]);
    if(!first.hovered){puts("FAIL: first button did not regain hover");return 1;}
    movePointer(manager,[first convertPoint:NSMakePoint(NSMaxX(first.bounds)+1,10) toView:nil]);
    if(manager.hoveredButton || first.hovered){puts("FAIL: gap between buttons retained hover");return 1;}
    movePointer(manager,[first convertPoint:NSMakePoint(10,10) toView:nil]);
    [manager reconcilePanel:@[fresh.lastObject]];
    if(manager.panelButtons.count || manager.hoveredButton || first.hovered){puts("FAIL: empty strip retained hover");return 1;}
    return 0;
}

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
    FixtureStatusItem *toggle=[FixtureStatusItem new];
    subject.control=(id)toggle;
    toggle.hasWindow=YES;
    for(NSDictionary *w in @[window(7,@"RockshinOps.MenuBar.Toggle",250,YES),window(7,nil,250,YES)]){
        NSArray *buttons=[subject itemsFromWindows:@[w]];
        NSDictionary *arrow=buttons.firstObject;
        if(buttons.count!=1 || ![arrow[@"toggle"] boolValue] || ![arrow[@"movable"] boolValue] ||
            ![arrow[@"section"] isEqual:@"visible"] || ![arrow[@"image"] length]){
            puts("FAIL: the expand arrow must be visible and reorderable even with redacted titles");return 1;
        }
    }
    toggle.hasWindow=NO;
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
    if(MBItemMovable(@"com.apple.controlcenter",@"Clock") || MBItemMovable(@"com.apple.controlcenter",@"BentoBox")
        || MBItemMovable(@"com.apple.controlcenter",@"BentoBox-0") || MBItemMovable(@"com.apple.systemuiserver",@"Siri")
        || !MBItemMovable(@"com.apple.controlcenter",@"WiFi") || !MBItemMovable(@"com.apple.Spotlight",@"Item-0")
        || !MBItemMovable(@"com.example.clock",@"Clock")) {
        puts("FAIL: system immovable menu bar classification is wrong");return 1;
    }
    controlCenterPID=getpid()+100;
    NSMutableDictionary *bento=[window(10,@"BentoBox",500,YES) mutableCopy];
    bento[(__bridge NSString *)kCGWindowOwnerPID]=@(controlCenterPID);
    bento[(__bridge NSString *)kCGWindowOwnerName]=@"控制中心";
    NSMutableDictionary *clock=[window(11,@"Clock",540,YES) mutableCopy];
    clock[(__bridge NSString *)kCGWindowOwnerPID]=@(controlCenterPID);
    clock[(__bridge NSString *)kCGWindowOwnerName]=@"控制中心";
    fixtureWindows=[@[window(1,@"Item-0",100,YES),window(5,@"Flux",400,YES),bento,clock] copy];
    manager=subject;
    [subject localize:@{}];
    NSArray *withFixed=[subject items];
    if(withFixed.count!=4 || ![withFixed[0][@"movable"] boolValue] || ![withFixed[1][@"movable"] boolValue]
        || [withFixed[2][@"movable"] boolValue] || [withFixed[3][@"movable"] boolValue]
        || ![withFixed[2][@"name"] isEqual:@"控制中心"]) {
        NSLog(@"FAIL: expected BentoBox and Clock fixed with localized Control Center title, got %@",withFixed);
        return 1;
    }
    if(MBTrailingFixedIndex(withFixed)!=2) {
        puts("FAIL: MBTrailingFixedIndex must point to the first trailing fixed system item");return 1;
    }
    if(MBVerifyMove(withFixed,@{@"id":@5,@"pid":pid,@"section":@"visible"},YES,@{})
        || !MBVerifyMove(withFixed,@{@"id":@1,@"pid":pid,@"section":@"visible"},YES,@{})) {
        puts("FAIL: append verification must check the rightmost movable slot before fixed system items");return 1;
    }
    NSDictionary *fixedMove=MBMove(@{@"id":@10,@"pid":@(controlCenterPID),@"section":@"hidden",@"before":@0,@"beforePID":@0,@"atEnd":@NO});
    if(![fixedMove[@"error"] isEqual:@"此系统图标位置固定，无法移动。"]) {
        NSLog(@"FAIL: moving Control Center must be rejected, got %@",fixedMove[@"error"]);return 1;
    }
    NSDictionary *afterFixed=MBMove(@{@"id":@1,@"pid":pid,@"section":@"visible",@"before":@11,@"beforePID":@(controlCenterPID),@"atEnd":@NO});
    if(![afterFixed[@"error"] isEqual:@"无法将图标移动到固定系统图标之后。"]) {
        NSLog(@"FAIL: inserting between fixed system items must be rejected, got %@",afterFixed[@"error"]);return 1;
    }
    subject.panel=[[FixturePanel alloc] initWithContentRect:NSMakeRect(0,0,360,200) styleMask:NSWindowStyleMaskBorderless backing:NSBackingStoreBuffered defer:NO];
    subject.searchMode=YES;
    subject.panelItems=withFixed;
    subject.selectedIndex=0;
    [subject renderPanel];
    if(subject.panelButtons.count!=4 || !subject.panelButtons[0].selectedRow || subject.panelButtons[1].selectedRow
        || ![subject.panelButtons[0].sectionTag isEqual:@"可见"]) {
        puts("FAIL: search panel must render rows with initial selection and section tag");return 1;
    }
    [subject control:subject.search textView:nil doCommandBySelector:@selector(moveDown:)];
    if(subject.selectedIndex!=1 || !subject.panelButtons[1].selectedRow || subject.panelButtons[0].selectedRow) {
        puts("FAIL: moveDown must advance search panel selection");return 1;
    }
    MBItemButton *chosen=subject.panelButtons[1];
    NSMutableDictionary *other=[withFixed[1] mutableCopy];
    other[@"pid"]=@(chosen.itemPID+1);
    NSMutableArray *inserted=withFixed.mutableCopy;
    [inserted insertObject:other atIndex:1];
    [subject reconcilePanel:inserted];
    if(subject.selectedIndex!=2 || !subject.panelButtons[2].selectedRow ||
       subject.panelButtons[2].tag!=chosen.tag || subject.panelButtons[2].itemPID!=chosen.itemPID){
        puts("FAIL: refreshing search results redirected the selected icon");return 1;
    }
    [subject reconcilePanel:withFixed];
    [subject control:subject.search textView:nil doCommandBySelector:@selector(moveUp:)];
    if(subject.selectedIndex!=0 || !subject.panelButtons[0].selectedRow) {
        puts("FAIL: moveUp must move search panel selection back");return 1;
    }
    [subject.panelButtons[1] mouseEntered:nil];
    [subject.panelButtons[2] mouseEntered:nil];
    if(subject.panelButtons[1].hovered || !subject.panelButtons[2].hovered) {
        puts("FAIL: entering another row must clear the previous hover highlight");return 1;
    }
    [subject.panelButtons[2] mouseExited:nil];
    if(subject.panelButtons[2].hovered || subject.hoveredButton!=nil) {
        puts("FAIL: exiting the hovered row must clear hover state");return 1;
    }
    [subject reconcilePanel:[withFixed subarrayWithRange:NSMakeRange(1,withFixed.count-1)]];
    if(subject.selectedIndex!=-1 || subject.panelButtons[0].selectedRow){
        puts("FAIL: Enter must not activate a replacement for a vanished result");return 1;
    }
    [subject control:subject.search textView:nil doCommandBySelector:@selector(moveDown:)];
    if(subject.selectedIndex!=0 || !subject.panelButtons[0].selectedRow)return 1;
    [subject reconcilePanel:@[]];
    [subject reconcilePanel:withFixed];
    if(subject.selectedIndex!=-1 || subject.panelButtons[0].selectedRow){
        puts("FAIL: an empty refresh must not redirect Enter to a new first row");return 1;
    }
    subject.search.stringValue=@"no-such-icon";
    [subject controlTextDidChange:nil];
    if(subject.panelButtons.count!=0) {
        puts("FAIL: search filter must clear non-matching rows");return 1;
    }
    if(checkPanelHover())return 1;
    puts("PASS: replicas excluded; real hidden and permission-redacted items retained; fixed system items, search and panel hover verified");
    return 0;
} }

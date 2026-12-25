#import <Cocoa/Cocoa.h>
#import <ApplicationServices/ApplicationServices.h>
#import <dlfcn.h>

@interface MockRunningApp27 : NSObject
@property NSString *bundleIdentifier;
@property NSString *localizedName;
@property pid_t processIdentifier;
@property NSImage *icon;
@property NSURL *bundleURL;
@end
@implementation MockRunningApp27
@end

static NSMutableArray<MockRunningApp27 *> *mockApps;
static BOOL mockAXTrusted = YES;
static BOOL mockScreenRecording = NO;
static NSArray<NSDictionary *> *mockSlots;
static BOOL mockRejectAssessment = NO;
static int rejectActivation;
static BOOL deferAssessment;
static void (^finishAssessment)(id,NSError *);
static NSArray *mockPopupWindows;
static int mockActivateCount = 0;
static int mockInvalidateCount = 0;
static NSArray<NSNumber *> *lastAllowedSystem = nil;
static NSArray<NSString *> *lastAllowedBundles = nil;
static int mockAXPressCount = 0;
static int mockAXPressFail = 0;
static CGImageRef captureImage;
static BOOL missingCapture,failCapture;
static CGRect lastCapture;
static dispatch_semaphore_t captureGate;
static CGImageRef mockCapture(CGRect rect,CFArrayRef windows,CGWindowImageOption options) {
    if(failCapture){lastCapture=rect;return NULL;}
    if(captureGate){
        dispatch_semaphore_wait(captureGate,DISPATCH_TIME_FOREVER);
        return NULL;
    }
    return CGImageRetain(captureImage);
}
static void *mockSymbol(void *handle,const char *name) {
    if(!strcmp(name,"CGWindowListCreateImageFromArray"))return missingCapture ? NULL : (void *)mockCapture;
    return dlsym(handle,name);
}

@interface MockAssertion27 : NSObject
@property BOOL invalidated;
@end
@implementation MockAssertion27
@end

@interface MockWorkspace27 : NSObject
@end
@implementation MockWorkspace27
- (NSURL *)URLForApplicationWithBundleIdentifier:(NSString *)bundle {
    return [NSURL fileURLWithPath:@"/Applications/RockshinOps.app"];
}
- (NSArray *)runningApplications { return mockApps; }
- (NSNotificationCenter *)notificationCenter { return [NSNotificationCenter new]; }
- (void)addObserver:(NSObject *)observer forKeyPath:(NSString *)keyPath options:(NSKeyValueObservingOptions)options context:(void *)context {}
- (void)removeObserver:(NSObject *)observer forKeyPath:(NSString *)keyPath {}
- (NSImage *)iconForFile:(NSString *)path { return nil; }
- (BOOL)accessibilityDisplayShouldReduceMotion { return YES; }
- (NSRunningApplication *)frontmostApplication { return nil; }
@end

static MockWorkspace27 *sharedMockWorkspace;

@interface NSWorkspace (MacOS27Fixture)
+ (NSWorkspace *)fixture27Workspace;
@end
@implementation NSWorkspace (MacOS27Fixture)
+ (NSWorkspace *)fixture27Workspace {
    if (!sharedMockWorkspace) sharedMockWorkspace = [MockWorkspace27 new];
    return (NSWorkspace *)sharedMockWorkspace;
}
@end

@interface NSRunningApplication (MacOS27Fixture)
+ (NSArray<NSRunningApplication *> *)fixture27AppsWithBundleID:(NSString *)bundle;
@end
@implementation NSRunningApplication (MacOS27Fixture)
+ (NSArray<NSRunningApplication *> *)fixture27AppsWithBundleID:(NSString *)bundle {
    NSMutableArray *res = [NSMutableArray new];
    for (MockRunningApp27 *app in mockApps) {
        if ([app.bundleIdentifier isEqualToString:bundle]) [res addObject:app];
    }
    return res;
}
@end

static NSString *runningBundlePath = @"/Applications/RockshinOps.app";
@interface MockBundle27 : NSObject
@end
@implementation MockBundle27
- (NSString *)bundleIdentifier { return @"dev.rockshinops.desktop"; }
- (NSURL *)bundleURL { return [NSURL fileURLWithPath:runningBundlePath]; }
@end
@interface NSBundle (MacOS27Fixture)
+ (NSBundle *)fixture27MainBundle;
@end
@implementation NSBundle (MacOS27Fixture)
+ (NSBundle *)fixture27MainBundle { return (NSBundle *)[MockBundle27 new]; }
@end

@interface Screen27 : NSObject
@end
@implementation Screen27
- (NSRect)frame { return NSMakeRect(0, 0, 1440, 900); }
- (NSRect)visibleFrame { return NSMakeRect(0, 0, 1440, 862); }
- (NSEdgeInsets)safeAreaInsets { return NSEdgeInsetsMake(38, 0, 0, 0); }
@end
@interface NSScreen (MacOS27Fixture)
+ (NSArray<NSScreen *> *)fixture27Screens;
+ (NSScreen *)fixture27MainScreen;
@end
@implementation NSScreen (MacOS27Fixture)
+ (NSArray<NSScreen *> *)fixture27Screens { return @[(id)[Screen27 new]]; }
+ (NSScreen *)fixture27MainScreen { return (NSScreen *)[Screen27 new]; }
@end

@interface MockControlItem27 : NSObject
@property(readonly) id button;
@property NSString *autosaveName;
@property NSStatusItemBehavior behavior;
@end
@interface MockControlButton27 : NSObject
@property id target;
@property SEL action;
@property NSFocusRingType focusRingType;
@property NSImage *image;
@property NSString *accessibilityIdentifier;
@property NSString *accessibilityLabel;
@property NSString *toolTip;
@property(readonly) id cell;
@property(readonly) id window;
@property NSUInteger highlightsBy;
@end
@implementation MockControlButton27
- (id)cell { return self; }
- (id)window { return nil; }
- (void)sendActionOn:(NSEventMask)mask {}
- (NSAppearance *)effectiveAppearance { return nil; }
@end
@implementation MockControlItem27 { MockControlButton27 *_btn; }
- (instancetype)init { if ((self = [super init])) { _btn = [MockControlButton27 new]; _autosaveName = @"RockshinOps.MenuBar.Toggle"; } return self; }
- (id)button { return _btn; }
- (BOOL)isVisible { return YES; }
@end

@interface NSStatusBar (MacOS27Fixture)
+ (NSStatusBar *)fixture27SystemStatusBar;
@end
@interface MockStatusBar27 : NSObject
@property int createdCount;
@property int removedCount;
@end
@implementation MockStatusBar27
- (id)statusItemWithLength:(CGFloat)length { self.createdCount++; return [MockControlItem27 new]; }
- (void)removeStatusItem:(id)item { self.removedCount++; }
- (CGFloat)thickness { return 24; }
@end
static MockStatusBar27 *mockStatusBar;
@implementation NSStatusBar (MacOS27Fixture)
+ (NSStatusBar *)fixture27SystemStatusBar {
    if (!mockStatusBar) mockStatusBar = [MockStatusBar27 new];
    return (NSStatusBar *)mockStatusBar;
}
@end

static AXError mockAXPerformAction(AXUIElementRef element, CFStringRef action) {
    mockAXPressCount++;
    return mockAXPressFail ? kAXErrorFailure : kAXErrorSuccess;
}

#define MB_CUSTOM_AGENT_SLOTS 1
static NSArray *nextSlots,*settledSlots;
static NSArray<NSDictionary *> *MBScanAgentSlots(void) {
    NSArray *slots=mockSlots;
    if(nextSlots){mockSlots=nextSlots;nextSlots=settledSlots;settledSlots=nil;}
    return slots;
}

#define MB_CUSTOM_ASSESSMENT 1
static NSArray *slotsAfterFilter;
static void MBActivateAssessment(NSArray<NSNumber *> *allowedSystemItems, NSArray<NSString *> *allowedBundles, void (^completion)(id assertion, NSError *error)) {
    mockActivateCount++;
    lastAllowedSystem = allowedSystemItems.copy;
    lastAllowedBundles = allowedBundles.copy;
    if(deferAssessment){
        finishAssessment=completion;
        return;
    }
    if (mockRejectAssessment || mockActivateCount==rejectActivation) {
        completion(nil, [NSError errorWithDomain:@"MockAssessment" code:403 userInfo:@{NSLocalizedDescriptionKey: @"entitlement required"}]);
        return;
    }
    if(slotsAfterFilter){mockSlots=slotsAfterFilter;slotsAfterFilter=nil;}
    completion([MockAssertion27 new], nil);
}
static void MBInvalidateAssessment(id assertion) {
    mockInvalidateCount++;
    if ([assertion isKindOfClass:MockAssertion27.class]) ((MockAssertion27 *)assertion).invalidated = YES;
}

@interface MockOwnButton27 : NSObject
@property NSString *accessibilityIdentifier;
@property NSString *toolTip;
@property NSImage *image;
@property NSWindow *window;
@end
static int mockOwnClickCount;
@implementation MockOwnButton27
- (void)performClick:(id)sender { mockOwnClickCount++; }
@end
@interface MockOwnItem27 : NSObject
@property NSString *autosaveName;
@property MockOwnButton27 *button;
@property(getter=isVisible) BOOL visible;
@end
@implementation MockOwnItem27
@end
static NSMutableArray *mockOwnItems;
#define MB_CUSTOM_OWN_ITEMS 1
static NSArray *MBOwnItems(void) { return mockOwnItems ?: @[]; }

#define MB_CUSTOM_AGENT_DRAG 1
static int mockDrags;
static BOOL mockIgnoreDrag;
static BOOL revealDrag;
static BOOL MBDragAgentItem(CGRect frame, pid_t pid, CGPoint to) {
    mockDrags++;
    if(revealDrag){
        if(pid!=301 || CGRectGetMidX(frame)!=1213 || to.x<940 || to.x>=953)return NO;
        NSMutableDictionary *revealed=[mockSlots.lastObject mutableCopy];
        revealed[@"x"]=@900;
        if(!mockIgnoreDrag)mockSlots=@[mockSlots.firstObject,revealed];
        return YES;
    }
    if(pid!=getpid() || CGRectGetMidY(frame)!=16 || to.y!=16)return NO;
    NSMutableDictionary *disk=[mockSlots[0] mutableCopy], *charge=[mockSlots[1] mutableCopy];
    if(CGRectGetMidX(frame)==900 && to.x>=780 && to.x<817){
        disk[@"x"]=@780; charge[@"x"]=@865;
    }else if(CGRectGetMidX(frame)==794 && to.x>903 && to.x<940){
        disk[@"x"]=@886; charge[@"x"]=@780;
    }else if(CGRectGetMidX(frame)==820 && to.x>903 && to.x<940){
        disk[@"x"]=@860; charge[@"x"]=@780;
    }else return NO;
    if(mockIgnoreDrag)return YES;
    mockSlots=@[disk,charge];
    return YES;
}

static NSUInteger mockButtons;
@interface NSEvent (MacOS27Fixture)
+ (NSUInteger)fixture27Buttons;
@end
@implementation NSEvent (MacOS27Fixture)
+ (NSUInteger)fixture27Buttons { return mockButtons; }
@end
#define pressedMouseButtons fixture27Buttons
#define sharedWorkspace fixture27Workspace
#define runningApplicationsWithBundleIdentifier fixture27AppsWithBundleID
#define mainBundle fixture27MainBundle
#define screens fixture27Screens
#define mainScreen fixture27MainScreen
#define systemStatusBar fixture27SystemStatusBar
#define AXIsProcessTrusted() mockAXTrusted
#define CGPreflightScreenCaptureAccess() mockScreenRecording
#define AXUIElementPerformAction(el, act) mockAXPerformAction((el), (act))
#define CGWindowListCopyWindowInfo(a, b) ((__bridge_retained CFArrayRef)(mockPopupWindows ?: @[@{(__bridge NSString *)kCGWindowNumber:@999,(__bridge NSString *)kCGWindowOwnerName:@"MenuBarAgent",(__bridge NSString *)kCGWindowName:@"Menubar",(__bridge NSString *)kCGWindowLayer:@24}]))
static int postedClicks;
#define CGEventPost(t,e) ((void)postedClicks++)
#define CGWarpMouseCursorPosition(point) ((void)0)
#define dlsym mockSymbol
#import "../native_darwin.m"

void rockshin_menubar_action(char *s) {}
void rockshin_menubar_image(unsigned int wid, int pid, const char *s) {}

static MockRunningApp27 *makeApp(NSString *bundle, NSString *name, pid_t pid) {
    MockRunningApp27 *app = [MockRunningApp27 new];
    app.bundleIdentifier = bundle;
    app.localizedName = name;
    app.processIdentifier = pid;
    return app;
}

static NSDictionary *findItem(NSArray *items, NSString *name) {
    for (NSDictionary *i in items) if ([i[@"name"] isEqualToString:name]) return i;
    return nil;
}

static NSDictionary *moveTo(NSDictionary *item, NSString *section, NSDictionary *before) {
    return MBMove(@{@"id":item[@"id"],@"pid":item[@"pid"],@"section":section,
                    @"before":before[@"id"] ?: @0,@"beforePID":before[@"pid"] ?: @0});
}

// Like the editor, submit on a worker so AppKit can publish subsequent frames.
static NSDictionary *editorMove(NSDictionary *request) {
    __block NSDictionary *result=nil;
    dispatch_async(dispatch_get_global_queue(QOS_CLASS_USER_INITIATED,0),^{
        NSDictionary *response=MBMove(request);
        dispatch_async(dispatch_get_main_queue(),^{result=response;});
    });
    NSDate *limit=[NSDate dateWithTimeIntervalSinceNow:2];
    while(!result && limit.timeIntervalSinceNow>0)
        [NSRunLoop.mainRunLoop runUntilDate:[NSDate dateWithTimeIntervalSinceNow:0.005]];
    return result;
}

static int checkEditorOrdering(NSDictionary *request, NSArray *pair) {
    NSDictionary *indicator=@{@"pid":@200,@"bundle":@"com.apple.MenuBarAgent",@"identifier":@"menu-bar-overflow-indicator",
                              @"x":@758,@"y":@4,@"width":@22,@"height":@24};
    NSMutableDictionary *shifting=[pair[1] mutableCopy];
    shifting[@"x"]=@860;
    NSMutableDictionary *rounded=[pair[1] mutableCopy];
    rounded[@"width"]=@82;
    rounded[@"bounds"]=[NSValue valueWithRect:CGRectMake(781,0,80,33)];
    NSMutableDictionary *adjacent=[pair[0] mutableCopy];
    adjacent[@"bounds"]=[NSValue valueWithRect:CGRectMake(861,0,78,33)];
    NSMutableDictionary *left=[pair[0] mutableCopy];
    left[@"x"]=@690;
    NSArray *cases=@[
        @[@"one overlapping frame",@[pair[0],shifting],pair],
        @[@"flush with the chevron",@[pair[0],pair[1],indicator],@[pair[0],pair[1],indicator]],
        @[@"adjacent buttons with rounded edges",@[adjacent,rounded],@[adjacent,rounded]],
        @[@"one frame already in order",@[left,pair[1]],pair]
    ];
    int failures=0;
    for(NSArray *scenario in cases){
        mockSlots=pair;nextSlots=scenario[1];settledSlots=scenario[2];
        mockDrags=0;
        NSDictionary *result=editorMove(request);
        if(!result || [result[@"error"] length] || mockDrags!=1 || ![result[@"items"][0][@"id"] isEqual:request[@"id"]]){
            fprintf(stderr,"%s: error=%s drags=%d\n",[scenario[0] UTF8String],[result[@"error"] UTF8String],mockDrags);
            failures++;
        }
    }
    mockSlots=@[pair[0],rounded];mockDrags=0;
    if(![editorMove(request)[@"error"] length] || mockDrags){
        fprintf(stderr,"intersecting slots must not be treated as rounded neighbors\n");return 140;
    }
    mockSlots=pair;mockIgnoreDrag=YES;
    NSDictionary *unchanged=editorMove(request);
    mockIgnoreDrag=NO;
    if(![unchanged[@"error"] length] || mockDrags!=1 || manager.moving){
        fprintf(stderr,"an unconfirmed drag must fail without sending a second gesture\n");return 141;
    }
    // Show All can push the target under the system chevron. Reapply the
    // saved filter to make room, and restore Show All if it still doesn't fit.
    NSMutableDictionary *cover=indicator.mutableCopy;
    cover[@"x"]=@780;
    NSArray *crowded=[pair arrayByAddingObject:cover];
    manager.sections27[@"sys:6"]=@"hidden";
    manager.sections27[@"sys:1"]=@"alwaysHidden";
    manager.expanded=YES;
    [manager syncAssessmentAssertion];
    mockSlots=crowded;mockDrags=0;
    rejectActivation=mockActivateCount+2;
    NSDictionary *rollback=editorMove(request);
    if(!rollback || manager.expanded || mockDrags || ![rollback[@"error"] containsString:@"拒绝"]){
        fprintf(stderr,"failed filter rollback incorrectly reported an expanded bar\n");failures++;
    }
    rejectActivation=0;
    [manager.sections27 removeObjectForKey:@"sys:1"];
    manager.expanded=YES;manager.showingAll=YES;
    [manager syncAssessmentAssertion];
    mockSlots=crowded;mockDrags=0;
    int prior=mockActivateCount;
    NSDictionary *blocked=editorMove(request);
    if(![blocked[@"error"] isEqual:@"图标或目标位置被遮挡。请先把其他图标移到「隐藏」，再试一次。"] ||
       mockDrags || !manager.expanded || !manager.showingAll ||
       manager.assessmentAssertion || mockActivateCount!=prior+1){
        fprintf(stderr,"obscured target must not receive a drag or leave a filter applied\n");return 138;
    }
    slotsAfterFilter=pair;
    NSDictionary *moved=editorMove(request);
    if(!moved || [moved[@"error"] length] || mockDrags!=1 || manager.expanded || manager.showingAll ||
       !manager.assessmentAssertion || [lastAllowedSystem containsObject:@6]){
        fprintf(stderr,"crowded expanded bar did not make room for the drop\n");return 139;
    }
    [manager.sections27 removeObjectForKey:@"sys:6"];
    [manager syncAssessmentAssertion];
    mockDrags=0;
    mockSlots=pair;
    return failures ? 137 : 0;
}

static BOOL captureFinished(MBManager *subject) {
    NSDate *deadline=[NSDate dateWithTimeIntervalSinceNow:1];
    while(subject.capturing && deadline.timeIntervalSinceNow>0)
        [NSRunLoop.currentRunLoop runUntilDate:[NSDate dateWithTimeIntervalSinceNow:0.005]];
    return !subject.capturing;
}

// A reveal must target the physical left edge, independent of saved panel order.
static int checkTransitions(NSArray *slots,NSDictionary *settings){
    manager=[MBManager new];
    [manager.sections27 removeAllObjects];[manager.order27 removeAllObjects];
    manager.settings=settings;
    manager.control=(id)[MockControlItem27 new];
    NSString *group=@"app:com.tencent.xinWeChat";
    NSMutableDictionary *chat=[slots[0] mutableCopy];
    chat[@"x"]=@1200;chat[@"identifier"]=@"StableIcon";
    NSDictionary *other=slots[1];
    manager.sections27[group]=@"hidden";
    manager.sections27[@"sys:6"]=@"hidden";
    NSArray *order=@[[group stringByAppendingString:@"::StableIcon"],@"sys:6"];
    manager.order27=order.mutableCopy;
    mockSlots=@[other];
    NSArray *items=[manager agentItems];
    NSDictionary *selected=findItem(items,@"WeChat");
    if(!selected || [items indexOfObject:selected]>[items indexOfObject:findItem(items,@"Wi-Fi")])return 121;
    // The first live frame looks leftmost, then the system restores the old position.
    NSMutableDictionary *transient=chat.mutableCopy;
    transient[@"x"]=@900;
    nextSlots=@[other,transient];settledSlots=@[other,chat];
    revealDrag=YES;
    int start=mockDrags;
    __block NSString *error=nil;
    __block BOOL revealed=NO;
    dispatch_async(dispatch_get_global_queue(QOS_CLASS_USER_INITIATED,0),^{
        NSString *result=[manager showItem:selected[@"id"] pid:selected[@"pid"] click:NO];
        dispatch_async(dispatch_get_main_queue(),^{error=result;revealed=YES;});
    });
    NSDate *limit=[NSDate dateWithTimeIntervalSinceNow:2];
    while(!revealed && limit.timeIntervalSinceNow>0)
        [NSRunLoop.mainRunLoop runUntilDate:[NSDate dateWithTimeIntervalSinceNow:0.005]];
    if(!revealed || error.length || mockDrags!=start+1 || CGRectGetMinX(manager.temporaryFrame)!=900 ||
       ![manager.order27 isEqual:order] || ![manager.sections27[group] isEqual:@"hidden"]){
        fprintf(stderr,"temporary reveal failed to move left: %s, drags=%d\n",error.UTF8String,mockDrags-start);return 122;
    }
    id previous=manager.assessmentAssertion;
    deferAssessment=YES;
    __block NSString *failure=nil;
    __block BOOL finished=NO;
    dispatch_async(dispatch_get_global_queue(QOS_CLASS_USER_INITIATED,0),^{
        NSString *result=[manager restoreTemporaryItem];
        dispatch_async(dispatch_get_main_queue(),^{failure=result;finished=YES;});
    });
    NSDate *deadline=[NSDate dateWithTimeIntervalSinceNow:2];
    while(!finished && deadline.timeIntervalSinceNow>0){
        [NSRunLoop.mainRunLoop runUntilDate:[NSDate dateWithTimeIntervalSinceNow:0.005]];
        if(finishAssessment){
            if(!manager.temporaryItem)return 133;
            finishAssessment(nil,[NSError errorWithDomain:@"MockAssessment" code:403 userInfo:nil]);
            finishAssessment=nil;
        }
    }
    deferAssessment=NO;
    if(!failure.length || !manager.temporaryItem || manager.assessmentAssertion!=previous)return 123;
    [manager refreshIcons];
    if(manager.temporaryItem || [lastAllowedBundles containsObject:@"com.tencent.xinWeChat"])return 124;
    if([manager showItem:selected[@"id"] pid:selected[@"pid"] click:NO].length || mockDrags!=start+1)return 125;
    [manager restoreTemporaryItem];
    mockSlots=@[other,chat];mockIgnoreDrag=YES;
    if(![manager showItem:selected[@"id"] pid:selected[@"pid"] click:NO].length || manager.temporaryItem || mockDrags!=start+2)return 126;
    rejectActivation=mockActivateCount+2;
    NSString *rollbackError=[manager showItem:selected[@"id"] pid:selected[@"pid"] click:NO];
    rejectActivation=0;
    if(![rollbackError containsString:@"拒绝"] || !manager.returningTemporary){
        fprintf(stderr,"failed placement lost the error from returning the hidden item\n");return 145;
    }
    if([manager restoreTemporaryItem].length || manager.temporaryItem)return 146;
    mockIgnoreDrag=NO;revealDrag=NO;
    mockSlots=@[other,transient];
    [manager expand];
    if([manager showItem:selected[@"id"] pid:selected[@"pid"] click:NO].length || manager.expanded ||
       !manager.temporaryItem || mockDrags!=start+3)return 136;
    [manager restoreTemporaryItem];
    mockRejectAssessment=YES;
    if(![manager showItem:selected[@"id"] pid:selected[@"pid"] click:NO].length || manager.temporaryItem)return 127;
    mockRejectAssessment=NO;
    [manager.sections27 removeAllObjects];[manager.order27 removeAllObjects];
    [manager expand];
    mockRejectAssessment=YES;
    NSDictionary *rejected=moveTo(findItem([manager agentItems],@"WeChat"),@"hidden",nil);
    if(![rejected[@"error"] length] || manager.sections27[group] || manager.order27.count || !manager.expanded)return 128;
    mockRejectAssessment=NO;
    [manager collapse];
    mockSlots=@[];
    [manager agentItems];
    chat[@"identifier"]=@"";chat[@"title"]=@"First";chat[@"element"]=[NSObject new];
    NSMutableDictionary *second=chat.mutableCopy;second[@"title"]=@"Second";second[@"x"]=@1250;second[@"element"]=[NSObject new];
    mockSlots=@[chat,second];
    NSDictionary *first=findItem([manager agentItems],@"First");
    mockSlots=@[second];
    int presses=mockAXPressCount;
    if(!first || ![manager showItem:first[@"id"] pid:first[@"pid"] click:YES].length || mockAXPressCount!=presses)return 129;
    mockAXTrusted=NO;manager.sections27[@"sys:6"]=@"hidden";
    NSDictionary *wifi=findItem([manager agentItems],@"Wi-Fi");
    if([manager showItem:wifi[@"id"] pid:wifi[@"pid"] click:NO].length)return 130;
    mockPopupWindows=@[@{(__bridge NSString *)kCGWindowOwnerPID:@201,(__bridge NSString *)kCGWindowNumber:@123,
                         (__bridge NSString *)kCGWindowLayer:@(NSPopUpMenuWindowLevel)}];
    if(![manager temporaryInterfaceVisible])return 131;
    mockPopupWindows=nil;
    if([manager temporaryInterfaceVisible])return 132;
    [manager restoreTemporaryItem];mockAXTrusted=YES;
    mockScreenRecording=YES;
    mockSlots=@[other];
    manager.settings=@{@"captureTimeoutSeconds":@1};
    manager.lastError=@"";
    captureGate=dispatch_semaphore_create(0);
    [manager captureAgentItems:[manager agentItems] missingOnly:NO];
    if(!manager.capturing)return 134;
    deadline=[NSDate dateWithTimeIntervalSinceNow:2];
    while(manager.capturing && deadline.timeIntervalSinceNow>0)
        [NSRunLoop.mainRunLoop runUntilDate:[NSDate dateWithTimeIntervalSinceNow:0.01]];
    dispatch_semaphore_signal(captureGate);
    if(manager.capturing || ![manager.lastError isEqual:@"部分菜单栏图标捕获超时，可点击刷新重试。"])return 135;
    mockScreenRecording=NO;
    [manager stop];
    return 0;
}

static int checkRestoration(NSArray *slots, NSDictionary *settings) {
    NSDictionary *wifi=nil,*battery=nil;
    for(NSDictionary *slot in slots){
        if([slot[@"desc"] isEqual:@"Battery"])battery=slot;
        if([slot[@"desc"] isEqual:@"Wi-Fi"])wifi=slot;
    }
    NSMutableDictionary *chat=[slots[0] mutableCopy];
    chat[@"identifier"]=@"StableIcon";chat[@"x"]=@995;
    manager=[MBManager new];
    for(MockRunningApp27 *app in mockApps)if(app.processIdentifier==301)app.icon=MBControlImage();
    mockSlots=@[wifi];
    [manager apply:@{@"settings":settings,@"strings":@{@"电池":@"Battery"}}];
    NSDictionary *cold=findItem([manager agentItems],@"WeChat");
    int presses=mockAXPressCount;
    NSString *error=[manager showItem:cold[@"id"] pid:cold[@"pid"] click:YES];
    if(!error.length || postedClicks || mockAXPressCount!=presses || manager.temporaryItem){
        fprintf(stderr,"missing button sent %d clicks or reported success\n",postedClicks);return 100;
    }
    nextSlots=@[wifi,chat];
    if([manager showItem:cold[@"id"] pid:cold[@"pid"] click:YES].length || mockAXPressCount!=presses+1 ||
       CGRectGetMinX(manager.temporaryFrame)!=995 || [manager.temporaryItem[@"pid"] intValue]!=301){
        fprintf(stderr,"temporary press must resolve the named button and its popup anchor\n");return 101;
    }
    mockPopupWindows=@[@{(__bridge NSString *)kCGWindowOwnerPID:@301,(__bridge NSString *)kCGWindowNumber:@123,
        (__bridge NSString *)kCGWindowLayer:@(NSFloatingWindowLevel),
        (__bridge NSString *)kCGWindowBounds:CFBridgingRelease(CGRectCreateDictionaryRepresentation(CGRectMake(910,26,200,180)))}];
    if(![manager temporaryInterfaceVisible]){fprintf(stderr,"anchored popover must delay re-hiding\n");return 109;}
    mockPopupWindows=nil;
    if([manager temporaryInterfaceVisible])return 110;
    NSUInteger count=0;
    for(NSDictionary *row in [manager agentItems])if([row[@"pid"] intValue]==301)count++;
    if(count!=1){fprintf(stderr,"placeholder duplicated the real icon\n");return 102;}
    // Reopening the panel while the clicked app is temporarily visible must not
    // replace its artwork with the tighter, monochrome menu-bar capture.
    NSDictionary *revealed=findItem([manager agentItems],@"WeChat");
    NSArray *identity=@[revealed[@"id"],revealed[@"pid"]];
    if(![cold[@"image"] length] || ![revealed[@"image"] isEqual:cold[@"image"]] ||
       [manager panelButtonWidth:cold]!=[manager panelButtonWidth:revealed]){
        fprintf(stderr,"temporary reveal changed the original artwork or shifted the panel\n");return 117;
    }
    NSBitmapImageRep *symbol=(id)MBFallbackIconForEntry(nil,6,@"Wi-Fi",NO).representations.firstObject;
    captureImage=CGImageRetain(symbol.CGImage);
    mockScreenRecording=YES;
    [manager captureAgentItems:@[revealed] missingOnly:NO];
    if(!captureFinished(manager) || ![manager.imageURLs[identity] isEqual:cold[@"image"]]){
        fprintf(stderr,"temporary reveal replaced the hidden icon with a live crop\n");return 114;
    }
    // A capture queued in Visible must also be discarded if the user hides it before delivery.
    NSString *group=@"app:com.tencent.xinWeChat";
    [manager.sections27 removeObjectForKey:group];
    NSDictionary *visible=findItem([manager agentItems],@"WeChat");
    NSDictionary *(^bar)(int,CGFloat)=^NSDictionary *(int wid,CGFloat y){
        return @{(__bridge NSString *)kCGWindowOwnerName:@"MenuBarAgent",(__bridge NSString *)kCGWindowLayer:@24,
                 (__bridge NSString *)kCGWindowNumber:@(wid),(__bridge NSString *)kCGWindowBounds:
                 CFBridgingRelease(CGRectCreateDictionaryRepresentation(CGRectMake(0,y,1440,33)))};
    };
    mockPopupWindows=@[bar(31,0),bar(32,-900)];
    int captureFailures=0;
    missingCapture=YES;manager.lastError=@"";
    [manager captureAgentItems:@[visible] missingOnly:NO];
    if(![manager.lastError isEqual:@"当前系统不支持菜单栏窗口捕获。"] || manager.capturing){
        fprintf(stderr,"missing capture API silently accepted\n");captureFailures++;
    }
    missingCapture=NO;failCapture=YES;manager.lastError=@"";
    [manager captureAgentItems:@[visible] missingOnly:NO];
    if(!captureFinished(manager) || ![manager.lastError containsString:@"WeChat"] || ![manager.imageURLs[identity] isEqual:cold[@"image"]]){
        fprintf(stderr,"capture failure must report the icon and preserve its last image\n");captureFailures++;
    }
    if(lastCapture.origin.y!=0 || lastCapture.size.height!=33){
        fprintf(stderr,"captured a different display at y=%.1f\n",lastCapture.origin.y);captureFailures++;
    }
    failCapture=NO;manager.lastError=@"";mockPopupWindows=nil;
    if(captureFailures)return 144;
    [manager captureAgentItems:@[visible] missingOnly:NO];
    manager.sections27[group]=@"hidden";
    if(!manager.capturing || !captureFinished(manager) || ![manager.imageURLs[identity] isEqual:cold[@"image"]]){
        fprintf(stderr,"a late capture overwrote a newly hidden icon\n");return 115;
    }
    [manager.sections27 removeObjectForKey:group];
    [manager captureAgentItems:@[visible] missingOnly:NO];
    if(!captureFinished(manager) || ![manager.liveCapturedKeys containsObject:identity]){
        fprintf(stderr,"visible items must still receive fresh screenshots\n");return 116;
    }
    manager.sections27[group]=@"hidden";
    [manager.imageURLs removeObjectForKey:identity];
    [manager.images removeObjectForKey:identity];
    [manager.liveCapturedKeys removeObject:identity];
    [manager captureAgentItems:@[revealed] missingOnly:YES];
    if(!captureFinished(manager) || ![manager.imageURLs[identity] length]){
        fprintf(stderr,"a hidden item with no artwork must still accept its first capture\n");return 118;
    }
    mockScreenRecording=NO;
    CGImageRelease(captureImage);captureImage=NULL;
    [manager restoreTemporaryItem];
    [manager.agentCache removeAllObjects];
    mockSlots=@[wifi];
    NSArray *items=[manager agentItems];
    NSDictionary *wifiButton=findItem(items,@"Wi-Fi");
    nextSlots=@[wifi,battery];
    NSDictionary *returned=moveTo(findItem(items,@"Battery"),@"visible",wifiButton);
    if([returned[@"error"] length] || ![findItem(returned[@"items"],@"Battery")[@"section"] isEqual:@"visible"]){
        fprintf(stderr,"failed to restore system item with new PID\n");return 103;
    }
    nextSlots=@[chat,battery,wifi];
    returned=moveTo(findItem(returned[@"items"],@"WeChat"),@"visible",findItem(returned[@"items"],@"Battery"));
    if([returned[@"error"] length] || ![findItem(returned[@"items"],@"WeChat")[@"section"] isEqual:@"visible"]){
        fprintf(stderr,"failed to restore app with newly available identifier\n");return 104;
    }
    NSDictionary *real=findItem(returned[@"items"],@"WeChat");
    // Real requests wait off the AppKit queue and must not persist a pending edit.
    deferAssessment=YES;
    __block NSDictionary *applied=nil;
    dispatch_async(dispatch_get_global_queue(QOS_CLASS_USER_INITIATED,0),^{
        NSDictionary *result=moveTo(real,@"hidden",nil);
        dispatch_async(dispatch_get_main_queue(),^{applied=result;});
    });
    NSDate *deadline=[NSDate dateWithTimeIntervalSinceNow:2];
    while(!applied && deadline.timeIntervalSinceNow>0){
        [NSRunLoop.mainRunLoop runUntilDate:[NSDate dateWithTimeIntervalSinceNow:0.01]];
        if(finishAssessment){
            if([NSUserDefaults.standardUserDefaults dictionaryForKey:@"RockshinOps.MenuBar.Sections27"][@"app:com.tencent.xinWeChat"])return 115;
            finishAssessment([MockAssertion27 new],nil);
            finishAssessment=nil;
        }
    }
    deferAssessment=NO;
    if(!applied || [applied[@"error"] length] || ![findItem(applied[@"items"],@"WeChat")[@"section"] isEqual:@"hidden"])return 105;
    MockAssertion27 *prior=manager.assessmentAssertion;
    NSArray *order=manager.order27.copy;
    mockRejectAssessment=YES;
    NSDictionary *rejected=moveTo(wifiButton,@"hidden",nil);
    if(![rejected[@"error"] length] || !prior || prior.invalidated || manager.assessmentAssertion!=prior ||
       ![findItem(rejected[@"items"],@"Wi-Fi")[@"section"] isEqual:@"visible"] ||
       ![manager.order27 isEqual:order] || [NSUserDefaults.standardUserDefaults dictionaryForKey:@"RockshinOps.MenuBar.Sections27"][@"sys:6"]){
        fprintf(stderr,"rejected filter must retain previous assertion, layout and saved order\n");return 106;
    }
    mockRejectAssessment=NO;
    // A response delivered after a timed-out edit must never replace the older working filter.
    deferAssessment=YES;
    NSDictionary *timeout=moveTo(wifiButton,@"hidden",nil);
    if(![timeout[@"error"] length] || !finishAssessment || manager.sections27[@"sys:6"])return 111;
    MockAssertion27 *late=[MockAssertion27 new];
    finishAssessment(late,nil);
    finishAssessment=nil;
    deferAssessment=NO;
    if(!late.invalidated || prior.invalidated || manager.assessmentAssertion!=prior)return 112;
    if([moveTo(real,@"visible",nil)[@"error"] length] || manager.assertionError || manager.assessmentAssertion)return 107;
    chat[@"identifier"]=@"WiFi";
    NSMutableDictionary *second=chat.mutableCopy;second[@"x"]=@1030;
    mockSlots=@[chat,second,wifi];
    items=[manager agentItems];
    NSMutableSet *ids=[NSMutableSet new];
    for(NSDictionary *item in items)if([item[@"pid"] intValue]==301)[ids addObject:item[@"id"]];
    if(ids.count!=2 || ![findItem(items,@"Wi-Fi")[@"id"] isEqual:wifiButton[@"id"]]){
        fprintf(stderr,"similarly named app and system buttons must remain distinct\n");return 108;
    }
    [manager.agentCache removeAllObjects];
    manager.sections27[@"app:com.tencent.xinWeChat"]=@"hidden";
    mockSlots=@[wifi];
    cold=findItem([manager agentItems],@"WeChat");
    nextSlots=@[chat,second,wifi];
    presses=mockAXPressCount;
    if(![manager showItem:cold[@"id"] pid:cold[@"pid"] click:YES].length || mockAXPressCount!=presses || postedClicks){
        fprintf(stderr,"a placeholder cannot select between two different buttons\n");return 113;
    }
    [manager stop];
    return 0;
}

@interface DragManager27 : MBManager
@end
@implementation DragManager27
- (BOOL)inMenuBar:(NSPoint)point {return YES;}
@end

static int checkBarInteractions(NSArray *slots, NSDictionary *settings){
    manager=[DragManager27 new];
    [manager.sections27 removeAllObjects];[manager.order27 removeAllObjects];
    manager.control=(id)[MockControlItem27 new];
    NSMutableDictionary *options=settings.mutableCopy;
    options[@"showAllOnDrag"]=@YES;
    manager.settings=options;
    int failed=0;
    NSEvent *drag=[NSEvent mouseEventWithType:NSEventTypeLeftMouseDragged location:NSZeroPoint
        modifierFlags:NSEventModifierFlagCommand timestamp:0 windowNumber:0 context:nil eventNumber:0 clickCount:1 pressure:1];
    NSUInteger start=manager.assertionGeneration;
    manager.hoverTimer=[NSTimer scheduledTimerWithTimeInterval:10 target:manager selector:@selector(hover:) userInfo:nil repeats:NO];
    for(int i=0;i<30;i++)[manager event:drag];
    if(manager.hoverTimer.valid){fprintf(stderr,"drag left the old hover timer armed\n");failed++;}
    if(!manager.showingAll || manager.assertionGeneration!=start+1){
        fprintf(stderr,"one drag rebuilt the layout %lu times\n",manager.assertionGeneration-start);failed++;
    }
    [manager collapse];
    NSMutableDictionary *anonymous=[slots[0] mutableCopy];
    anonymous[@"bundle"]=@"";anonymous[@"title"]=@"Anonymous";
    mockSlots=@[anonymous,slots[1],slots[2]];
    NSArray *items=[manager agentItems];
    NSDictionary *unknown=findItem(items,@"Anonymous");
    if(!unknown || ![unknown[@"movable"] boolValue] || ![moveTo(unknown,@"hidden",nil)[@"error"] length] || manager.sections27.count){
        fprintf(stderr,"a PID-only icon cannot be hidden persistently\n");failed++;
    }
    [manager.sections27 removeAllObjects];
    NSDictionary *first=findItem(items,@"AlDente"), *second=findItem(items,@"ZeroTier");
    moveTo(first,@"hidden",nil);
    NSDictionary *added=moveTo(second,@"hidden",nil);
    NSArray *hidden=[manager itemsForPanel:added[@"items"]];
    if(hidden.count!=2 || ![hidden[0][@"id"] isEqual:first[@"id"]] || ![hidden[1][@"id"] isEqual:second[@"id"]]){
        fprintf(stderr,"move to Hidden reversed the preview order\n");failed++;
    }
    [manager expand];
    mockRejectAssessment=YES;
    NSString *error=[manager showItem:first[@"id"] pid:first[@"pid"] click:NO];
    mockRejectAssessment=NO;
    if(!error.length || !manager.expanded || !manager.rehideTimer.valid || manager.temporaryItem){
        fprintf(stderr,"rejected temporary reveal lost the previous expansion\n");failed++;
    }
    [manager collapse];
    manager.temporaryItem=@{@"groupKey":@"sys:6",@"pid":@200};
    manager.temporaryFrame=CGRectMake(800,4,26,24);
    mockPopupWindows=@[@{(__bridge NSString *)kCGWindowOwnerPID:@201,(__bridge NSString *)kCGWindowNumber:@123,
                        (__bridge NSString *)kCGWindowLayer:@(NSPopUpMenuWindowLevel)}];
    if(![manager temporaryInterfaceVisible]){
        fprintf(stderr,"live system icon ignored its Control Center menu\n");failed++;
    }
    manager.temporaryItem=@{@"groupKey":@"sys:4",@"pid":@204};
    if([manager temporaryInterfaceVisible])return 143;
    mockPopupWindows=nil;
    [manager stop];
    return failed ? 142 : 0;
}

int main(void) {
    @autoreleasepool {
        // Isolate UserDefaults state for deterministic test runs.
        [NSUserDefaults.standardUserDefaults removeObjectForKey:@"RockshinOps.MenuBar.Sections27"];
        [NSUserDefaults.standardUserDefaults removeObjectForKey:@"RockshinOps.MenuBar.Order27"];

        mockApps = [@[
            makeApp(@"dev.rockshinops.desktop", @"RockshinOps", 100),
            makeApp(@"dev.rockshinops.desktop.dev", @"RockshinOps Dev", 101),
            makeApp(@"com.apple.MenuBarAgent", @"MenuBarAgent", 200),
            makeApp(@"com.apple.controlcenter", @"Control Center", 201),
            makeApp(@"com.apple.TextInputMenuAgent", @"Input Sources", 204),
            makeApp(@"com.tencent.xinWeChat", @"WeChat", 301),
            makeApp(@"com.apphousekitchen.aldente-pro", @"AlDente", 302),
            makeApp(@"com.zerotier.ZeroTier-One", @"ZeroTier", 303),
        ] mutableCopy];

        MockOwnItem27 *ownStorage=[MockOwnItem27 new];
        ownStorage.autosaveName=@"rockshinops.storage"; ownStorage.visible=YES;
        ownStorage.button=[MockOwnButton27 new]; ownStorage.button.toolTip=@"113.8 GB";
        MockOwnItem27 *ownBattery=[MockOwnItem27 new];
        ownBattery.autosaveName=@"rockshinops.charge"; ownBattery.visible=YES;
        ownBattery.button=[MockOwnButton27 new]; ownBattery.button.toolTip=@"Own Battery";
        mockOwnItems=[@[ownStorage,ownBattery] mutableCopy];
        id fakeElement = [NSObject new];
        NSArray<NSDictionary *> *allLiveSlots = @[
            @{@"pid": @301, @"bundle": @"com.tencent.xinWeChat", @"owner": @"WeChat", @"identifier": @"", @"title": @"WeChat", @"desc": @"", @"x": @900, @"y": @0, @"width": @26, @"height": @24, @"element": fakeElement},
            @{@"pid": @302, @"bundle": @"com.apphousekitchen.aldente-pro", @"owner": @"AlDente", @"identifier": @"", @"title": @"AlDente", @"desc": @"", @"x": @940, @"y": @0, @"width": @26, @"height": @24, @"element": fakeElement},
            // ZeroTier-like non-AX app with empty title/desc/identifier
            @{@"pid": @303, @"bundle": @"com.zerotier.ZeroTier-One", @"owner": @"ZeroTier", @"identifier": @"", @"title": @"", @"desc": @"", @"x": @980, @"y": @0, @"width": @26, @"height": @24, @"element": fakeElement},
            // macOS 27 built-in overflow chevron « (must be filtered out, and overlapping items marked overflowed)
            @{@"pid": @200, @"bundle": @"com.apple.MenuBarAgent", @"owner": @"Control Center", @"identifier": @"menu-bar-overflow-indicator", @"title": @"«", @"desc": @"Show Hidden Menu Bar Items", @"x": @905, @"y": @0, @"width": @22, @"height": @24, @"element": fakeElement},
            @{@"pid": @204, @"bundle": @"com.apple.TextInputMenuAgent", @"owner": @"Input Sources", @"identifier": @"", @"title": @"Input Sources", @"desc": @"", @"x": @1070, @"y": @0, @"width": @26, @"height": @24, @"element": fakeElement},
            @{@"pid": @101, @"bundle": @"dev.rockshinops.desktop.dev", @"owner": @"RockshinOps Dev", @"identifier": @"RockshinOps.MenuBar.Toggle", @"title": @"Other toggle", @"desc": @"", @"x": @1010, @"y": @0, @"width": @26, @"height": @24, @"element": fakeElement},
            @{@"pid": @101, @"bundle": @"dev.rockshinops.desktop.dev", @"owner": @"RockshinOps Dev", @"identifier": @"rockshinops.storage", @"title": @"Other disk", @"desc": @"", @"x": @1040, @"y": @0, @"width": @26, @"height": @24, @"element": fakeElement},
            // The local toggle is an independent visible item. Ignore the other copy above.
            @{@"pid": @(getpid()), @"bundle": @"dev.rockshinops.desktop", @"owner": @"RockshinOps", @"identifier": @"RockshinOps.MenuBar.Toggle", @"title": @"", @"desc": @"", @"x": @1020, @"y": @0, @"width": @26, @"height": @24, @"element": fakeElement},
            @{@"pid": @100, @"bundle": @"dev.rockshinops.desktop", @"owner": @"RockshinOps", @"identifier": @"rockshinops.storage", @"title": @"113.8 GB", @"desc": @"113.8 GB", @"x": @1050, @"y": @0, @"width": @72, @"height": @24, @"element": fakeElement},
            // Controllable Apple system items (including camelCase screenMirroring)
            @{@"pid": @200, @"bundle": @"com.apple.MenuBarAgent", @"owner": @"Control Center", @"identifier": @"com.apple.menuextra.battery", @"title": @"", @"desc": @"Battery", @"x": @1100, @"y": @0, @"width": @30, @"height": @24, @"element": fakeElement},
            @{@"pid": @200, @"bundle": @"com.apple.MenuBarAgent", @"owner": @"Control Center", @"identifier": @"com.apple.menuextra.wifi", @"title": @"", @"desc": @"Wi-Fi", @"x": @1140, @"y": @0, @"width": @26, @"height": @24, @"element": fakeElement},
            @{@"pid": @200, @"bundle": @"com.apple.MenuBarAgent", @"owner": @"Control Center", @"identifier": @"com.apple.menuextra.screenMirroring", @"title": @"", @"desc": @"Screen Mirroring", @"x": @1170, @"y": @0, @"width": @26, @"height": @24, @"element": fakeElement},
            // Non-controllable Apple system items (fixed)
            @{@"pid": @200, @"bundle": @"com.apple.MenuBarAgent", @"owner": @"Control Center", @"identifier": @"primaryBentoBox", @"title": @"", @"desc": @"Control Center", @"x": @1200, @"y": @0, @"width": @26, @"height": @24, @"element": fakeElement},
            @{@"pid": @200, @"bundle": @"com.apple.MenuBarAgent", @"owner": @"Control Center", @"identifier": @"com.apple.menuextra.clock", @"title": @"", @"desc": @"Clock", @"x": @1260, @"y": @0, @"width": @70, @"height": @24, @"element": fakeElement},
            @{@"pid": @200, @"bundle": @"com.apple.MenuBarAgent", @"owner": @"Control Center", @"identifier": @"com.apple.Siri", @"title": @"", @"desc": @"Siri", @"x": @1340, @"y": @0, @"width": @26, @"height": @24, @"element": fakeElement},
        ];
        NSDictionary *presentation=@{@"pid":@204,@"bundle":@"com.apple.TextInputMenuAgent",@"identifier":@"",@"title":@"WeType",@"desc":@"",@"x":@600,@"y":@0,@"width":@24,@"height":@24};
        NSMutableDictionary *duplicate=presentation.mutableCopy; duplicate[@"title"]=@""; duplicate[@"desc"]=@"WeType";
        NSMutableDictionary *separate=presentation.mutableCopy; separate[@"x"]=@640;
        NSArray *distinct=MBFilterAndTagAgentSlots(@[presentation,duplicate,separate]);
        if(distinct.count!=2){fprintf(stderr,"duplicate accessibility presentations must collapse, distinct slots must remain\n");return 85;}
        NSDictionary *overflow=@{@"pid":@200,@"bundle":@"com.apple.MenuBarAgent",@"identifier":@"menu-bar-overflow-indicator",@"x":@650,@"y":@0,@"width":@24,@"height":@24};
        NSArray *hiddenOverlap=MBFilterAndTagAgentSlots(@[presentation,duplicate,overflow]);
        if(hiddenOverlap.count!=2){fprintf(stderr,"overlapping overflow slots must not be collapsed\n");return 86;}
        mockSlots = allLiveSlots;

        manager = [MBManager new];
        NSDictionary *settings = @{@"enabled": @YES, @"alwaysHidden": @YES, @"usePanel": @YES, @"rehideDelay": @15, @"temporaryRevealSeconds": @15, @"revealCheckInterval": @0.5, @"captureTimeoutSeconds": @5, @"divider": @"line", @"light": @{@"tint": @"none", @"shape": @"none"}, @"dark": @{@"tint": @"none", @"shape": @"none"}};
        NSString *err = [manager apply:@{@"settings": settings, @"strings": @{}}];
        if (err.length) { fprintf(stderr, "apply failed: %s\n", err.UTF8String); return 1; }
        // On macOS 27 only the toggle control status item is created — no divider or always item!
        if (!manager.control || manager.divider || manager.always || mockStatusBar.createdCount != 1) {
            fprintf(stderr, "expected only control item on macOS 27 (created=%d, divider=%d, always=%d)\n", mockStatusBar.createdCount, manager.divider != nil, manager.always != nil);
            return 2;
        }
        // Initially nothing is hidden, so no assessment assertion should be active yet.
        if (mockActivateCount != 0 || manager.assessmentAssertion != nil) {
            fprintf(stderr, "should not activate assessment when nothing is hidden\n"); return 3;
        }

        NSDictionary *st = [manager state];
        if (![st[@"agentLayout"] boolValue]) {fprintf(stderr,"macOS 27 must report agent layout\n");return 87;}
        NSArray *items = st[@"items"];
        if (items.count != 13) { fprintf(stderr, "expected 13 items, got %lu\n", (unsigned long)items.count); return 4; }
        NSDictionary *wechat = findItem(items, @"WeChat");
        NSDictionary *aldente = findItem(items, @"AlDente");
        NSDictionary *zerotier = findItem(items, @"ZeroTier");
        NSDictionary *battery = findItem(items, @"Battery");
        NSDictionary *wifi = findItem(items, @"Wi-Fi");
        NSDictionary *mirroring = findItem(items, @"Screen Mirroring");
        NSDictionary *clock = findItem(items, @"Clock");
        NSDictionary *cc = findItem(items, @"Control Center");
        NSDictionary *siri = findItem(items, @"Siri");
        NSDictionary *storage = findItem(items, @"113.8 GB");
        if (!wechat || !aldente || !zerotier || !battery || !wifi || !mirroring || !clock || !cc || !siri || !storage) {
            fprintf(stderr, "missing expected items in state\n"); return 5;
        }
        if (findItem(items, @"Other toggle") || findItem(items, @"Other disk") || findItem(items, @"Show Hidden Menu Bar Items") || findItem(items, @"«")) {
            fprintf(stderr, "other copies and the overflow chevron must be excluded\n"); return 5;
        }
        NSDictionary *toggle=findItem(items,@"展开或收起隐藏图标");
        if(![toggle[@"toggle"] boolValue] || ![toggle[@"own"] boolValue] || ![toggle[@"movable"] boolValue] ||
           ![toggle[@"section"] isEqual:@"visible"] || [toggle[@"x"] intValue]!=1020 || ![toggle[@"image"] length]){
            fprintf(stderr,"toggle must be rendered at the native position\n");return 116;
        }
        for(NSString *section in @[@"hidden",@"alwaysHidden"]){
            NSDictionary *refused=moveTo(toggle,section,nil);
            if(![refused[@"error"] isEqual:@"展开按钮只能在可见区内移动。"] || manager.sections27.count || manager.order27.count || mockActivateCount || mockDrags ||
               ![findItem(refused[@"items"],@"展开或收起隐藏图标")[@"section"] isEqual:@"visible"])return 117;
        }
        // WeChat overlapped the overflow chevron at x=905 so it must be flagged overflowed; AlDente at x=940 is clear.
        NSDictionary *wechatCache = manager.agentCache[@"app:com.tencent.xinWeChat::0"];
        NSDictionary *aldenteCache = manager.agentCache[@"app:com.apphousekitchen.aldente-pro::0"];
        if (![wechatCache[@"overflowed"] boolValue] || [aldenteCache[@"overflowed"] boolValue]) {
            fprintf(stderr, "overflow tagging wrong: wechat=%@ aldente=%@\n", wechatCache[@"overflowed"], aldenteCache[@"overflowed"]); return 5;
        }
        if (![wechat[@"movable"] boolValue] || ![zerotier[@"movable"] boolValue] || ![battery[@"movable"] boolValue] || ![wifi[@"movable"] boolValue] || ![mirroring[@"movable"] boolValue]) {
            fprintf(stderr, "third-party & controllable system items (including screenMirroring) must be movable\n"); return 6;
        }
        if ([clock[@"movable"] boolValue] || [cc[@"movable"] boolValue] || [siri[@"movable"] boolValue] || ![storage[@"movable"] boolValue]) {
            fprintf(stderr, "Clock, Control Center and Siri must be fixed, but our metric must be movable\n"); return 7;
        }

        NSDictionary *ownCharge=findItem(items,@"Own Battery");
        if (![ownCharge[@"own"] boolValue] || ![storage[@"own"] boolValue] || [wifi[@"own"] boolValue] || ![ownCharge[@"movable"] boolValue]) { fprintf(stderr,"battery item must be independently movable\n"); return 71; }
        // Exercise the same native drag and readback as for the disk, using a 28pt toggle.
        mockSlots=@[
            @{@"pid":@(getpid()),@"bundle":@"dev.rockshinops.desktop",@"identifier":@"RockshinOps.MenuBar.Toggle",@"x":@886,@"y":@4,@"width":@28,@"height":@24},
            @{@"pid":@(getpid()),@"bundle":@"dev.rockshinops.desktop",@"identifier":@"rockshinops.charge",@"x":@780,@"y":@4,@"width":@75,@"height":@24}
        ];
        NSDictionary *reordered=moveTo(toggle,@"visible",ownCharge);
        if([reordered[@"error"] length] || mockDrags!=1 || [findItem(reordered[@"items"],toggle[@"name"])[@"x"] intValue]!=780 ||
           !manager.control || manager.sections27.count || mockActivateCount)return 118;
        NSDictionary *right=moveTo(toggle,@"visible",nil);
        if([right[@"error"] length] || mockDrags!=2 || [findItem(right[@"items"],toggle[@"name"])[@"x"] intValue]!=886 ||
           !manager.control || manager.sections27.count || mockActivateCount)return 119;
        mockDrags=0;
        // Simulate stale saved panel order and the opposite order on the actual bar.
        mockSlots=@[
            @{@"pid":@(getpid()),@"bundle":@"dev.rockshinops.desktop",@"identifier":@"rockshinops.storage",@"x":@860,@"y":@4,@"width":@80,@"height":@24},
            @{@"pid":@(getpid()),@"bundle":@"dev.rockshinops.desktop",@"identifier":@"rockshinops.charge",@"x":@780,@"y":@4,@"width":@75,@"height":@24}
        ];
        manager.order27=[@[@"own:rockshinops.storage",@"own:rockshinops.charge"] mutableCopy];
        NSArray *physical=[manager agentItems];
        if(![physical.firstObject[@"id"] isEqual:ownCharge[@"id"]] || [physical.firstObject[@"x"] intValue]!=780) {
            fprintf(stderr,"saved order must not override the actual battery and disk positions\n");return 88;
        }
        NSDictionary *moveDisk=@{@"id":storage[@"id"],@"pid":storage[@"pid"],@"section":@"visible",@"before":ownCharge[@"id"],@"beforePID":ownCharge[@"pid"]};
        int editorError=checkEditorOrdering(moveDisk,mockSlots);
        if(editorError)return editorError;
        mockButtons=1;
        if(![MBMove(moveDisk)[@"error"] isEqual:@"移动菜单栏图标前请松开鼠标。"] || mockDrags)return 97;
        mockButtons=0;
        NSDictionary *moved=MBMove(moveDisk);
        if([moved[@"error"] length] || mockDrags!=1 || ![moved[@"items"][0][@"id"] isEqual:storage[@"id"]]) {
            fprintf(stderr,"disk move failed, drags=%d error=%s\n",mockDrags,[moved[@"error"] UTF8String]);return 89;
        }
        mockIgnoreDrag=YES;
        NSDictionary *appendDisk=@{@"id":storage[@"id"],@"pid":storage[@"pid"],@"section":@"visible",@"before":@0,@"beforePID":@0,@"atEnd":@YES};
        NSDictionary *denied=MBMove(appendDisk);
        if(![denied[@"error"] length] || mockDrags!=2 || ![denied[@"items"][0][@"id"] isEqual:storage[@"id"]] || manager.moving) {
            fprintf(stderr,"unconfirmed drop must report the unchanged physical order\n");return 90;
        }
        mockIgnoreDrag=NO;
        NSArray *pair=mockSlots;
        mockSlots=@[mockSlots[0]];
        if(![MBMove(appendDisk)[@"error"] length] || mockDrags!=2) {
            fprintf(stderr,"must not drag toward a missing AX slot\n");return 91;
        }
        mockSlots=[pair arrayByAddingObject:@{@"pid":@200,@"bundle":@"com.apple.MenuBarAgent",@"identifier":@"menu-bar-overflow-indicator",@"x":@780,@"y":@4,@"width":@22,@"height":@24}];
        if(![MBMove(appendDisk)[@"error"] length] || mockDrags!=2) {
            fprintf(stderr,"must not drag a metric behind the overflow indicator\n");return 92;
        }
        mockSlots=pair;
        NSDictionary *appended=MBMove(appendDisk);
        if([appended[@"error"] length] || mockDrags!=3 || ![appended[@"items"][0][@"id"] isEqual:ownCharge[@"id"]]) {
            fprintf(stderr,"appending must move the disk to the right of the battery\n");return 93;
        }
        NSDictionary *hideDisk=@{@"id":storage[@"id"],@"pid":storage[@"pid"],@"section":@"hidden",@"before":@0,@"beforePID":@0};
        if([MBMove(hideDisk)[@"error"] length] || ownStorage.visible || mockDrags!=3)return 94;
        mockIgnoreDrag=YES;
        if(![MBMove(moveDisk)[@"error"] length] || ownStorage.visible || !ownBattery.visible || mockDrags!=4) {
            fprintf(stderr,"failed reveal and reorder must restore only the original hidden item\n");return 95;
        }
        mockIgnoreDrag=NO;
        if([MBMove(moveDisk)[@"error"] length] || !ownStorage.visible || mockDrags!=5 || !manager.control) {
            fprintf(stderr,"restoring at a specific position must move the icon and retain the toggle\n");return 96;
        }
        mockSlots=allLiveSlots;
        manager.order27=[NSMutableArray new];
        NSDictionary *hideOwn=MBMove(@{@"id":storage[@"id"],@"pid":storage[@"pid"],@"section":@"hidden",@"before":@0,@"beforePID":@0});
        if ([hideOwn[@"error"] length] || ownStorage.visible || !ownBattery.visible || !manager.control ||
            ![findItem(hideOwn[@"items"],@"113.8 GB")[@"section"] isEqualToString:@"hidden"]) {
            fprintf(stderr,"own storage must hide independently and retain the toggle\n"); return 72;
        }
        NSArray *otherSlots=mockSlots;
        mockSlots=@[@{@"pid":@(getpid()),@"bundle":@"dev.rockshinops.desktop",@"identifier":@"rockshinops.storage",
                      @"x":@860,@"y":@4,@"width":@80,@"height":@24}];
        NSString *ownReveal=[manager showItem:storage[@"id"] pid:storage[@"pid"] click:YES];
        if(CGRectGetMinX(manager.temporaryFrame)!=860)return 114;
        mockSlots=otherSlots;
        if(ownReveal.length || !ownStorage.visible || mockOwnClickCount!=1) {fprintf(stderr,"own hidden item must reveal and open\n");return 76;}
        [manager restoreTemporaryItem];
        if(ownStorage.visible || !ownBattery.visible){fprintf(stderr,"temporary own item must re-hide\n");return 77;}
        [manager expand];
        if(!ownStorage.visible || !ownBattery.visible) { fprintf(stderr,"expand must restore own hidden item\n");return 73; }
        [manager collapse];
        if(ownStorage.visible || !ownBattery.visible) { fprintf(stderr,"collapse must hide only selected own item\n");return 74; }
        NSDictionary *restoreOwn=MBMove(@{@"id":storage[@"id"],@"pid":storage[@"pid"],@"section":@"visible",@"before":@0,@"beforePID":@0});
        if([restoreOwn[@"error"] length] || !ownStorage.visible || !ownBattery.visible) {fprintf(stderr,"own item must restore\n");return 75;}

        NSDictionary *hideBattery=MBMove(@{@"id":ownCharge[@"id"],@"pid":ownCharge[@"pid"],@"section":@"alwaysHidden",@"before":@0,@"beforePID":@0});
        if([hideBattery[@"error"] length] || ownBattery.visible || !ownStorage.visible || !manager.control){fprintf(stderr,"battery must hide independently\n");return 78;}
        MBManager *restoredOwn=[MBManager new];
        restoredOwn.control=manager.control; restoredOwn.settings=manager.settings;
        [restoredOwn syncOwnItems];
        if(ownBattery.visible || !ownStorage.visible){fprintf(stderr,"saved independent battery section must survive manager restart\n");return 81;}
        restoredOwn.control=nil;
        [manager expand];
        if(ownBattery.visible || !ownStorage.visible){fprintf(stderr,"always hidden battery must stay hidden when expanded\n");return 79;}
        [manager collapse];
        NSDictionary *restoreBattery=MBMove(@{@"id":ownCharge[@"id"],@"pid":ownCharge[@"pid"],@"section":@"visible",@"before":@0,@"beforePID":@0});
        if([restoreBattery[@"error"] length] || !ownBattery.visible || !ownStorage.visible){fprintf(stderr,"battery must restore\n");return 80;}
        NSDictionary *input=findItem(items,@"Input Sources");
        if(!input || ![input[@"movable"] boolValue]){fprintf(stderr,"input source must be found\n");return 82;}
        NSDictionary *hideInput=MBMove(@{@"id":input[@"id"],@"pid":input[@"pid"],@"section":@"hidden",@"before":@0,@"beforePID":@0});
        if([hideInput[@"error"] length] || [lastAllowedSystem containsObject:@4] || [lastAllowedBundles containsObject:@"com.apple.TextInputMenuAgent"]){
            fprintf(stderr,"hidden input source must not be allowed again by its host bundle\n");return 83;
        }
        NSDictionary *restoreInput=MBMove(@{@"id":input[@"id"],@"pid":input[@"pid"],@"section":@"visible",@"before":@0,@"beforePID":@0});
        if([restoreInput[@"error"] length] || manager.assessmentAssertion){fprintf(stderr,"restoring input source must remove its filter\n");return 84;}
        mockActivateCount=0; mockInvalidateCount=0;
        // 1. Reject moving fixed item (Clock)
        NSDictionary *badMove = MBMove(@{@"id": clock[@"id"], @"pid": clock[@"pid"], @"section": @"hidden", @"before": @0, @"beforePID": @0});
        if (![badMove[@"error"] isEqualToString:@"此系统图标位置固定，无法移动。"]) {
            fprintf(stderr, "expected fixed item error, got: %s\n", [badMove[@"error"] UTF8String]); return 8;
        }

        // 2. Move WeChat -> hidden and Battery -> alwaysHidden
        NSDictionary *m1 = MBMove(@{@"id": wechat[@"id"], @"pid": wechat[@"pid"], @"section": @"hidden", @"before": @0, @"beforePID": @0});
        if ([m1[@"error"] length]) { fprintf(stderr, "move WeChat failed: %s\n", [m1[@"error"] UTF8String]); return 9; }
        if (mockActivateCount != 1 || [lastAllowedBundles containsObject:@"com.tencent.xinWeChat"] || ![lastAllowedBundles containsObject:@"dev.rockshinops.desktop"] || ![lastAllowedBundles containsObject:@"com.apphousekitchen.aldente-pro"]) {
            fprintf(stderr, "WeChat hide assertion wrong: count=%d bundles=%s\n", mockActivateCount, lastAllowedBundles.description.UTF8String); return 10;
        }

        NSDictionary *m2 = MBMove(@{@"id": battery[@"id"], @"pid": battery[@"pid"], @"section": @"alwaysHidden", @"before": @0, @"beforePID": @0});
        if ([m2[@"error"] length]) { fprintf(stderr, "move Battery failed: %s\n", [m2[@"error"] UTF8String]); return 11; }
        if (mockActivateCount != 2 || [lastAllowedSystem containsObject:@0] || ![lastAllowedSystem containsObject:@2] || ![lastAllowedSystem containsObject:@6] || ![lastAllowedSystem containsObject:@8]) {
            fprintf(stderr, "Battery alwaysHidden assertion wrong: system=%s\n", lastAllowedSystem.description.UTF8String); return 12;
        }
        // Old assertion must be invalidated after new assertion activates (flicker-free swap)
        if (mockInvalidateCount != 1) { fprintf(stderr, "expected 1 invalidated old assertion, got %d\n", mockInvalidateCount); return 13; }

        // 3. Simulate MenuBarAgent actually hiding WeChat and Battery from AX live slots
        NSMutableArray *afterHide = [NSMutableArray new];
        for (NSDictionary *s in allLiveSlots) {
            if ([s[@"bundle"] isEqualToString:@"com.tencent.xinWeChat"] || [s[@"identifier"] isEqualToString:@"com.apple.menuextra.battery"]) continue;
            [afterHide addObject:s];
        }
        mockSlots = afterHide;
        NSArray *cachedItems = [manager state][@"items"];
        NSDictionary *cachedWeChat = findItem(cachedItems, @"WeChat");
        NSDictionary *cachedBattery = findItem(cachedItems, @"Battery");
        if (!cachedWeChat || ![cachedWeChat[@"section"] isEqualToString:@"hidden"] || !cachedBattery || ![cachedBattery[@"section"] isEqualToString:@"alwaysHidden"]) {
            fprintf(stderr, "concealed items must remain in state from cache\n"); return 14;
        }

        // 4. Expand reveals hidden (WeChat allowed), keeps alwaysHidden (Battery excluded)
        [manager expand];
        if (![lastAllowedBundles containsObject:@"com.tencent.xinWeChat"] || [lastAllowedSystem containsObject:@0]) {
            fprintf(stderr, "expand should reveal hidden but keep alwaysHidden concealed\n"); return 15;
        }
        // 5. Collapse re-hides WeChat
        [manager collapse];
        if ([lastAllowedBundles containsObject:@"com.tencent.xinWeChat"] || [lastAllowedSystem containsObject:@0]) {
            fprintf(stderr, "collapse should conceal both hidden and alwaysHidden\n"); return 16;
        }

        // 6. Temporary single-item reveal via showItem:pid:click:NO
        // The synthetic overflow indicator covers WeChat in the discovery fixture.
        nextSlots=[allLiveSlots filteredArrayUsingPredicate:[NSPredicate predicateWithFormat:@"identifier != %@",@"menu-bar-overflow-indicator"]];
        NSString *revealErr = [manager showItem:cachedWeChat[@"id"] pid:cachedWeChat[@"pid"] click:NO];
        if (revealErr.length || ![lastAllowedBundles containsObject:@"com.tencent.xinWeChat"] || [lastAllowedSystem containsObject:@0]) {
            fprintf(stderr, "temporary reveal failed: err=%s bundles=%s\n", revealErr.UTF8String, lastAllowedBundles.description.UTF8String); return 17;
        }
        mockSlots=afterHide;
        // Restore re-conceals WeChat
        [manager restoreTemporaryItem];
        if ([lastAllowedBundles containsObject:@"com.tencent.xinWeChat"]) {
            fprintf(stderr, "restoreTemporaryItem must re-hide WeChat\n"); return 18;
        }

        // 7. AXPress click on a live item (AlDente)
        NSString *clickErr = [manager showItem:aldente[@"id"] pid:aldente[@"pid"] click:YES];
        if (clickErr.length || mockAXPressCount != 1) {
            fprintf(stderr, "AXPress click failed: err=%s count=%d\n", clickErr.UTF8String, mockAXPressCount); return 19;
        }

        // 8. Show all sections invalidates assertion completely
        manager.showingAll = YES;
        [manager expand];
        if (manager.assessmentAssertion != nil) { fprintf(stderr, "showingAll must clear assertion\n"); return 20; }
        [manager collapse];

        // 9. Explicit error surfacing if macOS 27.4+ rejects assessment assertion
        mockRejectAssessment = YES;
        [manager syncAssessmentAssertion];
        NSDictionary *rejectedState = [manager state];
        if (![rejectedState[@"error"] isEqualToString:@"当前 macOS 版本拒绝了菜单栏隐藏请求，暂无法自动隐藏图标。"]) {
            fprintf(stderr, "expected explicit rejection error, got: %s\n", [rejectedState[@"error"] UTF8String]); return 21;
        }
        mockRejectAssessment = NO;

        // 10. Restart reconstruction from NSUserDefaults: new manager immediately knows WeChat & Battery are hidden!
        [manager stop];
        if (manager.assessmentAssertion != nil) { fprintf(stderr, "stop must invalidate assertion\n"); return 22; }
        MBManager *restarted = [MBManager new];
        [restarted apply:@{@"settings": settings, @"strings": @{}}];
        NSArray *restartedItems = [restarted state][@"items"];
        if (![findItem(restartedItems, @"WeChat")[@"section"] isEqualToString:@"hidden"] || ![findItem(restartedItems, @"电池")[@"section"] isEqualToString:@"alwaysHidden"]) {
            fprintf(stderr, "restarted manager must reconstruct concealed items from saved layout\n"); return 23;
        }
        [restarted stop];

        // A new build may lose AX permission while the saved sections remain active.
        mockAXTrusted = NO;
        MBManager *restricted = [MBManager new];
        [restricted apply:@{@"settings": settings, @"strings": @{}}];
        NSDictionary *limitedState = [restricted state];
        NSArray *limited = limitedState[@"items"];
        NSDictionary *savedChat = findItem(limited, @"WeChat");
        if ([limitedState[@"accessibility"] boolValue] || limited.count != 4 ||
            ![savedChat[@"section"] isEqual:@"hidden"] ||
            ![findItem(limited, @"电池")[@"section"] isEqual:@"alwaysHidden"]) {
            fprintf(stderr, "saved hidden groups disappeared without AX: count=%lu\n", (unsigned long)limited.count); return 30;
        }
        int previousPressCount = mockAXPressCount;
        if ([restricted showItem:savedChat[@"id"] pid:savedChat[@"pid"] click:NO].length ||
            ![lastAllowedBundles containsObject:@"com.tencent.xinWeChat"] || [lastAllowedSystem containsObject:@0]) {
            fprintf(stderr, "panel could not temporarily reveal its own hidden group\n"); return 31;
        }
        [restricted restoreTemporaryItem];
        if ([lastAllowedBundles containsObject:@"com.tencent.xinWeChat"] ||
            ![restricted showItem:savedChat[@"id"] pid:savedChat[@"pid"] click:YES].length ||
            mockAXPressCount != previousPressCount) {
            fprintf(stderr, "temporary reveal must re-hide without pressing another app's menu\n"); return 32;
        }
        [restricted stop];
        mockAXTrusted = YES;

        runningBundlePath = @"/build/RockshinOps.app";
        MBManager *otherCopy = [MBManager new];
        [otherCopy apply:@{@"settings": settings, @"strings": @{}}];
        if (!otherCopy.control || otherCopy.assessmentAssertion || ![[otherCopy state][@"error"] length]) {
            fprintf(stderr, "another copy's filter can hide its own toggle and metrics\n"); return 33;
        }
        [otherCopy stop];
        runningBundlePath = @"/Applications/RockshinOps.app";

        int result=checkRestoration(allLiveSlots,settings);
        if(result)return result;
        result=checkTransitions(allLiveSlots,settings);
        if(result)return result;
        result=checkBarInteractions(allLiveSlots,settings);
        if(result)return result;

        // 11. Verify MBStripMenuBarBackground strips opaque light-grey menu bar backdrop
        // for both monochrome glyphs and colorful icons with white interiors.
        {
            CGColorSpaceRef cs = CGColorSpaceCreateDeviceRGB();
            size_t W = 40, H = 40;
            // (a) Monochrome dark glyph centered on opaque light grey (225,225,225)
            uint8_t *monoBuf = calloc(W * H, 4);
            for (size_t y = 0; y < H; y++) {
                for (size_t x = 0; x < W; x++) {
                    uint8_t *p = &monoBuf[(y * W + x) * 4];
                    BOOL inside = (x >= 14 && x <= 25 && y >= 14 && y <= 25);
                    p[0] = p[1] = p[2] = inside ? 20 : 225;
                    p[3] = 255;
                }
            }
            CGContextRef mctx = CGBitmapContextCreate(monoBuf, W, H, 8, W * 4, cs, (CGBitmapInfo)kCGImageAlphaPremultipliedLast | kCGBitmapByteOrder32Big);
            CGImageRef mSrc = CGBitmapContextCreateImage(mctx);
            CGImageRef mOut = MBStripMenuBarBackground(mSrc,NO);
            NSImage *icon=MBCapturedIcon(mOut);
            NSImageRep *preview=icon.representations.firstObject;
            if(!NSEqualSizes(icon.size,NSMakeSize(24,24)) || preview.pixelsWide!=12 || preview.pixelsHigh!=12) {
                fprintf(stderr,"transparent margins must not shrink the 24pt panel and layout icons\n");return 24;
            }
            uint8_t *mCheck = calloc(W * H, 4);
            CGContextRef mc2 = CGBitmapContextCreate(mCheck, W, H, 8, W * 4, cs, (CGBitmapInfo)kCGImageAlphaPremultipliedLast | kCGBitmapByteOrder32Big);
            CGContextDrawImage(mc2, CGRectMake(0, 0, W, H), mOut);
            if (mCheck[(0 * W + 0) * 4 + 3] != 0 || mCheck[(20 * W + 20) * 4 + 3] < 200) {
                fprintf(stderr, "monochrome bg strip failed: cornerA=%u centerA=%u\n", mCheck[3], mCheck[(20 * W + 20) * 4 + 3]); return 24;
            }
            CGContextRelease(mc2); free(mCheck); CGImageRelease(mOut); CGImageRelease(mSrc); CGContextRelease(mctx); free(monoBuf);

            // (b) Colorful blue shield rim (0,120,255) with pure white interior (255,255,255) on light grey (225,225,225)
            uint8_t *colBuf = calloc(W * H, 4);
            for (size_t y = 0; y < H; y++) {
                for (size_t x = 0; x < W; x++) {
                    uint8_t *p = &colBuf[(y * W + x) * 4];
                    BOOL outer = (x >= 10 && x <= 29 && y >= 10 && y <= 29);
                    BOOL inner = (x >= 15 && x <= 24 && y >= 15 && y <= 24);
                    if (inner) { p[0] = 255; p[1] = 255; p[2] = 255; }
                    else if (outer) { p[0] = 0; p[1] = 120; p[2] = 255; }
                    else { p[0] = 225; p[1] = 225; p[2] = 225; }
                    p[3] = 255;
                }
            }
            CGContextRef cctx = CGBitmapContextCreate(colBuf, W, H, 8, W * 4, cs, (CGBitmapInfo)kCGImageAlphaPremultipliedLast | kCGBitmapByteOrder32Big);
            CGImageRef cSrc = CGBitmapContextCreateImage(cctx);
            CGImageRef cOut = MBStripMenuBarBackground(cSrc,NO);
            uint8_t *cCheck = calloc(W * H, 4);
            CGContextRef cc2 = CGBitmapContextCreate(cCheck, W, H, 8, W * 4, cs, (CGBitmapInfo)kCGImageAlphaPremultipliedLast | kCGBitmapByteOrder32Big);
            CGContextDrawImage(cc2, CGRectMake(0, 0, W, H), cOut);
            if (cCheck[(0 * W + 0) * 4 + 3] != 0 || cCheck[(12 * W + 20) * 4 + 3] < 200 || cCheck[(20 * W + 20) * 4 + 3] != 255) {
                fprintf(stderr, "colorful bg strip failed: cornerA=%u rimA=%u innerWhiteA=%u\n",
                    cCheck[3], cCheck[(12 * W + 20) * 4 + 3], cCheck[(20 * W + 20) * 4 + 3]); return 25;
            }
            CGContextRelease(cc2); free(cCheck); CGImageRelease(cOut); CGImageRelease(cSrc); CGContextRelease(cctx); free(colBuf);
            // A fixed activity badge exposes just the colored glyph and a slice
            // of its full-width, dark system highlight.
            CGContextRef badge=CGBitmapContextCreate(NULL,W,H,8,W*4,cs,(CGBitmapInfo)kCGImageAlphaPremultipliedLast);
            CGContextSetRGBFillColor(badge,0.78,0.84,0.92,1);
            CGContextFillRect(badge,CGRectMake(0,0,W,H));
            CGContextSetRGBFillColor(badge,0.25,0.25,0.25,1);
            CGContextFillRect(badge,CGRectMake(0,5,W,30));
            CGContextSetRGBFillColor(badge,0.35,0.45,1,1);
            CGContextFillRect(badge,CGRectMake(3,12,34,16));
            CGContextSetRGBFillColor(badge,0.25,0.25,0.25,1);
            CGContextFillRect(badge,CGRectMake(6,15,28,10));
            CGImageRef source=CGBitmapContextCreateImage(badge);
            CGImageRef glyph=MBStripMenuBarBackground(source,YES);
            NSBitmapImageRep *pixels=[[NSBitmapImageRep alloc] initWithCGImage:glyph];
            if([pixels colorAtX:0 y:0].alphaComponent>0 || [pixels colorAtX:1 y:10].alphaComponent>0 ||
               [pixels colorAtX:20 y:20].alphaComponent>0 ||
               [pixels colorAtX:4 y:20].blueComponent<0.9 || [pixels colorAtX:4 y:20].alphaComponent<0.9){
                fprintf(stderr,"activity glyph lost its color or retained the opaque gray highlight\n");return 119;
            }
            CGImageRef appIcon=MBStripMenuBarBackground(source,NO);
            NSBitmapImageRep *appPixels=[[NSBitmapImageRep alloc] initWithCGImage:appIcon];
            if([appPixels colorAtX:20 y:20].alphaComponent<0.9){
                fprintf(stderr,"activity cleanup affected ordinary app artwork\n");return 120;
            }
            CGImageRelease(appIcon);
            CGImageRelease(glyph);CGImageRelease(source);CGContextRelease(badge);
            CGColorSpaceRelease(cs);
        }

        // 12. Capture the entire bar, but keep fallback artwork independent of the bar height.
        {
            CGRect bar33 = CGRectMake(0, 0, 1728, 33);
            CGRect tight = MBAgentCaptureRect(CGRectMake(1680, 8, 24, 17), bar33);
            CGRect standard = MBAgentCaptureRect(CGRectMake(1120, 5, 26, 22), bar33);
            CGRect clamped = MBAgentCaptureRect(CGRectMake(1710, 6, 40, 20), bar33);
            if (!CGRectEqualToRect(tight, CGRectMake(1680, 0, 24, 33))
                || !CGRectEqualToRect(standard, CGRectMake(1120, 0, 26, 33))
                || !CGRectEqualToRect(clamped, CGRectMake(1710, 0, 18, 33))) {
                fprintf(stderr, "MBAgentCaptureRect normalization failed: tight=%s std=%s clamped=%s\n",
                    NSStringFromRect(tight).UTF8String, NSStringFromRect(standard).UTF8String, NSStringFromRect(clamped).UTF8String);
                return 26;
            }

            for(NSNumber *dark in @[@NO,@YES]){
                NSImage *icon=MBFallbackIconForEntry(nil,6,@"Wi-Fi",dark.boolValue);
                NSImageRep *rep=icon.representations.firstObject;
                if(icon.isTemplate || !NSEqualSizes(icon.size,NSMakeSize(24,24)) || rep.pixelsWide!=48 || rep.pixelsHigh!=48) {
                    fprintf(stderr,"expected a 24pt Retina fallback icon\n");return 27;
                }
            }

            // The fixture binary lives in the Go test's temporary directory.
            NSURL *dir=[NSURL fileURLWithPath:NSProcessInfo.processInfo.arguments.firstObject.stringByDeletingLastPathComponent];
            NSURL *bundle=[dir URLByAppendingPathComponent:@"IconFixture.app"];
            NSURL *contents=[bundle URLByAppendingPathComponent:@"Contents"];
            NSURL *resources=[contents URLByAppendingPathComponent:@"Resources"];
            NSDictionary *info=@{@"CFBundleIdentifier":@"test.iconfixture",@"CFBundleIconFile":@"Original.png"};
            NSBitmapImageRep *original=(id)MBFallbackIconForEntry(nil,6,@"Wi-Fi",NO).representations.firstObject;
            NSData *art=[original representationUsingType:NSBitmapImageFileTypePNG properties:@{}];
            if(![NSFileManager.defaultManager createDirectoryAtURL:resources withIntermediateDirectories:YES attributes:nil error:NULL]
                || ![info writeToURL:[contents URLByAppendingPathComponent:@"Info.plist"] atomically:YES]
                || ![art writeToURL:[resources URLByAppendingPathComponent:@"Original.png"] atomically:YES])return 27;
            MockRunningApp27 *app=makeApp(@"test.iconfixture",@"Fixture",999);
            app.icon=MBControlImage();
            if(MBApplicationIcon((id)app)!=app.icon)return 27;
            app.bundleURL=bundle;
            NSImage *loaded=MBApplicationIcon((id)app);
            if(loaded==app.icon || loaded.representations.firstObject.pixelsWide!=48){
                fprintf(stderr,"workspace artwork replaced the original icon\n");return 27;
            }

            NSImage *ctrl = MBControlImage();
            if (!ctrl || !ctrl.isTemplate || fabs(ctrl.size.width - 20.0) > 0.5 || fabs(ctrl.size.height - 18.0) > 0.5) {
                fprintf(stderr, "MBControlImage must be the 20x18 filled template arrow: size=%s tpl=%d\n",
                    NSStringFromSize(ctrl.size).UTF8String, ctrl.isTemplate);
                return 28;
            }
        }

        // Clean up test keys from UserDefaults
        [NSUserDefaults.standardUserDefaults removeObjectForKey:@"RockshinOps.MenuBar.Sections27"];
        [NSUserDefaults.standardUserDefaults removeObjectForKey:@"RockshinOps.MenuBar.Order27"];
    }
    return 0;
}

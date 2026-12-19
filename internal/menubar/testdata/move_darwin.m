#import <Cocoa/Cocoa.h>
#import <ApplicationServices/ApplicationServices.h>

// The drag frame can change before the registered window list catches up.
static int deliveries, staleReads, timerFires, barScans;
static CGFloat position=-300;
static NSDictionary *window(int wid, CGFloat x) {
    return @{(__bridge NSString *)kCGWindowNumber:@(wid),
             (__bridge NSString *)kCGWindowOwnerPID:@(getpid()),
             (__bridge NSString *)kCGWindowLayer:@(NSStatusWindowLevel),
             (__bridge NSString *)kCGWindowBounds:CFBridgingRelease(CGRectCreateDictionaryRepresentation(CGRectMake(x,0,24,24)))};
}
BOOL MBDeliverMenuBarEvent(CGEventRef event,pid_t pid) {
    deliveries++;
    position=deliveries%2 ? -500 : deliveries==2 ? 160 : -300;
    if(deliveries==2)staleReads=1;
    if(deliveries==4)staleReads=2;
    return YES;
}
@interface NSEvent (MoveFixture)
@property(class,readonly) NSUInteger fixtureButtons;
@end
@implementation NSEvent (MoveFixture)
+ (NSUInteger)fixtureButtons {return 0;}
@end
@interface FixtureScreen : NSObject
@end
@implementation FixtureScreen
- (NSRect)frame {return NSMakeRect(0,0,1440,900);}
@end
@interface NSScreen (MoveFixture)
+ (NSArray<NSScreen *> *)fixtureScreens;
@end
@implementation NSScreen (MoveFixture)
+ (NSArray<NSScreen *> *)fixtureScreens {return @[(id)[FixtureScreen new]];}
@end
@interface NSRunningApplication (MoveFixture)
+ (NSArray *)fixtureApps:(NSString *)bundle;
@end
@implementation NSRunningApplication (MoveFixture)
+ (NSArray *)fixtureApps:(NSString *)bundle {return @[];}
@end
#define runningApplicationsWithBundleIdentifier fixtureApps
#define pressedMouseButtons fixtureButtons
#define AXIsProcessTrusted() YES
#define CGPreflightScreenCaptureAccess() NO
#define CGWindowListCopyWindowInfo(a,b) ((__bridge_retained CFArrayRef)@[])
#define CGWindowListCreateDescriptionFromArray(ids) ((__bridge_retained CFArrayRef)@[window(1,position)])
#define CGEventSourceCreate(s) ((CGEventSourceRef)CFRetain(kCFBooleanTrue))
#define CGEventCreate(s) ((CGEventRef)CFRetain(kCFBooleanTrue))
#define CGEventCreateMouseEvent(s,t,p,b) CGEventCreate(s)
#define CGEventGetLocation(e) CGPointZero
#define CGEventSourceSetLocalEventsSuppressionInterval(s,t) ((void)0)
#define CGEventSourceSetLocalEventsFilterDuringSuppressionState(s,f,t) ((void)0)
#define CGEventSetFlags(e,f) ((void)0)
#define CGEventSetIntegerValueField(e,f,v) ((void)0)
#define CGEventPost(a,b) abort()
#define CGEventPostToPid(a,b) abort()
#define CGWarpMouseCursorPosition(p) ((void)0)
#define screens fixtureScreens
#import "../native_darwin.m"
void rockshin_menubar_action(char *s) {abort();}
void rockshin_menubar_image(unsigned int wid,int pid,const char *s) {abort();}

@interface Divider : NSObject
@end
@implementation Divider
- (id)button {return self;}
- (id)window {return self;}
- (NSInteger)windowNumber {return 3;}
- (NSScreen *)screen {return NSScreen.screens.firstObject;}
@end

@interface Toggle : Divider
@end
@implementation Toggle
- (NSInteger)windowNumber {return 1;}
@end

@interface MoveFixture : MBManager
@end
@implementation MoveFixture
- (void)collapse {}
- (void)checkTemporaryItem:(NSTimer *)timer {timerFires++;}
- (BOOL)inMenuBar:(NSPoint)p {barScans++;return NO;}
- (NSArray *)registeredWindows {
    if(staleReads>0) {
        staleReads--;
        if(deliveries==2 || staleReads==1)return @[window(2,-100),window(3,100)];
        return @[window(1,-80),window(2,-100),window(3,100)];
    }
    return @[window(1,position),window(2,-100),window(3,100)];
}
@end

static NSString *onWorker(NSString *(^action)(void)) {
    __block BOOL done=NO;
    __block NSString *error;
    dispatch_async(dispatch_get_global_queue(QOS_CLASS_USER_INITIATED,0),^{
        error=action();
        dispatch_async(dispatch_get_main_queue(),^{done=YES;});
    });
    CFAbsoluteTime deadline=CFAbsoluteTimeGetCurrent()+3;
    while(!done && CFAbsoluteTimeGetCurrent()<deadline)CFRunLoopRunInMode(kCFRunLoopDefaultMode,0.1,true);
    if(!done)abort();
    return error;
}

int main(void) {@autoreleasepool{
    [NSApplication sharedApplication];
    [NSApp setActivationPolicy:NSApplicationActivationPolicyProhibited];
    manager=[MoveFixture new];
    manager.control=(id)[Toggle new];
    manager.always=manager.divider=(id)[Divider new];
    for(NSString *section in @[@"hidden",@"alwaysHidden"]){
        NSDictionary *response=MBMove(@{@"id":@1,@"pid":@(getpid()),@"section":section,@"before":@0});
        if(![response[@"error"] isEqual:@"展开按钮只能在可见区内移动。"] || deliveries){
            fprintf(stderr,"a hidden drop must not start a gesture on the expand control\n");return 1;
        }
    }
    manager.control=manager.divider;
    manager.always=nil;
    manager.settings=@{@"temporaryRevealSeconds":@15,@"revealCheckInterval":@0.005,@"showOnHover":@NO};
    NSString *(^reveal)(void)=^NSString *{return [manager showItem:@1 pid:@(getpid()) click:NO];};
    NSString *error=onWorker(reveal);
    if(error || !manager.revealTimer.valid || ![manager.temporaryItem[@"before"] isEqual:@2]){
        NSLog(@"FAIL: temporary reveal did not remember its neighbor: %@",error);return 1;
    }
    CFRunLoopRunInMode((__bridge CFStringRef)NSEventTrackingRunLoopMode,0.045,false);
    int duringTracking=timerFires;
    CFRunLoopRunInMode(kCFRunLoopDefaultMode,0.025,false);
    NSEvent *move=[NSEvent mouseEventWithType:NSEventTypeMouseMoved location:NSZeroPoint modifierFlags:0 timestamp:0 windowNumber:0 context:nil eventNumber:0 clickCount:0 pressure:0];
    for(int i=0;i<100;i++)[manager event:move];

    error=onWorker(^NSString *{return [manager restoreTemporaryItem];});
    printf("tracking timer fires=%d, default=%d, idle mouse scans=%d, drag events=%d, return=%s\n",
           duringTracking,timerFires-duringTracking,barScans,deliveries,error.UTF8String ?: "OK");
    if(duringTracking || !timerFires || barScans || deliveries!=4 || error || manager.temporaryItem || manager.revealTimer)return 1;

    // The next release stays in its original section. Report failure without
    // trying to drag an icon back to the position it never left.
    error=onWorker(reveal);
    if(![error isEqual:@"macOS 未将图标移入目标分区，请在菜单栏中按住 Command 拖动。"] || deliveries!=6 || manager.temporaryItem){
        NSLog(@"FAIL: rejected reveal returned %@ after %d events",error,deliveries);return 1;
    }
    return 0;
}}

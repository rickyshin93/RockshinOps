#import <Cocoa/Cocoa.h>
#import <ApplicationServices/ApplicationServices.h>

// Exercise the AX tree reader, before the manager's parsed-slot fixture.
static NSDictionary *fixtureAgent,*fixtureHit;
static NSDictionary *node(int pid, NSString *role, CGRect rect, NSDictionary *attributes) {
    NSMutableDictionary *value=attributes.mutableCopy;
    value[@"pid"]=@(pid);
    value[@"AXRole"]=role;
    if(!CGRectIsNull(rect)){
        value[@"AXPosition"]=CFBridgingRelease(AXValueCreate(kAXValueCGPointType,&rect.origin));
        value[@"AXSize"]=CFBridgingRelease(AXValueCreate(kAXValueCGSizeType,&rect.size));
    }
    return value;
}
static AXError attribute(AXUIElementRef el,CFStringRef name,CFTypeRef *out){
    id value=((__bridge NSDictionary *)el)[(__bridge NSString *)name];
    *out=CFBridgingRetain(value);
    return value?kAXErrorSuccess:kAXErrorAttributeUnsupported;
}
@interface NSRunningApplication (Fixture)
+ (NSArray *)fixtureApps:(NSString *)bundle;
@end
@implementation NSRunningApplication (Fixture)
+ (NSArray *)fixtureApps:(NSString *)bundle {return @[NSRunningApplication.currentApplication];}
@end
#define runningApplicationsWithBundleIdentifier fixtureApps
#define AXIsProcessTrusted() YES
#define AXUIElementCreateApplication(pid) ((__bridge_retained AXUIElementRef)fixtureAgent)
#define AXUIElementCreateSystemWide() ((__bridge_retained AXUIElementRef)fixtureAgent)
#define AXUIElementSetMessagingTimeout(el,seconds) ((void)0)
#define AXUIElementGetPid(el,out) (*(out)=[((__bridge NSDictionary *)(el))[@"pid"] intValue])
#define AXUIElementCopyAttributeValue attribute
#define AXUIElementCopyElementAtPosition(system,x,y,out) (*(out)=(__bridge_retained AXUIElementRef)fixtureHit,kAXErrorSuccess)
#define CGGetDisplaysWithPoint(p,n,display,count) (*(display)=(p).y>=900 ? 2 : 1,*(count)=1,kCGErrorSuccess)
#define CGDisplayBounds(display) CGRectMake(0,(display)==2 ? 900 : 0,1440,900)
#import "../native_darwin.m"
void rockshin_menubar_action(char *s) {}
void rockshin_menubar_image(unsigned int wid, int pid, const char *s) {}

static NSDictionary *appSlot(int pid, CGRect slot, CGRect extra) {
    NSDictionary *button=node(pid,@"AXMenuBarItem",extra,@{});
    NSDictionary *app=node(pid,@"AXApplication",CGRectNull,@{@"AXExtrasMenuBar":@{@"AXChildren":@[button]}});
    return node(getpid(),@"AXGroup",slot,@{@"AXChildren":@[app]});
}
int main(void){@autoreleasepool{
    fixtureAgent=@{};
    if(MBScanAgentSlots()!=nil){fprintf(stderr,"unreadable AX tree reported as empty\n");return 18;}
    fixtureAgent=@{@"AXExtrasMenuBar":@{@"AXChildren":@[]}};
    NSArray *empty=MBScanAgentSlots();
    if(!empty || empty.count)return 19;
    CGRect download=CGRectMake(1106,5.5,22,22),network=CGRectMake(1240,0,88,33);
    CGRect lower=CGRectOffset(download,0,900);
    fixtureAgent=@{@"AXWindows":@[@{@"AXChildren":@[appSlot(900001,CGRectMake(1098,900,38,33),lower),
        appSlot(900002,CGRectOffset(network,0,250),CGRectOffset(network,0,250))]}]};
    NSArray *lowerSlots=MBScanAgentSlots();
    if(lowerSlots.count!=1 || !CGRectEqualToRect(MBAgentRect(lowerSlots.firstObject),lower)){
        fprintf(stderr,"expected only the menu icon on the display below the primary\n");return 20;
    }
    NSArray *groups=@[appSlot(900001,CGRectMake(1098,0,38,33),download),
                      appSlot(900002,network,CGRectMake(1178,4.5,68,24))];
    fixtureAgent=@{@"AXWindows":@[@{@"AXChildren":groups}]};
    NSArray *slots=MBFilterAndTagAgentSlots(MBScanAgentSlots());
    if(slots.count!=2){fprintf(stderr,"two app-backed items expected, saw %lu\n",slots.count);return 1;}
    if(!CGRectEqualToRect(MBAgentRect(slots[0]),download) || !CGRectEqualToRect(MBAgentRect(slots[1]),network))return 2;
    for(NSDictionary *slot in slots){
        if(![slot[@"element"][@"AXRole"] isEqual:@"AXMenuBarItem"] || [slot[@"overflowed"] boolValue])return 3;
    }
    fixtureHit=node(900002,@"AXMenuBar",CGRectMake(0,0,1728,33),@{});
    CGPoint point=CGPointMake(1284,16.5);
    if(!MBAgentHitMatches(point,900002,network))return 4;
    if(MBAgentHitMatches(point,900001,network) || MBAgentHitMatches(point,900002,CGRectOffset(network,3,0)))return 5;
    // The old frame can miss the center altogether. Require the same element in the fresh slot.
    fixtureHit=node(900002,@"AXMenuBarItem",CGRectMake(1178,4.5,68,24),@{});
    if(!MBAgentHitMatches(point,900002,network))return 15;
    if(MBAgentHitMatches(point,900002,CGRectOffset(network,3,0)))return 16;
    // When window enumeration is empty the agent's extras bar still wraps apps.
    fixtureAgent=@{@"AXExtrasMenuBar":@{@"AXChildren":groups}};
    NSArray *extras=MBScanAgentSlots();
    if(extras.count!=2 || ![extras[1][@"element"][@"AXRole"] isEqual:@"AXMenuBarItem"])return 6;
    fixtureHit=node(900001,@"AXMenuBarItem",download,@{});
    if(!CGRectEqualToRect(MBAgentRect(extras[0]),download) || !CGRectEqualToRect(MBAgentRect(extras[1]),network)
       || !MBAgentHitMatches(CGPointMake(1117,16.5),900001,MBAgentRect(extras[0]))){
        fprintf(stderr,"fallback must preserve actual button geometry for drag validation\n");return 8;
    }
    if(MBAgentPointIsBlank(point,extras) || MBAgentPointIsBlank(CGPointMake(1101,1),extras)
       || MBAgentPointIsBlank(point,nil) || !MBAgentPointIsBlank(CGPointMake(1150,16),extras)){
        fprintf(stderr,"only verified gaps may open the secondary menu\n");return 9;
    }
    fixtureHit=node(900001,@"AXWindow",download,@{});
    if(MBAgentHitMatches(CGPointMake(1117,16.5),900001,download))return 10;
    NSDictionary *other=node(900003,@"AXMenuBarItem",network,@{});
    NSDictionary *wrong=node(900002,@"AXApplication",CGRectNull,@{@"AXExtrasMenuBar":@{@"AXChildren":@[other]}});
    fixtureAgent=@{@"AXWindows":@[@{@"AXChildren":@[node(getpid(),@"AXGroup",network,@{@"AXChildren":@[wrong]})]}]};
    if(MBScanAgentSlots().count)return 7;
    // Inserting a system indicator shifts the bar left. A wide status button's
    // previous frame can still contain the new center and overlap the next disk.
    CGRect current=CGRectMake(1135,0,88,33),stale=CGRectMake(1178,4.5,68,24);
    fixtureAgent=@{@"AXWindows":@[@{@"AXChildren":@[appSlot(900002,current,stale)]}]};
    NSDictionary *shifted=MBScanAgentSlots().firstObject;
    CGRect crop=MBAgentCaptureRect(MBAgentRect(shifted),CGRectMake(0,0,1728,33));
    if(!CGRectEqualToRect(crop,current)){
        fprintf(stderr,"network preview crosses disk boundary by %.1f points\n",CGRectGetMaxX(crop)-CGRectGetMaxX(current));return 11;
    }
    fixtureHit=node(900002,@"AXMenuBarItem",stale,@{});
    if(!MBAgentHitMatches(CGPointMake(1179,16.5),900002,current))return 12;
    fixtureHit=node(900002,@"AXMenuBarItem",stale,@{@"AXTitle":@"another button"});
    if(MBAgentHitMatches(CGPointMake(1179,16.5),900002,current))return 13;
    for(NSString *role in @[@"AXButton",@"AXMenuBarItem"]){
        NSDictionary *direct=node(900002,role,stale,@{});
        fixtureAgent=@{@"AXWindows":@[@{@"AXChildren":@[node(getpid(),@"AXGroup",current,@{@"AXChildren":@[direct]})]}]};
        if(!CGRectEqualToRect(MBAgentRect(MBScanAgentSlots().firstObject),current))return 14;
    }
    // Each button rounds one point past its slot. Only the slot to the left
    // of the chevron is off the usable bar.
    NSDictionary *chevron=node(getpid(),@"AXButton",CGRectMake(1073,5.5,26,22),
                                @{@"AXIdentifier":@"menu-bar-overflow-indicator"});
    NSArray *edge=@[node(getpid(),@"AXGroup",CGRectMake(1074,0,24,33),@{@"AXChildren":@[chevron]}),
                    appSlot(900001,CGRectMake(1098,0,38,33),CGRectMake(1097,4.5,40,24)),
                    appSlot(900002,CGRectMake(1036,0,38,33),CGRectMake(1037,4.5,36,24))];
    fixtureAgent=@{@"AXWindows":@[@{@"AXChildren":edge}]};
    NSArray *tagged=MBFilterAndTagAgentSlots(MBScanAgentSlots());
    if(tagged.count!=2 || [tagged[0][@"overflowed"] boolValue] || ![tagged[1][@"overflowed"] boolValue]){
        fprintf(stderr,"rounded chevron must not cover the next distinct slot\n");return 17;
    }
    return 0;
}}

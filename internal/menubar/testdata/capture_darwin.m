#import <Cocoa/Cocoa.h>
#import <ApplicationServices/ApplicationServices.h>
#import <dlfcn.h>
#import <stdatomic.h>

static atomic_int batches, captures;
static int notifications;
static CGImageRef fixtureImage;
static BOOL fixturePermission=YES, fixtureAPI=YES;
static BOOL lateSlow;
static CGImageRef fixtureCapture(CGRect bounds,CFArrayRef windows,CGWindowImageOption options) {
    atomic_fetch_add(&captures,1);
    CGWindowID wid=(CGWindowID)(uintptr_t)CFArrayGetValueAtIndex(windows,0);
    double delay=wid==2?(lateSlow?0.8:0.30):0.02;
    [NSThread sleepForTimeInterval:delay];
    return wid==3?NULL:CGImageRetain(fixtureImage);
}
static void *fixtureSymbol(void *handle,const char *name) {
    atomic_fetch_add(&batches,1);
    return fixtureAPI?(void *)fixtureCapture:NULL;
}
#define dlsym fixtureSymbol
#define CGPreflightScreenCaptureAccess() fixturePermission
#ifndef MENU_NATIVE_SOURCE
#define MENU_NATIVE_SOURCE "../native_darwin.m"
#endif
#import MENU_NATIVE_SOURCE
void rockshin_menubar_action(char *action) {}
void rockshin_menubar_image(unsigned int wid, int pid, const char *image) { notifications++; }

@interface VisiblePanel : MBPanel
@property int presentations;
@end
@implementation VisiblePanel
- (BOOL)isVisible { return YES; }
- (void)makeKeyAndOrderFront:(id)sender { self.presentations++; }
- (void)orderOut:(id)sender {}
@end

@interface TestControl : NSObject
@end
@implementation TestControl
- (id)button { return nil; }
@end

@interface CaptureSubject : MBManager
@property CGFloat position;
@property NSArray *renderedItems;
@property int reads;
@property BOOL failRead;
@end
@implementation CaptureSubject
- (void)updateLengths {}
- (void)refreshAppearance {}
- (void)renderPanel { self.renderedItems=self.panelItems; }
- (NSArray *)items {
    self.reads++;
    self.itemListUnavailable=self.failRead;
    if(self.failRead)return @[];
    NSMutableArray *items=[NSMutableArray new];
    for(int wid=1;wid<=4;wid++)[items addObject:@{@"id":@(wid),@"pid":@42,@"owner":@"App",@"name":[@(wid+(int)self.position) stringValue],@"x":@(self.position+(wid==4?-9000:wid*24)),@"width":@24,@"section":wid==4?@"alwaysHidden":(wid==1?@"hidden":@"visible"),@"image":self.imageURLs[@[@(wid),@42]] ?: @""}];
    return items;
}
@end
static void spin(NSTimeInterval seconds) {
    NSDate *end=[NSDate dateWithTimeIntervalSinceNow:seconds];
    while(end.timeIntervalSinceNow>0)[NSRunLoop.currentRunLoop runMode:NSDefaultRunLoopMode beforeDate:[NSDate dateWithTimeIntervalSinceNow:0.001]];
}
static void waitForCapture(MBManager *subject) {
    CFAbsoluteTime start=CFAbsoluteTimeGetCurrent();
    while(subject.capturing && CFAbsoluteTimeGetCurrent()-start<2)spin(.001);
}
static int failures;
#define CHECK(condition,message) if(!(condition)){fprintf(stderr,"FAIL: %s\n",message);failures++;}
int main(void) { @autoreleasepool {
    [NSApplication sharedApplication];
    NSBitmapImageRep *rep=[[NSBitmapImageRep alloc] initWithBitmapDataPlanes:NULL pixelsWide:48 pixelsHigh:48 bitsPerSample:8 samplesPerPixel:4 hasAlpha:YES isPlanar:NO colorSpaceName:NSDeviceRGBColorSpace bytesPerRow:0 bitsPerPixel:0];
    // A 12pt glyph inside a 24pt Retina status window.
    memset(rep.bitmapData,0,rep.bytesPerRow*rep.pixelsHigh);
    for(int y=12;y<36;y++)memset(rep.bitmapData+y*rep.bytesPerRow+12*4,255,24*4);
    fixtureImage=rep.CGImage;
    CaptureSubject *subject=[CaptureSubject new];
    // Only the fixture should invalidate the simulated windows during polling.
    [NSNotificationCenter.defaultCenter removeObserver:subject];
    [NSWorkspace.sharedWorkspace.notificationCenter removeObserver:subject];
    [NSDistributedNotificationCenter.defaultCenter removeObserver:subject];
    subject.settings=@{@"captureTimeoutSeconds":@0.5};
    MBItemButton *first=[MBItemButton new],*slow=[MBItemButton new];first.tag=1;slow.tag=2;first.itemPID=slow.itemPID=42;subject.panelButtons=@[first,slow];
    CFAbsoluteTime start=CFAbsoluteTimeGetCurrent();
    [subject captureImages:YES];
    while(!first.image && CFAbsoluteTimeGetCurrent()-start<1)spin(0.001);
    double firstMS=(CFAbsoluteTimeGetCurrent()-start)*1000;
    printf("first_icon_ms=%.1f slow_still_pending=%d\n",firstMS,subject.capturing);
    CHECK(subject.capturing,"fast icon must display while slow capture is pending");
    waitForCapture(subject);
    CHECK(first.image && slow.image,"both successful captures must appear");
    CHECK(NSEqualSizes(first.image.size,NSMakeSize(24,24)) && first.image.representations.firstObject.pixelsHigh==24,
          "overflow must show the glyph at 24pt without the surrounding menu bar padding");
    CHECK(([subject.imageURLs[@[@4,@42]] length]>0),"cold offscreen always-hidden icon must be captured without expanding");
    CHECK([subject.lastError isEqual:@"无法捕获菜单栏图标：3"],"capture errors must remain visible");
    int before=batches;
    for(int i=0;i<3;i++){[subject state];spin(.35);}
    printf("unchanged_missing_batches=%d\n",batches-before);
    CHECK(batches==before,"failed and absent windows must not be retried on unchanged polls");
    subject.position+=10;[subject state];waitForCapture(subject);
    CHECK(batches==before+1,"changed window geometry must retry missing captures");
    before=batches;
    [subject screenChanged:nil];[subject state];waitForCapture(subject);
    CHECK(batches==before+1,"a screen change must retry missing captures even at the same position");
    before=captures;[subject captureImages:NO];waitForCapture(subject);
    CHECK(captures==before+4,"explicit refresh must recapture cached images and retry failures");
    CHECK(notifications>=4,"successful images must be pushed before the next web poll");
    lateSlow=YES;[subject captureImages:NO];spin(.6);
    CHECK(!subject.capturing,"a stalled screenshot must not hold the capture lock");
    CHECK([subject.lastError isEqual:@"部分菜单栏图标捕获超时，可点击刷新重试。"],"timeout must be reported explicitly");
    NSImage *priorImage=slow.image;
    slow.itemPID=73;
    int delivered=notifications;spin(.25);
    CHECK(notifications==delivered,"a late callback from an expired batch must not overwrite newer images");
    lateSlow=NO;before=captures;[subject captureImages:NO];
    waitForCapture(subject);
    fprintf(stderr,"retry_captures=%d still_capturing=%d\n",captures-before,subject.capturing);
    CHECK(captures==before+4 && !subject.capturing,"refresh must work after a stalled screenshot");
    CHECK(slow.image==priorImage,"a late image for another owner must not replace the current button image");
    before=batches;fixturePermission=NO;[subject captureImages:NO];spin(.05);
    CHECK(batches==before,"denied capture permission must not start discovery");
    fixturePermission=YES;[subject state];waitForCapture(subject);
    CHECK(batches==before+1,"restored capture permission must retry missing images");
    before=captures;[subject captureImages:NO];[subject captureImages:NO];[subject captureImages:NO];waitForCapture(subject);
    CHECK(captures==before+8 && !subject.capturing,"refresh clicks during capture must coalesce into one follow-up batch");
    subject.panel=[VisiblePanel new];
    subject.panelItems=@[@{@"id":@99,@"pid":@7}];
    NSMenuItem *refresh=[NSMenuItem new]; refresh.representedObject=@"refresh";
    [subject contextAction:refresh];
    CHECK([subject.renderedItems isEqual:[subject items]],"refresh must replace exited panel buttons with the current items");
    waitForCapture(subject);
    fixtureAPI=NO;[subject captureImages:NO];
    CHECK(!subject.capturing && [subject.lastError isEqual:@"当前系统不支持菜单栏窗口捕获。"],"missing runtime API must fail explicitly");
    fixtureAPI=YES;
    subject.settings=@{@"usePanel":@YES,@"captureTimeoutSeconds":@1,@"rehideDelay":@10};
    subject.control=(id)[TestControl new];
    subject.panelItems=nil;
    subject.reads=0;
    [subject clicked:nil]; // Dismiss, then reopen before the animation finishes.
    [subject clicked:nil];
    CHECK(((VisiblePanel *)subject.panel).presentations==1,"second click must interrupt close");
    CHECK(subject.reads<=1,"showing the panel must not enumerate twice on the main thread");
    waitForCapture(subject);
    subject.failRead=YES;
    [subject refreshIcons];
    CHECK(subject.renderedItems.count==4,"one unavailable list must not erase the panel");
    subject.failRead=NO;subject.position+=100;
    [subject state];
    CHECK([subject.renderedItems isEqual:[subject items]],"a healthy read must reconcile an open stale panel");
    [subject armRehide];
    NSTimer *prior=subject.rehideTimer;
    [subject apply:@{@"settings":@{@"enabled":@YES,@"rehideDelay":@0}}];
    CHECK(!prior.valid,"setting delay to zero must cancel the previous timer");
    return failures?1:0;
} }

#import "shot.h"

static NSPanel *toast;

void RSNotice(NSString *text) {
    if (!text.length)
        return;
    [toast orderOut:nil];
    NSTextField *label = [NSTextField wrappingLabelWithString:text];
    label.textColor = NSColor.whiteColor;
    label.font = [NSFont systemFontOfSize:14 weight:NSFontWeightMedium];
    label.alignment = NSTextAlignmentCenter;
    NSRect screen = (NSScreen.mainScreen ?: NSScreen.screens.firstObject).visibleFrame;
    if (NSWidth(screen) <= 64)
        return;
    CGFloat w = MIN(NSWidth(screen) - 32, MIN(520, label.fittingSize.width + 40));
    CGFloat h = [label.cell cellSizeForBounds:NSMakeRect(0, 0, w - 32, CGFLOAT_MAX)].height + 22;
    NSPanel *panel =
        [[NSPanel alloc] initWithContentRect:NSMakeRect(NSMidX(screen) - w / 2, NSMaxY(screen) - h - 40, w, h)
                                   styleMask:NSWindowStyleMaskBorderless | NSWindowStyleMaskNonactivatingPanel
                                     backing:NSBackingStoreBuffered
                                       defer:NO];
    panel.opaque = NO;
    panel.backgroundColor = NSColor.clearColor;
    panel.ignoresMouseEvents = YES;
    panel.hidesOnDeactivate = NO;
    panel.level = NSStatusWindowLevel + 3;
    panel.collectionBehavior =
        NSWindowCollectionBehaviorCanJoinAllSpaces | NSWindowCollectionBehaviorFullScreenAuxiliary;
    panel.contentView.wantsLayer = YES;
    panel.contentView.layer.backgroundColor = [NSColor colorWithWhite:0.09 alpha:0.96].CGColor;
    panel.contentView.layer.cornerRadius = 12;
    label.frame = NSMakeRect(16, 11, w - 32, h - 22);
    [panel.contentView addSubview:label];
    toast = panel;
    [panel orderFrontRegardless];
    dispatch_after(dispatch_time(DISPATCH_TIME_NOW, 2500 * NSEC_PER_MSEC), dispatch_get_main_queue(), ^{
        if (toast == panel) {
            [panel orderOut:nil];
            toast = nil;
        }
    });
}

void shotNotice(const char *text) { RSNotice(@(text)); }

NSButton *RSButton(NSString *symbol, NSString *label, id target, SEL action) {
    NSImage *icon = [NSImage imageWithSystemSymbolName:symbol accessibilityDescription:label];
    NSButton *button = [NSButton buttonWithImage:icon target:target action:action];
    button.bordered = NO;
    button.toolTip = label;
    button.accessibilityLabel = label;
    button.contentTintColor = NSColor.whiteColor;
    button.frame = NSMakeRect(0, 0, 28, 28);
    return button;
}

void RSExport(uint64_t owner, RSBitmap *image, BOOL save, NSDictionary *labels, BOOL (^live)(void),
              void (^done)(NSString *error)) {
    __block RSBitmap *source = image;
    dispatch_async(dispatch_get_global_queue(QOS_CLASS_USER_INITIATED, 0), ^{
        @autoreleasepool {
            NSString *error = nil;
            NSData *png = nil;
            if (save) {
                char *msg = goShotSave(owner, (void *)source.image);
                if (msg) {
                    error = @(msg);
                    free(msg);
                }
            } else {
                png = RSPNG(source);
            }
            source = nil;
            dispatch_async(dispatch_get_main_queue(), ^{
                if (!live()) {
                    done(nil);
                    return;
                }
                if (!save && !RSWrite(NSPasteboard.generalPasteboard, png, nil)) {
                    done(labels[@"无法写入剪贴板"]);
                } else {
                    if (save && !error)
                        RSNotice(labels[@"截图已保存"]);
                    done(error);
                }
            });
        }
    });
}

@interface RSPinClose : NSButton
@property(nonatomic) BOOL hovered;
@end
@implementation RSPinClose
- (BOOL)acceptsFirstMouse:(NSEvent *)event {
    return YES;
}
- (void)drawRect:(NSRect)dirtyRect {
    BOOL hot = _hovered || self.highlighted;
    [RSColor(hot ? 0xe22e28 : 0xdfe0e3) setFill];
    [[NSBezierPath bezierPathWithOvalInRect:self.bounds] fill];
    CGFloat s = NSWidth(self.bounds) / 24;
    NSBezierPath *cross = [NSBezierPath bezierPath];
    cross.lineWidth = 1.4 * s;
    cross.lineCapStyle = NSLineCapStyleRound;
    [cross moveToPoint:NSMakePoint(8.25 * s, 8.25 * s)];
    [cross lineToPoint:NSMakePoint(15.75 * s, 15.75 * s)];
    [cross moveToPoint:NSMakePoint(8.25 * s, 15.75 * s)];
    [cross lineToPoint:NSMakePoint(15.75 * s, 8.25 * s)];
    [(hot ? NSColor.whiteColor : RSColor(0x2b2f37)) setStroke];
    [cross stroke];
}
@end

@interface RSPinImage : NSView
@property(nonatomic, weak) RSBitmap *bitmap;
@property(nonatomic, strong) RSPinClose *closeButton;
@end
@implementation RSPinImage
- (void)layout {
    [super layout];
    CGFloat edge = MIN(NSWidth(self.bounds), NSHeight(self.bounds));
    CGFloat side = MIN(24, ceil(edge * 0.65)), inset = MIN(13, floor((edge - side) / 2));
    _closeButton.frame = NSMakeRect(NSWidth(self.bounds) - side - inset, NSHeight(self.bounds) - side - inset, side, side);
}
- (void)drawRect:(NSRect)dirtyRect {
    NSBezierPath *outline = [NSBezierPath bezierPathWithRoundedRect:self.bounds xRadius:12 yRadius:12];
    [outline addClip];
    CGContextDrawImage(NSGraphicsContext.currentContext.CGContext, self.bounds, _bitmap.image);
    [[NSColor colorWithWhite:0 alpha:0.28] setStroke];
    outline.lineWidth = 2;
    [outline stroke];
}
- (void)mouseEntered:(NSEvent *)event {
    _closeButton.hidden = NO;
    [self mouseMoved:event];
}
- (void)mouseMoved:(NSEvent *)event {
    NSPoint point = [self convertPoint:event.locationInWindow fromView:nil];
    BOOL hovered = NSPointInRect(point, _closeButton.frame);
    if (_closeButton.hovered != hovered) {
        _closeButton.hovered = hovered;
        _closeButton.needsDisplay = YES;
    }
}
- (void)mouseExited:(NSEvent *)event {
    _closeButton.hidden = YES;
}
- (BOOL)acceptsFirstMouse:(NSEvent *)event {
    return YES;
}
- (void)mouseDown:(NSEvent *)event {
    [self.window performWindowDragWithEvent:event];
}
@end

@interface RSPinPanel : NSPanel
@property(nonatomic) uint64_t owner;
@property(nonatomic) BOOL busy, closedPin;
@property(nonatomic, strong) RSBitmap *bitmap;
@property(nonatomic, copy) NSDictionary *labels;
- (void)clamp;
@end

static NSMutableSet<RSPinPanel *> *pins;

@implementation RSPinPanel
- (void)clamp {
    NSScreen *screen = self.screen ?: NSScreen.mainScreen ?: NSScreen.screens.firstObject;
    if (!screen)
        return;
    NSRect visible = screen.visibleFrame, f = self.frame;
    CGFloat scale = MIN(1, MIN(NSWidth(visible) / NSWidth(f), NSHeight(visible) / NSHeight(f)));
    f.size = NSMakeSize(NSWidth(f) * scale, NSHeight(f) * scale);
    f.origin.x = MAX(NSMinX(visible), MIN(f.origin.x, NSMaxX(visible) - NSWidth(f)));
    f.origin.y = MAX(NSMinY(visible), MIN(f.origin.y, NSMaxY(visible) - NSHeight(f)));
    [self setFrame:f display:YES];
}
- (void)screenChanged:(NSNotification *)note {
    [self clamp];
}
- (void)close {
    if (_closedPin)
        return;
    _closedPin = YES;
    [NSNotificationCenter.defaultCenter removeObserver:self];
    [pins removeObject:self];
    self.contentView = nil;
    self.bitmap = nil;
    goShotClose(_owner, !_busy);
    [super close];
}
- (void)action:(id<NSValidatedUserInterfaceItem>)sender {
    if (sender.tag == RSCancel) {
        [self close];
        return;
    }
    if (_busy || _closedPin || !goShotCanStart(_owner))
        return;
    _busy = YES;
    RSExport(
        _owner, _bitmap, sender.tag == RSSave, _labels,
        ^BOOL {
            return !self.closedPin;
        },
        ^(NSString *error) {
            self.busy = NO;
            if (self.closedPin)
                goShotClose(self.owner, true);
            else if (error)
                RSNotice(error);
        });
}
@end

static NSString *pinTitle(NSDictionary *labels, NSInteger tag) {
    return labels[tag == RSCopy ? @"复制" : tag == RSSave ? @"保存" : @"关闭"];
}

void shotLocalizePins(const char *json) {
    NSDictionary *labels = [NSJSONSerialization JSONObjectWithData:[NSData dataWithBytes:json length:strlen(json)]
                                                           options:0
                                                             error:nil];
    for (RSPinPanel *pin in pins) {
        pin.labels = labels;
        NSButton *close = [pin.contentView viewWithTag:RSCancel];
        close.toolTip = close.accessibilityLabel = labels[@"关闭"];
        for (NSMenuItem *item in pin.contentView.menu.itemArray)
            item.title = pinTitle(labels, item.tag);
    }
}

RSPinPanel *RSCreatePin(uint64_t owner, RSBitmap *image, NSRect location, NSDictionary *labels) {
    RSPinPanel *pin =
        [[RSPinPanel alloc] initWithContentRect:location
                                      styleMask:NSWindowStyleMaskBorderless | NSWindowStyleMaskNonactivatingPanel
                                        backing:NSBackingStoreBuffered
                                          defer:NO];
    pin.owner = owner;
    pin.bitmap = image;
    pin.labels = labels;
    pin.releasedWhenClosed = NO;
    pin.hidesOnDeactivate = NO;
    pin.movableByWindowBackground = YES;
    pin.acceptsMouseMovedEvents = YES;
    pin.level = NSFloatingWindowLevel;
    pin.hasShadow = YES;
    pin.opaque = NO;
    pin.backgroundColor = NSColor.clearColor;
    pin.collectionBehavior = NSWindowCollectionBehaviorCanJoinAllSpaces | NSWindowCollectionBehaviorFullScreenAuxiliary;
    RSPinImage *view = [[RSPinImage alloc] initWithFrame:(NSRect){NSZeroPoint, location.size}];
    view.bitmap = image;
    pin.contentView = view;
    [view addTrackingArea:[[NSTrackingArea alloc] initWithRect:NSZeroRect
                                                      options:NSTrackingInVisibleRect | NSTrackingActiveAlways |
                                                              NSTrackingMouseEnteredAndExited | NSTrackingMouseMoved
                                                        owner:view userInfo:nil]];
    RSPinClose *close = [RSPinClose new];
    close.bordered = NO;
    close.title = @"";
    close.tag = RSCancel;
    close.target = pin;
    close.action = @selector(action:);
    close.toolTip = close.accessibilityLabel = labels[@"关闭"];
    close.hidden = YES;
    view.closeButton = close;
    [view addSubview:close];
    view.menu = [NSMenu new];
    NSInteger tags[] = {RSCopy, RSSave, RSCancel};
    for (NSUInteger i = 0; i < 3; i++) {
        NSMenuItem *item = [view.menu addItemWithTitle:pinTitle(labels, tags[i]) action:@selector(action:) keyEquivalent:@""];
        item.tag = tags[i];
        item.target = pin;
    }
    [pin clamp];
    [NSNotificationCenter.defaultCenter addObserver:pin
                                           selector:@selector(screenChanged:)
                                               name:NSApplicationDidChangeScreenParametersNotification
                                             object:nil];
    if (!pins)
        pins = [NSMutableSet set];
    [pins addObject:pin];
    return pin;
}

void RSShowPin(uint64_t owner, RSBitmap *image, NSRect location, NSDictionary *labels) {
    [RSCreatePin(owner, image, location, labels) orderFrontRegardless];
}

NSSet<NSNumber *> *RSExcludedWindows(void) {
    NSMutableSet *ids = [NSMutableSet set];
    for (RSPinPanel *pin in pins)
        [ids addObject:@(pin.windowNumber)];
    if (toast)
        [ids addObject:@(toast.windowNumber)];
    return ids;
}

void shotClosePins(void) {
    for (RSPinPanel *pin in pins.copy)
        [pin close];
    [toast orderOut:nil];
    toast = nil;
}

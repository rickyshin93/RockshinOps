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

@interface RSPinImage : NSImageView
@end
@implementation RSPinImage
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
    f.size.width = MIN(f.size.width, visible.size.width);
    f.size.height = MIN(f.size.height, visible.size.height);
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
- (void)action:(NSButton *)button {
    if (button.tag == RSCancel) {
        [self close];
        return;
    }
    if (_busy || _closedPin || !goShotCanStart(_owner))
        return;
    _busy = YES;
    RSExport(
        _owner, _bitmap, button.tag == RSSave, _labels,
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
        for (NSButton *button in pin.contentView.subviews) {
            if (![button isKindOfClass:NSButton.class])
                continue;
            NSString *title = pinTitle(labels, button.tag);
            button.toolTip = title;
            button.accessibilityLabel = title;
            button.image.accessibilityDescription = title;
        }
    }
}

RSPinPanel *RSCreatePin(uint64_t owner, RSBitmap *image, NSRect location, NSDictionary *labels) {
    NSRect f = location;
    f.size.width = MAX(f.size.width, 106);
    f.origin.y -= 32;
    f.size.height += 32;
    RSPinPanel *pin =
        [[RSPinPanel alloc] initWithContentRect:f
                                      styleMask:NSWindowStyleMaskBorderless | NSWindowStyleMaskNonactivatingPanel
                                        backing:NSBackingStoreBuffered
                                          defer:NO];
    pin.owner = owner;
    pin.bitmap = image;
    pin.labels = labels;
    pin.releasedWhenClosed = NO;
    pin.hidesOnDeactivate = NO;
    pin.movableByWindowBackground = YES;
    pin.level = NSFloatingWindowLevel;
    pin.hasShadow = YES;
    pin.backgroundColor = NSColor.whiteColor;
    pin.collectionBehavior = NSWindowCollectionBehaviorCanJoinAllSpaces | NSWindowCollectionBehaviorFullScreenAuxiliary;
    NSImageView *view = [[RSPinImage alloc] initWithFrame:NSMakeRect(0, 32, NSWidth(f), NSHeight(f) - 32)];
    view.image = [[NSImage alloc] initWithCGImage:image.image size:image.size];
    view.imageScaling = NSImageScaleProportionallyDown;
    view.autoresizingMask = NSViewWidthSizable | NSViewHeightSizable;
    [pin.contentView addSubview:view];
    NSArray *icons = @[ @"doc.on.doc", @"square.and.arrow.down", @"xmark" ];
    NSInteger tags[] = {RSCopy, RSSave, RSCancel};
    for (NSUInteger i = 0; i < 3; i++) {
        NSButton *button = RSButton(icons[i], pinTitle(labels, tags[i]), pin, @selector(action:));
        button.tag = tags[i];
        button.contentTintColor = RSColor(0x252a32);
        button.autoresizingMask = NSViewMinXMargin;
        button.frame = NSMakeRect(NSWidth(f) - 100 + 32 * i, 2, 28, 28);
        [pin.contentView addSubview:button];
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

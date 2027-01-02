#import "shot.h"
#import <AVFoundation/AVFoundation.h>

static void titleInRect(NSString *title, NSRect rect, NSFont *font, NSColor *color) {
    NSDictionary *attrs = @{NSFontAttributeName:font, NSForegroundColorAttributeName:color};
    NSSize size = [title sizeWithAttributes:attrs];
    [title drawAtPoint:NSMakePoint(round(NSMidX(rect) - size.width / 2), round(NSMidY(rect) - size.height / 2))
        withAttributes:attrs];
}

static void panelShadow(NSView *view) {
    NSShadow *shadow = [NSShadow new];
    shadow.shadowColor = [NSColor colorWithWhite:0 alpha:0.12];
    shadow.shadowOffset = NSMakeSize(0, -4);
    shadow.shadowBlurRadius = 6;
    view.shadow = shadow;
}

@interface RSActionButton : NSButton
@property(nonatomic) unsigned fill;
@property(nonatomic) BOOL hovered;
@end

@implementation RSActionButton
- (BOOL)isFlipped { return YES; }
- (instancetype)initWithFrame:(NSRect)frame {
    if ((self = [super initWithFrame:frame])) {
        self.bordered = NO;
        [self addTrackingArea:[[NSTrackingArea alloc] initWithRect:NSZeroRect
            options:NSTrackingMouseEnteredAndExited | NSTrackingActiveAlways | NSTrackingInVisibleRect
            owner:self userInfo:nil]];
    }
    return self;
}
- (void)mouseEntered:(NSEvent *)event { self.hovered = YES; self.needsDisplay = YES; }
- (void)mouseExited:(NSEvent *)event { self.hovered = NO; self.needsDisplay = YES; }
- (void)resetCursorRects { [self addCursorRect:self.bounds cursor:NSCursor.pointingHandCursor]; }
- (void)drawRect:(NSRect)dirty {
    BOOL selected = self.state == NSControlStateValueOn;
    NSColor *base = RSColor(selected ? 0xe9efff : _fill ?: 0xffffff);
    if (!self.enabled)
        base = RSColor(0xc9cdd4);
    else if (self.highlighted)
        base = [base blendedColorWithFraction:0.12 ofColor:NSColor.blackColor];
    else if (_hovered)
        base = [base blendedColorWithFraction:_fill ? 0.14 : 0.06 ofColor:_fill ? NSColor.whiteColor : NSColor.blackColor];
    [base setFill];
    CGFloat corner = selected || _fill ? 6 : 8;
    [[NSBezierPath bezierPathWithRoundedRect:self.bounds xRadius:corner yRadius:corner] fill];
    NSColor *ink = _fill ? NSColor.whiteColor : RSColor(selected ? RSCaptureBlue : 0x1f2329);
    NSRect text = self.bounds;
    if (self.image) {
        CGFloat side = self.image.size.width;
        CGFloat space = side + 6;
        CGFloat x = round((NSWidth(text) - space - [self.title sizeWithAttributes:@{NSFontAttributeName:self.font}].width) / 2);
        NSImage *icon = selected ? [self.image imageWithSymbolConfiguration:
            [NSImageSymbolConfiguration configurationWithPaletteColors:@[ink]]] : self.image;
        [icon drawInRect:NSMakeRect(x, round(NSMidY(text) - side / 2), side, side) fromRect:NSZeroRect
                     operation:NSCompositingOperationSourceOver fraction:self.enabled ? 1 : 0.45 respectFlipped:YES hints:nil];
        text.origin.x += space;
        text.size.width -= space;
    }
    titleInRect(self.title, text, self.font, ink);
}
@end

NSImage *RSPlaybackIcon(BOOL playing) {
    NSImage *icon = [NSImage imageWithSize:NSMakeSize(16, 18) flipped:YES drawingHandler:^BOOL(NSRect rect) {
        [NSColor.blackColor set];
        if (playing) {
            for (int i = 0; i < 2; i++)
                [[NSBezierPath bezierPathWithRoundedRect:NSMakeRect(i * 11, 1, 5, 16) xRadius:1 yRadius:1] fill];
        } else {
            NSBezierPath *path = [NSBezierPath bezierPath];
            [path moveToPoint:NSMakePoint(2, 1.5)];
            [path lineToPoint:NSMakePoint(14.5, 9)];
            [path lineToPoint:NSMakePoint(2, 16.5)];
            [path closePath];
            path.lineJoinStyle = NSLineJoinStyleRound;
            path.lineWidth = 2;
            [path fill];
            [path stroke];
        }
        return YES;
    }];
    icon.template = YES;
    return icon;
}

NSButton *RSAction(NSString *title, unsigned color, id target, SEL action) {
    RSActionButton *button = [[RSActionButton alloc] initWithFrame:NSZeroRect];
    button.title = button.accessibilityLabel = title;
    button.target = target;
    button.action = action;
    button.font = [NSFont systemFontOfSize:14 weight:NSFontWeightRegular];
    button.fill = color;
    return button;
}

@interface RSFormatButton : RSActionButton
@end
@implementation RSFormatButton
- (void)drawRect:(NSRect)dirty {
    BOOL chosen = self.state == NSControlStateValueOn;
    NSRect circle = NSMakeRect(0, NSMidY(self.bounds) - 8, 16, 16);
    NSColor *accent = RSColor(RSCaptureBlue);
    if (chosen) {
        [accent setFill];
        [[NSBezierPath bezierPathWithOvalInRect:circle] fill];
        [NSColor.whiteColor setFill];
        [[NSBezierPath bezierPathWithOvalInRect:NSInsetRect(circle, 5, 5)] fill];
    } else {
        [NSColor.whiteColor setFill];
        [[NSBezierPath bezierPathWithOvalInRect:circle] fill];
        [(self.hovered ? accent : RSColor(0x8f959e)) setStroke];
        [[NSBezierPath bezierPathWithOvalInRect:NSInsetRect(circle, 0.5, 0.5)] stroke];
    }
    [self.title drawAtPoint:NSMakePoint(24, 5) withAttributes:@{
        NSFontAttributeName:[NSFont systemFontOfSize:12],
        NSForegroundColorAttributeName:RSColor(chosen ? 0x1f2329 : 0x646a73)
    }];
}
@end

@interface RSInputButton : RSActionButton
@property(nonatomic) BOOL on, clicks;
@end

@implementation RSInputButton
- (void)mouseDown:(NSEvent *)event {
    NSPoint p = [self convertPoint:event.locationInWindow fromView:nil];
    if (self.menu && p.y < 24 && p.x >= NSMidX(self.bounds) + 10 && p.x < NSMidX(self.bounds) + 28) {
        [self.menu popUpMenuPositioningItem:nil atLocation:NSMakePoint(0, NSHeight(self.bounds)) inView:self];
        return;
    }
    [super mouseDown:event];
}
- (void)drawRect:(NSRect)dirty {
    if (self.hovered || self.highlighted) {
        [RSColor(self.highlighted ? 0xc8cacc : 0xe0e1e3) setFill];
        [[NSBezierPath bezierPathWithRoundedRect:self.bounds xRadius:4 yRadius:4] fill];
    }
    CGFloat x = NSMidX(self.bounds);
    NSColor *ink = RSColor(_on ? 0x646a73 : 0x8f959e);
    NSRect icon = NSMakeRect(x - 10, 1, 20, 20);
    if (self.tag == 1) {
        [ink set];
        NSBezierPath *pointer = [NSBezierPath bezierPath];
        [pointer moveToPoint:NSMakePoint(x - 4, 7)];
        [pointer lineToPoint:NSMakePoint(x + 9, 12)];
        [pointer lineToPoint:NSMakePoint(x + 3, 14)];
        [pointer lineToPoint:NSMakePoint(x + 1, 20)];
        [pointer closePath];
        pointer.lineWidth = 1.6;
        pointer.lineJoinStyle = NSLineJoinStyleRound;
        [pointer fill];
        [pointer stroke];
        if (self.clicks) {
            NSBezierPath *arc = [NSBezierPath bezierPath];
            [arc appendBezierPathWithArcWithCenter:NSMakePoint(x - 4, 7) radius:4.5 startAngle:140 endAngle:315];
            arc.lineWidth = 1.6;
            arc.lineCapStyle = NSLineCapStyleRound;
            [arc stroke];
        }
    } else {
        NSString *name = self.tag == 0 ? @"video.fill" : self.tag == 2 ? @"speaker.wave.2.fill" : @"mic.fill";
        NSImage *symbol = [NSImage imageWithSystemSymbolName:name accessibilityDescription:nil];
        symbol = [symbol imageWithSymbolConfiguration:[NSImageSymbolConfiguration configurationWithPaletteColors:@[ink]]];
        NSSize size = symbol.size;
        CGFloat ratio = 20 / MAX(size.width, size.height);
        NSRect dest = NSInsetRect(icon, (20 - size.width * ratio) / 2, (20 - size.height * ratio) / 2);
        [symbol drawInRect:dest fromRect:NSZeroRect operation:NSCompositingOperationSourceOver
                 fraction:1 respectFlipped:YES hints:nil];
    }
    if (!_on) {
        NSBezierPath *slash = [NSBezierPath bezierPath];
        [slash moveToPoint:NSMakePoint(x - 9, 3)];
        [slash lineToPoint:NSMakePoint(x + 8, 19)];
        slash.lineCapStyle = NSLineCapStyleRound;
        [NSColor.whiteColor setStroke];
        slash.lineWidth = 4;
        [slash stroke];
        [RSColor(0xf54a45) setStroke];
        slash.lineWidth = 1.5;
        [slash stroke];
    }
    if (self.menu) {
        NSBezierPath *arrow = [NSBezierPath bezierPath];
        [arrow moveToPoint:NSMakePoint(x + 14, 10)];
        [arrow lineToPoint:NSMakePoint(x + 16, 12)];
        [arrow lineToPoint:NSMakePoint(x + 18, 10)];
        arrow.lineWidth = 1.4;
        arrow.lineCapStyle = NSLineCapStyleRound;
        [ink setStroke];
        [arrow stroke];
    }
    titleInRect(self.title, NSMakeRect(0, 23, NSWidth(self.bounds), 15), self.font, ink);
}
@end

@interface RSCaptureOptions () <NSMenuDelegate>
@end

@implementation RSCaptureOptions {
    __weak RSCanvas *_canvas;
    NSButton *_start, *_help, *_mp4, *_gifButton;
    NSArray<RSInputButton *> *_inputs;
    BOOL _micEnabled, _soundEnabled, _showClicks;
}
- (BOOL)isFlipped { return YES; }
- (BOOL)microphone { return !_gif && _micEnabled; }
- (BOOL)speaker { return !_gif && _soundEnabled; }
- (BOOL)clicks { return _cursor && _showClicks; }

- (instancetype)initForCanvas:(RSCanvas *)canvas {
    BOOL video = canvas.captureMode == RSRecordMode;
    NSRect frame = video ? NSMakeRect(0, 0, 294, 154) : NSMakeRect(0, 0, NSWidth(canvas.bounds), 40);
    if (!(self = [super initWithFrame:frame]))
        return nil;
    _canvas = canvas;
    _cursor = YES;
    _showClicks = YES;
    NSDictionary *labels = canvas.labels;
    _start = RSAction(labels[video ? @"开始录制" : @"开始滚动截图"], video ? RSCaptureBlue : 0, canvas, @selector(beginCapture));
    [self addSubview:_start];
    if (!video) {
        _help = RSAction(labels[@"帮助"], 0, self, @selector(help));
        _help.image = [[NSImage imageWithSystemSymbolName:@"questionmark.circle" accessibilityDescription:nil] copy];
        _help.image.size = NSMakeSize(19, 19);
        _help.toolTip = labels[@"仅框选滚动内容，避开滚动条、悬浮元素和动画。"];
        for (NSButton *button in @[_start, _help]) {
            button.wantsLayer = YES;
            panelShadow(button);
        }
        [self addSubview:_help];
        return self;
    }
    self.wantsLayer = YES;
    panelShadow(self);
    _start.frame = NSMakeRect(17, 14, 260, 32);
    NSTextField *label = [NSTextField labelWithString:labels[@"选择格式"]];
    label.font = [NSFont systemFontOfSize:12 weight:NSFontWeightLight];
    label.textColor = RSColor(0x646a73);
    label.frame = NSMakeRect(23, 73, 70, 18);
    [self addSubview:label];
    for (NSString *title in @[@"MP4", @"GIF"]) {
        BOOL mp4 = [title isEqual:@"MP4"];
        RSFormatButton *button = [[RSFormatButton alloc] initWithFrame:NSMakeRect(mp4 ? 97 : 171, 69, 68, 24)];
        [button setButtonType:NSButtonTypeRadio];
        button.title = button.accessibilityLabel = title;
        button.target = self;
        button.action = @selector(format:);
        button.state = mp4;
        [self addSubview:button];
        if (mp4)
            _mp4 = button;
        else
            _gifButton = button;
    }
    NSMutableArray *inputs = [NSMutableArray array];
    for (NSString *key in @[@"摄像头", @"鼠标设置", @"扬声器", @"麦克风"]) {
        RSInputButton *button = [[RSInputButton alloc] initWithFrame:NSZeroRect];
        button.title = button.accessibilityLabel = labels[key];
        button.target = self;
        button.action = @selector(toggle:);
        button.font = [NSFont systemFontOfSize:10];
        button.tag = inputs.count;
        if (button.tag != 2) {
            button.menu = [NSMenu new];
            button.menu.delegate = self;
        }
        [self addSubview:button];
        [inputs addObject:button];
    }
    _inputs = inputs;
    [self updateInputs];
    return self;
}

- (void)drawRect:(NSRect)dirty {
    if (_help)
        return;
    NSBezierPath *card = [NSBezierPath bezierPathWithRoundedRect:NSInsetRect(self.bounds, 0.5, 0.5) xRadius:10 yRadius:10];
    [NSGraphicsContext saveGraphicsState];
    [card addClip];
    [NSColor.whiteColor setFill];
    NSRectFill(self.bounds);
    [RSColor(0xf4f5f6) setFill];
    NSRectFill(NSMakeRect(0, 59, NSWidth(self.bounds), NSHeight(self.bounds) - 59));
    [NSGraphicsContext restoreGraphicsState];
    [RSColor(0xdee0e3) setStroke];
    [card stroke];
}

- (NSView *)hitTest:(NSPoint)point {
    NSView *hit = [super hitTest:point];
    return _help && hit == self ? nil : hit;
}
- (void)place:(NSRect)crop {
    NSRect bounds = _canvas.bounds;
    CGFloat w = NSWidth(bounds), h = NSHeight(bounds);
    if (!_help) {
        CGFloat x = NSMidX(crop) - NSWidth(self.frame) / 2, y = NSMidY(crop) - NSHeight(self.frame) / 2;
        self.frameOrigin = NSMakePoint(floor(MAX(8, MIN(x, w - NSWidth(self.frame) - 8))),
                                       floor(MAX(8, MIN(y, h - NSHeight(self.frame) - 8))));
        return;
    }
    CGFloat y = NSMaxY(crop) + 12;
    if (y + 40 > h - 4)
        y = NSMinY(crop) >= 56 ? NSMinY(crop) - 52 : NSMaxY(crop) - 52;
    self.frameOrigin = NSMakePoint(0, MAX(4, y));
    CGFloat startWidth = ceil([_start.title sizeWithAttributes:@{NSFontAttributeName:_start.font}].width) + 24;
    CGFloat x = floor(MAX(4, MIN(w - startWidth - 4, NSMidX(crop) - startWidth / 2)));
    _start.frame = NSMakeRect(x, 0, startWidth, 40);
    CGFloat hx = MIN(w - 84, MAX(NSMaxX(crop) - 80, NSMaxX(_start.frame) + 12));
    if (hx < NSMaxX(_start.frame) + 8) {
        if (x >= 96)
            hx = x - 92;
        else
            _start.frameOrigin = NSMakePoint(hx - startWidth - 8, 0);
    }
    _help.frame = NSMakeRect(hx, 0, 80, 40);
}

- (void)help { RSNotice(_help.toolTip); }
- (void)format:(NSButton *)sender {
    _gif = sender == _gifButton;
    _mp4.state = !_gif;
    _gifButton.state = _gif;
    [self updateInputs];
}

- (void)menuNeedsUpdate:(NSMenu *)menu {
    [menu removeAllItems];
    RSInputButton *button = nil;
    for (RSInputButton *input in _inputs)
        if (input.menu == menu)
            button = input;
    if (button.tag == 1) {
        for (NSString *key in @[@"隐藏鼠标", @"显示鼠标", @"显示鼠标和点击效果"]) {
            NSMenuItem *item = [menu addItemWithTitle:_canvas.labels[key] action:@selector(choosePointer:) keyEquivalent:@""];
            item.target = self;
            item.tag = menu.numberOfItems - 1;
            item.state = item.tag == (self.clicks ? 2 : _cursor);
        }
        return;
    }
    BOOL camera = button.tag == 0;
    AVMediaType media = camera ? AVMediaTypeVideo : AVMediaTypeAudio;
    NSString *selected = camera ? _cameraID : _microphoneID;
    NSMenuItem *off = [menu addItemWithTitle:_canvas.labels[camera ? @"关闭摄像头" : @"关闭麦克风"]
                                      action:@selector(chooseDevice:) keyEquivalent:@""];
    off.state = !button.on;
    NSMenuItem *system = [menu addItemWithTitle:_canvas.labels[@"系统默认"] action:@selector(chooseDevice:) keyEquivalent:@""];
    system.representedObject = @"";
    system.state = button.on && !selected;
    if ([AVCaptureDevice authorizationStatusForMediaType:media] == AVAuthorizationStatusAuthorized) {
        NSArray *types = camera ? @[AVCaptureDeviceTypeBuiltInWideAngleCamera, AVCaptureDeviceTypeExternal, AVCaptureDeviceTypeContinuityCamera]
                                : @[AVCaptureDeviceTypeMicrophone, AVCaptureDeviceTypeExternal];
        AVCaptureDeviceDiscoverySession *discovery = [AVCaptureDeviceDiscoverySession discoverySessionWithDeviceTypes:types
                                                                            mediaType:media position:AVCaptureDevicePositionUnspecified];
        for (AVCaptureDevice *device in discovery.devices) {
            NSMenuItem *item = [menu addItemWithTitle:device.localizedName action:@selector(chooseDevice:) keyEquivalent:@""];
            item.representedObject = device.uniqueID;
            item.state = button.on && [selected isEqual:device.uniqueID];
        }
    }
    for (NSMenuItem *item in menu.itemArray) {
        item.target = self;
        item.tag = button.tag;
    }
}

- (void)chooseDevice:(NSMenuItem *)item {
    NSString *uid = item.representedObject;
    if (item.tag == 0) {
        _camera = uid != nil;
        _cameraID = uid.length ? uid : nil;
    } else {
        _micEnabled = uid != nil;
        _microphoneID = uid.length ? uid : nil;
    }
    [self updateInputs];
}
- (void)choosePointer:(NSMenuItem *)item {
    _cursor = item.tag > 0;
    if (_cursor)
        _showClicks = item.tag == 2;
    [self updateInputs];
}
- (void)toggle:(NSButton *)button {
    switch (button.tag) {
    case 0: _camera = !_camera; break;
    case 1: _cursor = !_cursor; break;
    case 2: _soundEnabled = !_soundEnabled; break;
    case 3: _micEnabled = !_micEnabled; break;
    }
    [self updateInputs];
}
- (void)updateInputs {
    CGFloat cell = _gif ? 136 : 68;
    for (RSInputButton *button in _inputs) {
        NSInteger i = button.tag;
        button.hidden = _gif && i > 1;
        if (button.hidden)
            continue;
        button.frame = NSMakeRect((_gif ? 20 : 17) + i * cell, 101, cell - 12, 40);
        button.on = (BOOL[]){_camera, _cursor, self.speaker, self.microphone}[i];
        button.clicks = self.clicks;
        button.accessibilityValue = @(button.on);
        button.needsDisplay = YES;
    }
}
@end

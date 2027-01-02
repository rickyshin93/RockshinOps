#import "shot.h"

static NSColor *blue(void) { return RSColor(0x3370ff); }
static NSColor *ink(void) { return RSColor(0x252a32); }

static void line(NSBezierPath *path, CGFloat x, CGFloat y, CGFloat x2, CGFloat y2) {
    [path moveToPoint:NSMakePoint(x, y)];
    [path lineToPoint:NSMakePoint(x2, y2)];
}

static void glyph(NSInteger tool) {
    NSBezierPath *p = [NSBezierPath bezierPath];
    p.lineWidth = 1.6;
    p.lineJoinStyle = NSLineJoinStyleRound;
    p.lineCapStyle = NSLineCapStyleRound;
    switch (tool) {
    case RSMore:
        for (int x = 8; x <= 12; x += 4)
            for (int y = 5; y <= 15; y += 5)
                [p appendBezierPathWithOvalInRect:NSMakeRect(x - 1, y - 1, 2, 2)];
        [p fill];
        return;
    case RSRect:
        [p appendBezierPathWithRoundedRect:NSMakeRect(2, 3.5, 16, 13) xRadius:0.7 yRadius:0.7];
        break;
    case RSOval:
        [p appendBezierPathWithOvalInRect:NSMakeRect(1.7, 1.7, 16.6, 16.6)];
        break;
    case RSArrow:
        line(p, 2, 10, 12, 10);
        line(p, 12, 6, 19, 10);
        [p lineToPoint:NSMakePoint(12, 14)];
        [p closePath];
        [p fill];
        p.lineCapStyle = NSLineCapStyleButt;
        break;
    case RSBrush:
    case RSHighlight:
        line(p, 2.8, 12, 3.5, 8.3);
        [p lineToPoint:NSMakePoint(10.4, 1.4)];
        [p curveToPoint:NSMakePoint(13.7, 4.7)
            controlPoint1:NSMakePoint(12.7, -0.6)
            controlPoint2:NSMakePoint(15.7, 2.5)];
        [p lineToPoint:NSMakePoint(6.7, 11.5)];
        [p closePath];
        line(p, 8.7, 3.2, 12, 6.4);
        if (tool == RSHighlight) {
            [NSBezierPath fillRect:NSMakeRect(2, 15, 16, 4)];
        } else {
            [p moveToPoint:NSMakePoint(3, 17)];
            [p curveToPoint:NSMakePoint(11, 16) controlPoint1:NSMakePoint(8, 17) controlPoint2:NSMakePoint(13, 9)];
            [p curveToPoint:NSMakePoint(18, 17) controlPoint1:NSMakePoint(8, 22) controlPoint2:NSMakePoint(15, 15)];
        }
        break;
    case RSMosaic:
        [p appendBezierPathWithRoundedRect:NSMakeRect(2, 2, 16, 16) xRadius:1.5 yRadius:1.5];
        [NSBezierPath fillRect:NSMakeRect(5, 10, 5, 5)];
        [NSBezierPath fillRect:NSMakeRect(10, 5, 5, 5)];
        break;
    case RSText:
        line(p, 2, 3, 18, 3);
        line(p, 10, 3, 10, 18);
        break;
    case RSTag:
        line(p, 2, 10, 10, 2);
        [p lineToPoint:NSMakePoint(18, 2)];
        [p lineToPoint:NSMakePoint(18, 10)];
        [p lineToPoint:NSMakePoint(10, 18)];
        [p closePath];
        [[NSBezierPath bezierPathWithOvalInRect:NSMakeRect(12, 5, 3, 3)] fill];
        break;
    case RSPin:
        line(p, 10, 18, 3, 18);
        [p lineToPoint:NSMakePoint(3, 2)];
        [p lineToPoint:NSMakePoint(15, 2)];
        [p lineToPoint:NSMakePoint(15, 9)];
        line(p, 3, 15, 9, 10);
        [p lineToPoint:NSMakePoint(11, 12)];
        [[NSBezierPath bezierPathWithOvalInRect:NSMakeRect(6, 5, 3, 3)] fill];
        line(p, 13, 11.5, 18, 11.5);
        line(p, 14, 12, 14, 15);
        line(p, 17, 12, 17, 15);
        line(p, 12, 15, 19, 15);
        line(p, 15.5, 15, 15.5, 19);
        break;
    case RSOCR:
        for (int i = 2; i <= 18; i += 16) {
            for (int j = 2; j <= 18; j += 16) {
                line(p, i + (i == 2 ? 4 : -4), j, i, j);
                [p lineToPoint:NSMakePoint(i, j + (j == 2 ? 3 : -3))];
            }
        }
        line(p, 5, 7, 15, 7);
        line(p, 5, 10, 15, 10);
        line(p, 5, 13, 11, 13);
        break;
    case RSUndo:
    case RSRedo: {
        CGFloat s = tool == RSUndo ? 1 : -1;
        line(p, 10 - 4 * s, 2.5, 10 - 8 * s, 6);
        [p lineToPoint:NSMakePoint(10 - 4 * s, 9.5)];
        line(p, 10 - 8 * s, 6, 10 + 3 * s, 6);
        [p curveToPoint:NSMakePoint(10 + 3 * s, 16.5)
            controlPoint1:NSMakePoint(10 + 10 * s, 6)
            controlPoint2:NSMakePoint(10 + 10 * s, 16.5)];
        [p lineToPoint:NSMakePoint(10 - 2 * s, 16.5)];
        break;
    }
    case RSSave:
        line(p, 10, 2, 10, 13);
        line(p, 5.5, 9, 10, 13.5);
        [p lineToPoint:NSMakePoint(14.5, 9)];
        line(p, 3, 15, 3, 17.5);
        [p lineToPoint:NSMakePoint(17, 17.5)];
        [p lineToPoint:NSMakePoint(17, 15)];
        break;
    case RSCancel:
        line(p, 3.5, 3.5, 16.5, 16.5);
        line(p, 3.5, 16.5, 16.5, 3.5);
        break;
    case RSCopy:
        line(p, 3, 10, 8, 15);
        [p lineToPoint:NSMakePoint(17.5, 5.5)];
        break;
    default:
        break;
    }
    [p stroke];
}

typedef NS_ENUM(NSInteger, RSOption) { RSToolButton, RSWeight, RSColorChoice, RSMode, RSSizeMenu, RSSizeItem };

@interface RSMarkupButton : NSButton
@property(nonatomic) RSOption kind;
@property(nonatomic) BOOL chosen, hovered;
@property(nonatomic, copy) NSString *caption;
@end

@implementation RSMarkupButton
- (void)setChosen:(BOOL)chosen {
    if (_chosen == chosen)
        return;
    _chosen = chosen;
    if (_kind == RSSizeMenu)
        self.accessibilityExpanded = chosen;
    else
        self.accessibilityValue = @(chosen);
    self.needsDisplay = YES;
}
- (BOOL)isFlipped {
    return YES;
}
- (BOOL)acceptsFirstResponder {
    return NO;
}
- (BOOL)acceptsFirstMouse:(NSEvent *)event {
    return YES;
}
- (void)resetCursorRects {
    [self addCursorRect:self.bounds
                 cursor:!self.enabled ? NSCursor.arrowCursor
                                      : (_kind == RSToolButton && self.tag == RSMore ? NSCursor.openHandCursor
                                                                                     : NSCursor.pointingHandCursor)];
}
- (void)mouseEntered:(NSEvent *)event {
    _hovered = YES;
    self.needsDisplay = YES;
}
- (void)mouseExited:(NSEvent *)event {
    _hovered = NO;
    self.needsDisplay = YES;
}
- (void)drawRect:(NSRect)dirty {
    NSRect r = self.bounds;
    CGFloat x = NSMidX(r), y = NSMidY(r);
    NSRect tile = NSMakeRect(x - 14, y - 14, 28, 28);
    NSColor *tint = !self.enabled ? RSColor(0xc3c7ce) : _chosen ? blue() : ink();
    if (_kind == RSColorChoice) {
        NSRect swatch = NSMakeRect(x - 9, y - 9, 18, 18);
        NSBezierPath *shape = [NSBezierPath bezierPathWithRoundedRect:swatch xRadius:2 yRadius:2];
        [RSPalette()[self.tag] setFill];
        [shape fill];
        if (self.tag == 6 || _hovered) {
            [RSColor(0xc9cdd4) setStroke];
            [shape stroke];
        }
        if (_chosen) {
            [(self.tag == 6 ? ink() : NSColor.whiteColor) setStroke];
            NSBezierPath *check = [NSBezierPath bezierPath];
            line(check, 4.5, 10, 8.5, 14);
            [check lineToPoint:NSMakePoint(15.5, 6.5)];
            check.lineWidth = 1.7;
            check.lineCapStyle = NSLineCapStyleRound;
            check.lineJoinStyle = NSLineJoinStyleRound;
            [check stroke];
        }
        return;
    }
    if (_kind == RSWeight) {
        CGFloat d = (CGFloat[]){6, 10, 12}[self.tag];
        [(_chosen ? blue() : _hovered ? ink() : RSColor(0x8f959e)) setFill];
        [[NSBezierPath bezierPathWithOvalInRect:NSMakeRect(x - d / 2, y - d / 2, d, d)] fill];
        return;
    }
    if (_kind == RSSizeItem || _kind == RSSizeMenu)
        tile = NSInsetRect(r, 1, 1);
    NSBezierPath *box = [NSBezierPath bezierPathWithRoundedRect:tile xRadius:5 yRadius:5];
    if (self.enabled && (_chosen || _hovered || self.highlighted)) {
        [(_chosen ? RSColor(0xeaf0ff) : RSColor(0xeff0f1)) setFill];
        [box fill];
    }
    if (_kind == RSSizeMenu || _kind == RSSizeItem) {
        if (_kind == RSSizeMenu) {
            [RSColor(0xd0d3d8) setStroke];
            [box stroke];
            NSBezierPath *chevron = [NSBezierPath bezierPath];
            line(chevron, x + 21, y - 2, x + 25, y + 2);
            [chevron lineToPoint:NSMakePoint(x + 29, y - 2)];
            chevron.lineWidth = 1.5;
            [RSColor(0x646a73) setStroke];
            [chevron stroke];
        }
        [_caption drawAtPoint:NSMakePoint(11, y - 9)
               withAttributes:@{
                   NSForegroundColorAttributeName : tint,
                   NSFontAttributeName : [NSFont systemFontOfSize:14]
               }];
        return;
    }
    [NSGraphicsContext saveGraphicsState];
    NSAffineTransform *translate = [NSAffineTransform transform];
    BOOL raised =
        _kind == RSToolButton && (self.tag == RSBrush || self.tag == RSTag || self.tag == RSUndo || self.tag == RSCopy);
    [translate translateXBy:x - 10 yBy:y - (raised ? 9 : 10)];
    [translate concat];
    if (_kind == RSMode) {
        [tint set];
        NSBezierPath *icon = [NSBezierPath bezierPath];
        icon.lineWidth = 1.6;
        icon.lineJoinStyle = NSLineJoinStyleRound;
        if (self.tag) {
            [icon appendBezierPathWithRect:NSMakeRect(3, 3, 14, 14)];
            [icon stroke];
            for (int x = 3; x <= 17; x += 14)
                for (int y = 3; y <= 17; y += 14) {
                    NSBezierPath *handle =
                        [NSBezierPath bezierPathWithRoundedRect:NSMakeRect(x - 1.7, y - 1.7, 3.4, 3.4)
                                                        xRadius:0.4
                                                        yRadius:0.4];
                    [NSColor.whiteColor setFill];
                    [handle fill];
                    handle.lineWidth = 1.4;
                    [handle stroke];
                }
        } else {
            line(icon, 7, 11, 7, 4);
            [icon curveToPoint:NSMakePoint(11, 4) controlPoint1:NSMakePoint(7, 1) controlPoint2:NSMakePoint(11, 1)];
            [icon lineToPoint:NSMakePoint(11, 8)];
            [icon lineToPoint:NSMakePoint(16, 9)];
            [icon curveToPoint:NSMakePoint(17, 12) controlPoint1:NSMakePoint(17, 9) controlPoint2:NSMakePoint(17, 10)];
            [icon lineToPoint:NSMakePoint(16, 18)];
            [icon lineToPoint:NSMakePoint(7, 18)];
            [icon lineToPoint:NSMakePoint(2, 12)];
            [icon curveToPoint:NSMakePoint(4, 10) controlPoint1:NSMakePoint(1, 10.5) controlPoint2:NSMakePoint(3, 9.5)];
            [icon closePath];
            [icon stroke];
        }
    } else if (self.image) {
        NSImage *icon = self.image;
        NSRect fit = NSMakeRect(1, 1, 18, 18);
        CGFloat scale = MIN(18 / icon.size.width, 18 / icon.size.height);
        fit.size = NSMakeSize(icon.size.width * scale, icon.size.height * scale);
        fit.origin = NSMakePoint(10 - NSWidth(fit) / 2, 10 - NSHeight(fit) / 2);
        [icon drawInRect:fit
                  fromRect:NSZeroRect
                 operation:NSCompositingOperationSourceOver
                  fraction:self.enabled ? 1 : 0.4
            respectFlipped:YES
                     hints:nil];
    } else {
        [(self.tag == RSMore ? RSColor(0x646a73) : tint) set];
        glyph(self.tag);
    }
    [NSGraphicsContext restoreGraphicsState];
}
@end

@interface RSToolbar ()
@property(nonatomic, weak) RSCanvas *canvas;
@property(nonatomic, strong) RSEdit *style;
@property(nonatomic) NSRect crop, mainRect, optionsRect, menuRect;
@property(nonatomic) NSPoint grab, origin;
@property(nonatomic) BOOL manual, dragging, moved, more, sizeOpen, undo, redo;
@property(nonatomic) CGFloat pointer, divider, optionDivider;
@property(nonatomic, weak) RSMarkupButton *grip;
@property(nonatomic) NSUInteger nextButton;
@end

@implementation RSToolbar
- (BOOL)isFlipped {
    return YES;
}
- (void)resetPosition {
    _manual = _sizeOpen = _more = NO;
    _style = nil;
}
- (void)updateForCrop:(NSRect)crop style:(RSEdit *)style undo:(BOOL)undo redo:(BOOL)redo {
    _canvas = (RSCanvas *)self.superview;
    if (!NSEqualRects(crop, _crop))
        [self resetPosition];
    else if (_style == style && _undo == undo && _redo == redo && !_more && !_sizeOpen)
        return;
    _crop = crop;
    _style = style;
    _undo = undo;
    _redo = redo;
    _sizeOpen = _more = NO;
    [self rebuild];
}
- (NSView *)hitTest:(NSPoint)point {
    NSView *hit = [super hitTest:point];
    NSPoint p = [self convertPoint:point fromView:self.superview];
    if (_sizeOpen && NSPointInRect(p, _menuRect)) {
        if ([hit isKindOfClass:RSMarkupButton.class] && ((RSMarkupButton *)hit).kind == RSSizeItem)
            return hit;
        return self;
    }
    if (hit && hit == _grip)
        return self;
    if (hit != self)
        return hit;
    return NSPointInRect(p, _mainRect) || NSPointInRect(p, _optionsRect) ? self : nil;
}
- (BOOL)dismissMenu {
    if (!_sizeOpen && !_more)
        return NO;
    _sizeOpen = _more = NO;
    [self rebuild];
    return YES;
}
- (void)toggleMore {
    _more = !_more;
    _sizeOpen = NO;
    [self rebuild];
}
- (void)mouseDown:(NSEvent *)event {
    _grab = [self convertPoint:event.locationInWindow fromView:nil];
    _dragging = NSPointInRect(_grab, _grip.frame) && !NSPointInRect(_grab, _menuRect);
    _moved = NO;
    _origin = _mainRect.origin;
    if (!_dragging && _sizeOpen)
        [self dismissMenu];
}
- (void)mouseDragged:(NSEvent *)event {
    if (!_dragging)
        return;
    NSPoint p = [self convertPoint:event.locationInWindow fromView:nil];
    if (!_moved && hypot(p.x - _grab.x, p.y - _grab.y) < 2)
        return;
    _manual = _moved = YES;
    CGFloat x = round(MIN(MAX(8, _origin.x + p.x - _grab.x), NSWidth(self.bounds) - NSWidth(_mainRect) - 8));
    CGFloat y = round(MIN(MAX(8, _origin.y + p.y - _grab.y), NSHeight(self.bounds) - 48));
    CGFloat dx = x - NSMinX(_mainRect), dy = y - NSMinY(_mainRect);
    if (!dx && !dy)
        return;
    [self invalidateBar];
    _mainRect.origin = NSMakePoint(x, y);
    if (_sizeOpen ||
        (!NSIsEmptyRect(_optionsRect) && ((y + 101 > NSHeight(self.bounds)) != (NSMinY(_optionsRect) + dy < y)))) {
        _sizeOpen = NO;
        [self rebuild];
        return;
    }
    _pointer += dx;
    _divider += dx;
    if (!NSIsEmptyRect(_optionsRect)) {
        _optionsRect = NSOffsetRect(_optionsRect, dx, dy);
        if (_optionDivider)
            _optionDivider += dx;
    }
    for (NSView *button in self.subviews)
        [button setFrameOrigin:NSOffsetRect(button.frame, dx, dy).origin];
    [self invalidateBar];
}
- (void)mouseUp:(NSEvent *)event {
    if (!_dragging)
        return;
    [self mouseDragged:event];
    _dragging = NO;
    if (!_moved)
        [self toggleMore];
}
- (RSMarkupButton *)button:(RSOption)kind
                       tag:(NSInteger)tag
                        at:(NSPoint)center
                      size:(NSSize)size
                     label:(NSString *)title
                    chosen:(BOOL)chosen {
    NSRect frame = NSMakeRect(center.x - size.width / 2, center.y - size.height / 2, size.width, size.height);
    NSUInteger index = _nextButton++;
    NSArray *views = self.subviews;
    RSMarkupButton *b = index < views.count ? views[index] : nil;
    if (!b || b.kind != kind || b.tag != tag || ![b.toolTip isEqual:title]) {
        RSMarkupButton *old = b;
        b = [[RSMarkupButton alloc] initWithFrame:frame];
        b.kind = kind;
        b.tag = tag;
        b.bordered = NO;
        b.title = @"";
        b.target = self;
        b.action = @selector(choose:);
        b.toolTip = title;
        b.accessibilityLabel = title;
        [b addTrackingArea:[[NSTrackingArea alloc]
                               initWithRect:NSZeroRect
                                    options:NSTrackingActiveAlways | NSTrackingMouseEnteredAndExited |
                                            NSTrackingInVisibleRect
                                      owner:b
                                   userInfo:nil]];
        if (old)
            [self replaceSubview:old with:b];
        else
            [self addSubview:b];
    } else if (!NSEqualRects(frame, b.frame)) {
        b.frame = frame;
        b.hovered = NO;
    }
    if (b.hidden) {
        b.hidden = NO;
        b.hovered = NO;
    }
    b.chosen = chosen;
    return b;
}
- (RSMarkupButton *)toolButton:(RSTool)t x:(CGFloat)x y:(CGFloat)y width:(CGFloat)width {
    NSArray *keys = @[
        @"选择区域", @"矩形", @"椭圆",       @"箭头", @"画笔",
        @"马赛克",   @"模糊", @"文字",       @"标签", @"荧光笔",
        @"水印",     @"序号", @"撤销",       @"重做", @"识别文字",
        @"贴图",     @"保存", @"完成并复制", @"取消", @"拖动工具栏，单击查看更多工具"
    ];
    NSString *title = _canvas.labels[keys[t]];
    NSDictionary *shortcuts =
        @{@(RSUndo) : @"⌘Z", @(RSRedo) : @"⇧⌘Z", @(RSSave) : @"⌘S", @(RSCancel) : @"Esc", @(RSCopy) : @"↩"};
    if (title && shortcuts[@(t)])
        title = [NSString stringWithFormat:@"%@  %@", title, shortcuts[@(t)]];
    BOOL chosen = t == RSMore ? _more : (_style.tool == t && t != RSSelect);
    RSMarkupButton *b = [self button:RSToolButton
                                 tag:t
                                  at:NSMakePoint(x, y)
                                size:NSMakeSize(width, 34)
                               label:title
                              chosen:chosen];
    if (t == RSUndo)
        b.enabled = _undo;
    if (t == RSRedo)
        b.enabled = _redo;
    NSString *symbol = @{
        @(RSSelect) : @"arrow.up.left.and.arrow.down.right",
        @(RSWatermark) : @"textformat.abc.dottedunderline",
        @(RSStep) : @"1.circle",
        @(RSBlur) : @"drop"
    }[@(t)];
    if (symbol)
        [self setIcon:symbol button:b];
    return b;
}
- (void)setIcon:(NSString *)symbol button:(RSMarkupButton *)button {
    NSImage *image = [NSImage imageWithSystemSymbolName:symbol accessibilityDescription:button.accessibilityLabel];
    button.image =
        [image imageWithSymbolConfiguration:[NSImageSymbolConfiguration
                                                configurationWithPaletteColors:@[ button.chosen ? blue() : ink() ]]];
}
- (void)choose:(RSMarkupButton *)button {
    NSInteger value = button.tag;
    switch (button.kind) {
    case RSToolButton:
        if (value == RSMore)
            [self toggleMore];
        else
            [_canvas performTool:value];
        return;
    case RSWeight:
        _style.weight = value;
        break;
    case RSColorChoice:
        _style.colorIndex = value;
        break;
    case RSMode:
        _style.freehand = value == 0;
        break;
    case RSSizeMenu:
        _sizeOpen = !_sizeOpen;
        [self rebuild];
        return;
    case RSSizeItem:
        if (_style.tool == RSWatermark)
            _style.opacity = value / 100.0;
        else
            _style.fontSize = value;
        break;
    }
    [_canvas styleChanged];
    if (_sizeOpen) {
        [self dismissMenu];
        return;
    }
    for (RSMarkupButton *choice in self.subviews) {
        if (choice.kind == button.kind && choice.chosen != (choice == button)) {
            choice.chosen = choice == button;
            [self setNeedsDisplayInRect:choice.frame];
        }
    }
}
- (void)invalidateBar {
    NSRect area = NSUnionRect(_mainRect, NSUnionRect(_menuRect, _optionsRect));
    [self setNeedsDisplayInRect:NSInsetRect(area, -16, -16)];
}
- (void)rebuild {
    [self invalidateBar];
    _nextButton = 0;
    _optionsRect = _menuRect = NSZeroRect;
    _optionDivider = 0;
    RSTool tool = _style.tool;
    BOOL mosaic = tool == RSMosaic || tool == RSBlur;
    BOOL text = tool == RSText || tool == RSTag || tool == RSStep || tool == RSWatermark;
    CGFloat optionWidth = _more ? 232 : tool == RSSelect ? 0 : mosaic ? 174 : text ? 314 : 289;
    CGFloat w = NSWidth(self.bounds), h = NSHeight(self.bounds);
    CGFloat step = MIN(36, floor((w - 76) / 13)), width = step * 13 + 60;
    NSPoint pos = _mainRect.origin;
    if (!_manual) {
        pos = NSMakePoint(NSMaxX(_crop) - width - 2, NSMaxY(_crop) + 14);
        // Reserve both rows so selecting a tool does not move the primary row.
        if (pos.y + 101 > h) {
            CGFloat above = NSMinY(_crop) - 54;
            if (above >= 99)
                pos.y = above - 38;
            else if (above >= 61)
                pos.y = above;
            else if (pos.y + 48 > h)
                pos.y = h - 101;
        }
    }
    pos.x = round(MIN(MAX(8, pos.x), w - width - 8));
    pos.y = round(MIN(MAX(8, pos.y), h - 48));
    _mainRect = (NSRect){pos, {width, 40}};
    CGFloat y = pos.y + 20;
    _grip = [self toolButton:RSMore x:pos.x + 21 y:y width:24];
    RSTool tools[] = {RSRect, RSOval, RSArrow, RSBrush, RSMosaic, RSText, RSTag,
                      RSPin,  RSOCR,  RSUndo,  RSSave,  RSCancel, RSCopy};
    _divider = pos.x + 41 + step * 9;
    _pointer = NSMidX(_grip.frame);
    for (NSInteger i = 0; i < 13; i++) {
        CGFloat cx = pos.x + 33 + (i + 0.5) * step + (i >= 9 ? 17 : 0);
        [self toolButton:tools[i] x:cx y:y width:step];
        if (!_more && tools[i] == tool)
            _pointer = cx;
    }
    if (optionWidth) {
        CGFloat x = MAX(pos.x, MIN(_pointer - optionWidth / 2, NSMaxX(_mainRect) - optionWidth));
        BOOL up = pos.y + 101 > h || (!_manual && pos.y + 40 <= NSMinY(_crop));
        _optionsRect = NSMakeRect(round(x), up ? pos.y - 53 : pos.y + 53, optionWidth, 40);
        [self addOptionsForText:text mosaic:mosaic];
    }
    while (self.subviews.count > _nextButton)
        [self.subviews.lastObject removeFromSuperview];
    [self invalidateBar];
    [self.window invalidateCursorRectsForView:self];
}
- (void)addOptionsForText:(BOOL)text mosaic:(BOOL)mosaic {
    CGFloat x = NSMinX(_optionsRect), y = NSMidY(_optionsRect);
    if (_more) {
        RSTool extra[] = {RSSelect, RSHighlight, RSBlur, RSStep, RSWatermark, RSRedo};
        for (int i = 0; i < 6; i++)
            [self toolButton:extra[i] x:x + 26 + 36 * i y:y width:36];
        return;
    }
    _optionDivider = x + (text ? 111 : 87);
    BOOL opacity = _style.tool == RSWatermark;
    NSInteger value = opacity ? lround(_style.opacity * 100) : _style.fontSize;
    NSString *unit = opacity ? @"%" : @"pt";
    if (text) {
        RSMarkupButton *size = [self button:RSSizeMenu
                                        tag:0
                                         at:NSMakePoint(x + 56, y)
                                       size:NSMakeSize(88, 30)
                                      label:_canvas.labels[opacity ? @"不透明度" : @"字号"]
                                     chosen:_sizeOpen];
        size.caption = [NSString stringWithFormat:@"%ld%@", (long)value, unit];
        size.accessibilityValue = size.caption;

    } else {
        NSArray *weights = @[ @"细线", @"中线", @"粗线" ];
        for (NSInteger i = 0; i < 3; i++)
            [self button:RSWeight
                     tag:i
                      at:NSMakePoint(x + (CGFloat[]){19, 39, 64}[i], y)
                    size:NSMakeSize(20, 32)
                   label:_canvas.labels[weights[i]]
                  chosen:_style.weight == i];
    }
    if (mosaic) {
        for (NSInteger i = 0; i < 2; i++) {
            [self button:RSMode
                     tag:i
                      at:NSMakePoint(x + 116 + i * 34, y)
                    size:NSMakeSize(32, 32)
                   label:_canvas.labels[i ? @"框选涂抹" : @"自由涂抹"]
                  chosen:_style.freehand == (i == 0)];
        }
    } else {
        NSArray *colors = @[ @"红色", @"黄色", @"绿色", @"蓝色", @"黑色", @"灰色", @"白色" ];
        for (NSInteger i = 0; i < colors.count; i++)
            [self button:RSColorChoice
                     tag:i
                      at:NSMakePoint(_optionDivider + 25 + 26 * i, y)
                    size:NSMakeSize(20, 20)
                   label:_canvas.labels[colors[i]]
                  chosen:_style.colorIndex == i];
    }
    if (_sizeOpen) {
        NSArray *choices =
            opacity ? @[ @10, @20, @30, @50, @75, @100 ] : @[ @12, @14, @16, @18, @20, @24, @28, @32, @36, @48 ];
        CGFloat height = ceil(choices.count / 2.0) * 28 + 12;
        BOOL up = y < NSMinY(_mainRect);
        CGFloat top = up ? y - height - 26 : y + 26;
        if (top < 4 || top + height + 4 > NSHeight(self.bounds))
            top = up ? NSMaxY(_mainRect) + 6 : NSMinY(_mainRect) - height - 6;
        top = MAX(4, MIN(top, NSHeight(self.bounds) - height - 4));
        _menuRect = NSMakeRect(x + 10, top, 168, height);
        NSRect rows = NSUnionRect(_mainRect, _optionsRect);
        if (NSIntersectsRect(rows, _menuRect)) {
            if (NSMinX(rows) >= NSWidth(_menuRect) + 10)
                _menuRect.origin.x = NSMinX(rows) - NSWidth(_menuRect) - 6;
            else if (NSMaxX(rows) + NSWidth(_menuRect) + 10 <= NSWidth(self.bounds))
                _menuRect.origin.x = NSMaxX(rows) + 6;
            else
                for (RSMarkupButton *b in self.subviews)
                    if (b.kind != RSSizeItem && NSIntersectsRect(b.frame, _menuRect))
                        b.hidden = YES;
        }
        for (NSInteger i = 0; i < choices.count; i++) {
            NSInteger choice = [choices[i] integerValue];
            NSString *label = [NSString stringWithFormat:@"%ld%@", (long)choice, unit];
            RSMarkupButton *b = [self button:RSSizeItem
                                         tag:choice
                                          at:NSMakePoint(NSMinX(_menuRect) + 44 + 80 * (i % 2), top + 20 + 28 * (i / 2))
                                        size:NSMakeSize(80, 28)
                                       label:label
                                      chosen:value == choice];
            b.caption = label;
        }
    }
}
- (void)drawRect:(NSRect)dirty {
    [NSGraphicsContext saveGraphicsState];
    NSShadow *shadow = [NSShadow new];
    [NSColor.whiteColor setFill];
    shadow.shadowColor = [NSColor colorWithWhite:0 alpha:0.08];
    shadow.shadowBlurRadius = 2;
    shadow.shadowOffset = NSMakeSize(0, -1);
    [shadow set];
    [[NSBezierPath bezierPathWithRoundedRect:_mainRect xRadius:8 yRadius:8] fill];
    shadow.shadowColor = [NSColor colorWithWhite:0 alpha:0.16];
    shadow.shadowBlurRadius = 6;
    shadow.shadowOffset = NSMakeSize(0, -4);
    [shadow set];
    if (!NSIsEmptyRect(_optionsRect)) {
        NSBezierPath *options = [NSBezierPath bezierPathWithRoundedRect:_optionsRect xRadius:8 yRadius:8];
        BOOL below = NSMinY(_optionsRect) > NSMinY(_mainRect);
        CGFloat edge = below ? NSMinY(_optionsRect) : NSMaxY(_optionsRect);
        line(options, _pointer - 6, edge, _pointer, edge + (below ? -6 : 6));
        [options lineToPoint:NSMakePoint(_pointer + 6, edge)];
        [options closePath];
        [options fill];
    }
    [NSGraphicsContext restoreGraphicsState];
    [RSColor(0xdee0e3) setFill];
    NSRectFill(NSMakeRect(_divider, NSMinY(_mainRect) + 10, 1, 20));
    if (_optionDivider)
        NSRectFill(NSMakeRect(_optionDivider, NSMinY(_optionsRect) + 10, 1, 20));
    if (_sizeOpen) {
        [NSGraphicsContext saveGraphicsState];
        [shadow set];
        [NSColor.whiteColor setFill];
        [[NSBezierPath bezierPathWithRoundedRect:_menuRect xRadius:7 yRadius:7] fill];
        [NSGraphicsContext restoreGraphicsState];
    }
}
@end

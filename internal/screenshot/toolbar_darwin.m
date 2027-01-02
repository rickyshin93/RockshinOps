#import "shot.h"

static NSColor *blue(void) { return RSColor(0x3370ff); }
static NSColor *ink(void) { return RSColor(0x2b3039); }

static void line(NSBezierPath *path, CGFloat x, CGFloat y, CGFloat x2, CGFloat y2) {
    [path moveToPoint:NSMakePoint(x, y)];
    [path lineToPoint:NSMakePoint(x2, y2)];
}

static void glyph(NSInteger tool) {
    NSBezierPath *p = [NSBezierPath bezierPath];
    p.lineWidth = 1.65;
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
        [p appendBezierPathWithRoundedRect:NSMakeRect(2.5, 2.5, 15, 15) xRadius:0.7 yRadius:0.7];
        break;
    case RSOval:
        [p appendBezierPathWithOvalInRect:NSMakeRect(1.7, 1.7, 16.6, 16.6)];
        break;
    case RSLine:
    case RSArrow:
        line(p, 3, 17, 17, 3);
        if (tool == RSArrow) {
            line(p, 8, 3, 17, 3);
            [p lineToPoint:NSMakePoint(17, 12)];
        }
        break;
    case RSEditScroll:
        line(p, 3, 13.5, 3.5, 10);
        [p lineToPoint:NSMakePoint(12, 1.5)];
        [p lineToPoint:NSMakePoint(15.5, 5)];
        [p lineToPoint:NSMakePoint(7, 13)];
        [p closePath];
        line(p, 10, 4, 13, 7);
        line(p, 3, 17, 18, 17);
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
    case RSBlur:
        [p appendBezierPathWithRoundedRect:NSMakeRect(2.5, 2.5, 15, 15) xRadius:0.8 yRadius:0.8];
        if (tool == RSMosaic) {
            for (NSInteger i = 0; i < 9; i++)
                if (!(i % 2))
                    [NSBezierPath fillRect:NSMakeRect(5.5 + 3 * (i % 3), 5.5 + 3 * (i / 3), 3, 3)];
        } else {
            NSBezierPath *spot = [NSBezierPath bezierPathWithOvalInRect:NSMakeRect(5.8, 5.8, 8.4, 8.4)];
            spot.lineWidth = 1.2;
            [spot stroke];
            [NSGraphicsContext saveGraphicsState];
            [spot addClip];
            NSBezierPath *stripes = [NSBezierPath bezierPath];
            for (int i = -4; i <= 4; i += 4)
                line(stripes, 5 + i, 15, 15 + i, 5);
            [stripes stroke];
            [NSGraphicsContext restoreGraphicsState];
        }
        break;
    case RSWatermark:
        line(p, 3, 5, 5, 3);
        line(p, 3, 11, 11, 3);
        line(p, 3, 17, 17, 3);
        line(p, 9, 17, 17, 9);
        line(p, 15, 17, 17, 15);
        break;
    case RSText:
        line(p, 2.5, 6, 2.5, 2.5);
        [p lineToPoint:NSMakePoint(17.5, 2.5)];
        [p lineToPoint:NSMakePoint(17.5, 6)];
        line(p, 10, 3, 10, 17.5);
        line(p, 6.5, 17.5, 13.5, 17.5);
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
        line(p, 5.5, 2, 14.5, 2);
        line(p, 7, 2, 7, 7);
        [p lineToPoint:NSMakePoint(3.5, 12)];
        [p lineToPoint:NSMakePoint(16.5, 12)];
        [p lineToPoint:NSMakePoint(13, 7)];
        [p lineToPoint:NSMakePoint(13, 2)];
        line(p, 10, 12, 10, 18.5);
        break;
    case RSTranslate:
        line(p, 7.5, 12.5, 10, 7);
        [p lineToPoint:NSMakePoint(12.5, 12.5)];
        line(p, 8.5, 11, 11.5, 11);
        for (int i = 0; i < 2; i++) {
            NSBezierPath *arc = [NSBezierPath bezierPath];
            [arc moveToPoint:NSMakePoint(2.6, 7)];
            [arc curveToPoint:NSMakePoint(17.4, 8)
                controlPoint1:NSMakePoint(5, 0) controlPoint2:NSMakePoint(15, 0)];
            line(arc, 15.8, 8, 19, 8);
            [arc lineToPoint:NSMakePoint(17.4, 10)];
            [arc closePath];
            if (i) {
                NSAffineTransform *flip = [NSAffineTransform transform];
                [flip translateXBy:20 yBy:20];
                [flip scaleBy:-1];
                [arc transformUsingAffineTransform:flip];
            }
            [p appendBezierPath:arc];
        }
        break;
    case RSLanguages:
        p.lineWidth = 1.35;
        line(p, 8, 9, 10, 11);
        [p lineToPoint:NSMakePoint(12, 9)];
        break;
    case RSQR:
        for (int i = 0; i < 3; i++) {
            CGFloat x = i == 1 ? 13 : 3, y = i == 2 ? 13 : 3;
            [p appendBezierPathWithRect:NSMakeRect(x, y, i ? 4 : 7, i ? 4 : 7)];
        }
        [NSBezierPath fillRect:NSMakeRect(5.5, 5.5, 2, 2)];
        line(p, 10, 17, 10, 13);
        [p lineToPoint:NSMakePoint(13, 13)];
        line(p, 13, 17, 17, 17);
        [p lineToPoint:NSMakePoint(17, 13)];
        line(p, 13, 10, 17, 10);
        break;
    case RSScroll:
        p.lineWidth = 1.45;
        for (int x = 2; x <= 18; x += 16) {
            line(p, x, 2, x, 5);
            line(p, x, 15, x, 18);
            for (int y = 7; y <= 13; y += 3)
                [NSBezierPath fillRect:NSMakeRect(x - 0.65, y - 0.65, 1.3, 1.3)];
        }
        line(p, 2, 2, 18, 2);
        line(p, 2, 18, 18, 18);
        line(p, 5.7, 5.5, 11.8, 11.6);
        line(p, 14.3, 5.5, 8.2, 11.6);
        [p appendBezierPathWithOvalInRect:NSMakeRect(5, 11, 3.5, 3.5)];
        [p appendBezierPathWithOvalInRect:NSMakeRect(11.5, 11, 3.5, 3.5)];
        break;
    case RSOCR:
        p.lineWidth = 1.55;
        for (CGFloat i = 3; i <= 18; i += 15) {
            for (CGFloat j = 2.5; j <= 17.5; j += 15) {
                line(p, i + (i == 3 ? 3.5 : -3.5), j, i, j);
                [p lineToPoint:NSMakePoint(i, j + (j == 2.5 ? 3 : -3))];
            }
        }
        line(p, 7, 6.5, 14, 6.5);
        line(p, 7, 10, 14, 10);
        line(p, 7, 13.5, 10, 13.5);
        break;
    case RSUndo:
    case RSRedo: {
        CGFloat s = tool == RSUndo ? 1 : -1;
        line(p, 10 - 4 * s, 3.5, 10 - 7 * s, 6.5);
        [p lineToPoint:NSMakePoint(10 - 4 * s, 9.5)];
        line(p, 10 - 7 * s, 6.5, 10 + 3 * s, 6.5);
        [p curveToPoint:NSMakePoint(10 + 3 * s, 16.5)
            controlPoint1:NSMakePoint(10 + 10 * s, 6)
            controlPoint2:NSMakePoint(10 + 10 * s, 16.5)];
        [p lineToPoint:NSMakePoint(10 - 2 * s, 16.5)];
        break;
    }
    case RSSave:
        line(p, 10, 3, 10, 13);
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
        line(p, 3, 11, 8, 16.5);
        [p lineToPoint:NSMakePoint(19, 4)];
        break;
    default:
        break;
    }
    [p stroke];
}

typedef NS_ENUM(NSInteger, RSOption) { RSToolButton, RSWeight, RSColorChoice, RSMode, RSSizeMenu, RSSizeItem };

@interface RSMarkupButton ()
@property(nonatomic) RSOption kind;
@property(nonatomic) BOOL hovered;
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
    CGFloat tileWidth = MIN(28, NSWidth(r) - 1);
    NSRect tile = NSMakeRect(x - tileWidth / 2, y - 14, tileWidth, 28);
    NSColor *tint = !self.enabled ? RSColor(0xbbbfc6) : _chosen ? blue() : ink();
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
    [translate translateXBy:x - 10 yBy:y - 10];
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
        if (self.enabled && !_monochrome) {
            if (self.tag == RSMore)
                tint = RSColor(0x5f6267);
            if (self.tag == RSCancel)
                tint = RSColor(0xff4d4f);
            if (self.tag == RSCopy)
                tint = RSColor(0x32ab45);
        }
        [tint set];
        glyph(self.tag);
    }
    [NSGraphicsContext restoreGraphicsState];
}
@end

static RSMarkupButton *markupButton(NSRect frame, NSInteger tag, NSString *title, id target, SEL action) {
    RSMarkupButton *button = [[RSMarkupButton alloc] initWithFrame:frame];
    button.tag = tag;
    button.bordered = NO;
    button.title = @"";
    button.target = target;
    button.action = action;
    button.toolTip = button.accessibilityLabel = title;
    [button addTrackingArea:[[NSTrackingArea alloc] initWithRect:NSZeroRect
        options:NSTrackingActiveAlways | NSTrackingMouseEnteredAndExited | NSTrackingInVisibleRect
        owner:button userInfo:nil]];
    return button;
}

RSMarkupButton *RSScrollButton(RSTool tool, NSString *label, id target, SEL action) {
    return markupButton(NSZeroRect, tool, label, target, action);
}

@interface RSToolbar ()
@property(nonatomic, weak) RSCanvas *canvas;
@property(nonatomic, strong) RSEdit *style;
@property(nonatomic) NSRect crop, mainRect, optionsRect, menuRect;
@property(nonatomic) NSPoint grab, origin;
@property(nonatomic) BOOL manual, dragging, moved, more, sizeOpen, undo, redo;
@property(nonatomic) CGFloat pointer, firstDivider, divider, optionDivider;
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
    _firstDivider += dx;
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
    if (!b || b.kind != kind || b.tag != tag || ![b.accessibilityLabel isEqual:title]) {
        RSMarkupButton *old = b;
        b = markupButton(frame, tag, title, self, @selector(choose:));
        b.kind = kind;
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
        @"选择区域", @"矩形", @"椭圆", @"直线", @"箭头", @"画笔",
        @"马赛克", @"模糊", @"文字", @"标签", @"荧光笔",
        @"水印", @"序号", @"撤销", @"重做", @"识别文字",
        @"贴图", @"保存", @"完成并复制", @"取消", @"拖动工具栏，单击查看更多工具",
        @"翻译截图", @"选择翻译语言", @"识别二维码", @"滚动截图"
    ];
    NSString *title = _canvas.labels[keys[t]];
    NSDictionary *shortcuts =
        @{@(RSUndo) : @"⌘Z", @(RSRedo) : @"⇧⌘Z", @(RSSave) : @"⌘S", @(RSCancel) : @"Esc", @(RSCopy) : @"↩"};
    if (t == RSScroll && _undo)
        title = _canvas.labels[@"请在标注前滚动截图"];
    if (title && shortcuts[@(t)])
        title = [NSString stringWithFormat:@"%@  %@", title, shortcuts[@(t)]];
    BOOL chosen = t == RSMore ? _more : (_style.tool == t && t != RSSelect);
    RSMarkupButton *b = [self button:RSToolButton
                                 tag:t
                                  at:NSMakePoint(x, y)
                                size:NSMakeSize(width, 34)
                               label:title
                              chosen:chosen];
    if (t == RSQR)
        b.enabled = _canvas.qrText.length > 0;
    if (t == RSScroll)
        b.enabled = !_undo;
    if (t == RSUndo)
        b.enabled = _undo;
    if (t == RSRedo)
        b.enabled = _redo;
    NSString *symbol = @{
        @(RSSelect) : @"arrow.up.left.and.arrow.down.right",
        @(RSStep) : @"1.circle"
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
- (void)updateQRButton:(NSString *)reason {
    for (RSMarkupButton *b in self.subviews) {
        if (b.kind != RSToolButton || b.tag != RSQR)
            continue;
        b.enabled = _canvas.qrText.length > 0;
        b.accessibilityHelp = reason;
        b.toolTip = reason ? [NSString stringWithFormat:@"%@ · %@", b.accessibilityLabel, reason] : b.accessibilityLabel;
        return;
    }
}
- (void)selectLanguage:(NSMenuItem *)item {
    if (!self.window)
        return;
    _canvas.translationTarget = item.representedObject;
    [_canvas performTool:RSTranslate];
}
- (NSMenu *)languageMenu {
    NSArray *titles = @[@"自动选择目标语言", @"简体中文", @"繁体中文", @"英语", @"日语", @"韩语", @"法语", @"德语", @"西班牙语"];
    NSArray *codes = @[@"", @"zh-Hans", @"zh-Hant", @"en", @"ja", @"ko", @"fr", @"de", @"es"];
    NSMenu *menu = [NSMenu new];
    for (NSUInteger i = 0; i < titles.count; i++) {
        NSMenuItem *option = [menu addItemWithTitle:_canvas.labels[titles[i]] action:@selector(selectLanguage:)
                                      keyEquivalent:@""];
        option.target = self;
        option.representedObject = i ? codes[i] : nil;
        option.state = [(_canvas.translationTarget ?: @"") isEqual:codes[i]] ? NSControlStateValueOn : NSControlStateValueOff;
        if (i == 0)
            [menu addItem:NSMenuItem.separatorItem];
    }
    return menu;
}
- (void)choose:(RSMarkupButton *)button {
    NSInteger value = button.tag;
    switch (button.kind) {
    case RSToolButton:
        if (value == RSMore)
            [self toggleMore];
        else if (value == RSLanguages)
            [self.languageMenu popUpMenuPositioningItem:nil atLocation:NSMakePoint(0, NSHeight(button.bounds)) inView:button];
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
    CGFloat optionWidth = _more ? 160 : tool == RSSelect ? 0 : mosaic ? 174 : text ? 314 : 289;
    CGFloat w = NSWidth(self.bounds), h = NSHeight(self.bounds);
    // 19 tools, a split translation button, two group gaps and room for the grip.
    CGFloat step = MIN(40, floor((w - 101) / 19)), width = step * 19 + 85;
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
    _grip = [self toolButton:RSMore x:pos.x + 20.5 y:y width:24];
    RSTool tools[] = {RSRect, RSOval, RSLine, RSArrow, RSBrush, RSText, RSTag,
                      RSMosaic, RSBlur, RSWatermark, RSPin, RSTranslate, RSOCR, RSQR, RSScroll,
                      RSUndo, RSSave, RSCancel, RSCopy};
    CGFloat left = pos.x + 35;
    _pointer = NSMidX(_grip.frame);
    for (NSUInteger i = 0; i < sizeof(tools) / sizeof(tools[0]); i++) {
        RSTool item = tools[i];
        if (item == RSMosaic || item == RSUndo) {
            if (item == RSMosaic)
                _firstDivider = left + 6.5;
            else
                _divider = left + 6.5;
            left += 14;
        }
        CGFloat cx = left + step / 2;
        CGFloat translationWidth = MIN(24, step);
        [self toolButton:item x:cx y:y width:item == RSTranslate ? translationWidth : step];
        if (!_more && item == tool)
            _pointer = cx;
        left += step;
        if (item == RSTranslate) {
            [self toolButton:RSLanguages x:cx + translationWidth / 2 + 6.5 y:y width:13];
            left += 14;
        }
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
        RSTool extra[] = {RSSelect, RSHighlight, RSStep, RSRedo};
        for (int i = 0; i < 4; i++)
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
    shadow.shadowColor = [NSColor colorWithWhite:0 alpha:0.14];
    shadow.shadowBlurRadius = 9;
    shadow.shadowOffset = NSMakeSize(0, -4);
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
    NSRectFill(NSMakeRect(_firstDivider, NSMinY(_mainRect) + 12, 1, 16));
    NSRectFill(NSMakeRect(_divider, NSMinY(_mainRect) + 12, 1, 16));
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

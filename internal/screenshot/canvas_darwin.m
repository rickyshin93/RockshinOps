#import "shot.h"

static __weak RSCanvas *selection;
static __weak RSCanvas *hover;

static NSEventModifierFlags modifiers(NSEvent *event) {
    return event.modifierFlags & (NSEventModifierFlagCommand | NSEventModifierFlagShift | NSEventModifierFlagControl |
                                  NSEventModifierFlagOption);
}

BOOL RSMatchesCommand(NSEvent *event, NSString *key, BOOL shift) {
    NSEventModifierFlags flags = NSEventModifierFlagCommand | (shift ? NSEventModifierFlagShift : 0);
    return modifiers(event) == flags && [event.charactersIgnoringModifiers.lowercaseString isEqual:key];
}

@implementation RSOverlay
- (BOOL)canBecomeKeyWindow {
    return YES;
}
- (NSRect)constrainFrameRect:(NSRect)frame toScreen:(NSScreen *)screen {
    return frame;
}
- (BOOL)routeCaptureKey:(NSEvent *)event {
    if (event.type == NSEventTypeFlagsChanged)
        return !selection && [hover handleKey:event];
    if (event.type != NSEventTypeKeyDown)
        return NO;
    RSCanvas *canvas = selection ?: hover ?: (RSCanvas *)self.contentView;
    NSResponder *input = canvas.window.firstResponder;
    if ([input isKindOfClass:NSTextView.class]) {
        if (RSMatchesCommand(event, @"s", NO) && ![(NSTextView *)input hasMarkedText])
            return [input performKeyEquivalent:event] || [canvas handleKey:event];
        if (canvas.window == self)
            return NO;
        [canvas.window makeKeyWindow];
        if (![input performKeyEquivalent:event])
            [input keyDown:event];
        return YES;
    }
    return [canvas handleKey:event];
}
- (BOOL)performKeyEquivalent:(NSEvent *)event {
    return [self routeCaptureKey:event] || [super performKeyEquivalent:event];
}
- (void)sendEvent:(NSEvent *)event {
    if (![self routeCaptureKey:event])
        [super sendEvent:event];
}
@end

static NSPoint bound(NSPoint p, NSRect r) {
    return NSMakePoint(fmin(fmax(p.x, NSMinX(r)), NSMaxX(r)), fmin(fmax(p.y, NSMinY(r)), NSMaxY(r)));
}

static NSPoint constrainedEnd(NSPoint start, NSPoint end, NSRect crop, RSTool tool) {
    CGFloat dx = end.x - start.x, dy = end.y - start.y;
    CGFloat side = MAX(fabs(dx), fabs(dy));
    if (tool == RSArrow || tool == RSLine) {
        NSInteger octant = lround(atan2(dy, dx) / M_PI_4);
        CGFloat length = hypot(dx, dy);
        if (octant % 2 == 0) {
            if (octant % 4 == 0)
                return bound(NSMakePoint(start.x + copysign(length, dx), start.y), crop);
            return bound(NSMakePoint(start.x, start.y + copysign(length, dy)), crop);
        }
        side = length * M_SQRT1_2;
    }
    side = MIN(side, dx < 0 ? start.x - NSMinX(crop) : NSMaxX(crop) - start.x);
    side = MIN(side, dy < 0 ? start.y - NSMinY(crop) : NSMaxY(crop) - start.y);
    return NSMakePoint(start.x + copysign(side, dx), start.y + copysign(side, dy));
}

static NSPoint anchor(NSRect r, NSInteger index) {
    return NSMakePoint(NSMinX(r) + NSWidth(r) * (index % 3) / 2, NSMinY(r) + NSHeight(r) * (index / 3) / 2);
}

static void pill(NSString *text, NSPoint point, NSRect bounds) {
    NSDictionary *attrs = @{
        NSFontAttributeName : [NSFont monospacedDigitSystemFontOfSize:12 weight:NSFontWeightMedium],
        NSForegroundColorAttributeName : RSColor(0x1f2329)
    };
    NSSize size = [text sizeWithAttributes:attrs];
    NSRect rect = NSMakeRect(point.x, point.y, size.width + 16, size.height + 8);
    rect.origin.x = MAX(4, MIN(rect.origin.x, NSWidth(bounds) - NSWidth(rect) - 4));
    rect.origin.y = MAX(4, MIN(rect.origin.y, NSHeight(bounds) - NSHeight(rect) - 4));
    [NSColor.whiteColor setFill];
    [[NSBezierPath bezierPathWithRoundedRect:rect xRadius:3 yRadius:3] fill];
    [text drawAtPoint:NSMakePoint(rect.origin.x + 8, rect.origin.y + 4) withAttributes:attrs];
}

@interface RSCanvas () <NSTextViewDelegate>
@property(nonatomic) NSRect crop, original;
@property(nonatomic) NSPoint start, cursor, textAnchor;
@property(nonatomic, strong) RSEdit *style, *textEdit;
@property(nonatomic, strong) NSMutableDictionary<NSNumber *, RSEdit *> *styles;
@property(nonatomic) NSInteger handle;
@property(nonatomic) BOOL dragging;
@property(nonatomic, strong) RSEdit *liveEdit;
@property(nonatomic, strong) NSMutableArray<RSEdit *> *edits;
@property(nonatomic, strong) NSUndoManager *history;
@property(nonatomic, strong) RSLayer *composite;
@property(nonatomic, strong) RSToolbar *toolbar;
@property(nonatomic, strong) NSView *modes;
@property(nonatomic, strong) RSLoupe *loupe;
@property(nonatomic) BOOL extract;
@property(nonatomic, strong) NSTextView *editor;
@property(nonatomic, strong) RSOCRCard *preview;

@property(nonatomic, strong) NSProgress *outputWork, *qrWork;
@property(nonatomic, copy) NSString *qrText;
@property(nonatomic, strong) NSView *translationView;
@property(nonatomic, strong) RSScrollSession *scrollSession;
@end

@implementation RSCanvas
- (instancetype)initWithFrame:(NSRect)frame {
    if ((self = [super initWithFrame:frame])) {
        self.appearance = [NSAppearance appearanceNamed:NSAppearanceNameAqua];
        _styles = [NSMutableDictionary dictionary];
        [self selectTool:RSSelect];
        _edits = [NSMutableArray array];
        _history = [NSUndoManager new];
        _history.groupsByEvent = NO;
        [self addTrackingArea:[[NSTrackingArea alloc]
                                  initWithRect:NSZeroRect
                                       options:NSTrackingInVisibleRect | NSTrackingMouseEnteredAndExited |
                                               NSTrackingMouseMoved | NSTrackingActiveAlways
                                         owner:self
                                      userInfo:nil]];
    }
    return self;
}
- (BOOL)isFlipped {
    return YES;
}
- (BOOL)busy {
    return _outputWork != nil || _scrollSession != nil;
}
- (BOOL)acceptsFirstResponder {
    return YES;
}
- (BOOL)acceptsFirstMouse:(NSEvent *)event {
    return YES;
}
- (void)resetCursorRects {
    [self addCursorRect:self.bounds cursor:NSCursor.crosshairCursor];
    if (_preview || self.busy || selection != self || NSIsEmptyRect(_crop))
        return;
    if (_style.tool == RSSelect)
        [self addCursorRect:_crop cursor:NSCursor.openHandCursor];
    if (_style.tool == RSText || _style.tool == RSTag)
        [self addCursorRect:_crop cursor:NSCursor.IBeamCursor];
    for (int i = 0; _style.tool == RSSelect && i < 9; i++) {
        if (i == 4)
            continue;
        NSPoint p = anchor(_crop, i);
        NSCursor *cursor = i % 3 == 1   ? NSCursor.resizeUpDownCursor
                           : i / 3 == 1 ? NSCursor.resizeLeftRightCursor
                                        : NSCursor.crosshairCursor;
        [self addCursorRect:NSMakeRect(p.x - 6, p.y - 6, 12, 12) cursor:cursor];
    }
}
- (void)viewWillMoveToWindow:(NSWindow *)window {
    if (!window) {
        if (selection == self)
            selection = nil;
        if (hover == self)
            hover = nil;
        [self invalidateQR];
        [_scrollSession stop];
        _scrollSession = nil;
        [_translationView removeFromSuperview];
        _translationView = nil;
        [_outputWork cancel];
        _outputWork = nil;
        [_loupe removeFromSuperview];
        _loupe = nil;
        self.frameImage = nil;
        _composite = nil;
        [_edits removeAllObjects];
        [_history removeAllActions];
    }
    [super viewWillMoveToWindow:window];
}

- (void)drawRect:(NSRect)dirty {
    if (!_frameImage)
        return;
    NSRect crop = _crop;
    if (_scrollSession) {
        CGContextClearRect(NSGraphicsContext.currentContext.CGContext, self.bounds);
        NSBezierPath *shade = [NSBezierPath bezierPathWithRect:self.bounds];
        shade.windingRule = NSWindingRuleEvenOdd;
        [shade appendBezierPathWithRect:crop];
        [[NSColor colorWithWhite:0 alpha:0.5] setFill];
        [shade fill];
        [RSColor(0x3370ff) set];
        NSFrameRectWithWidth(NSInsetRect(crop, -1, -1), 1);
        return;
    }
    BOOL inside = NSContainsRect(crop, dirty);
    if (!_edits.count || !inside)
        [_frameImage draw];
    if (!inside) {
        NSBezierPath *dim = [NSBezierPath bezierPathWithRect:self.bounds];
        dim.windingRule = NSWindingRuleEvenOdd;
        if (!NSIsEmptyRect(crop))
            [dim appendBezierPathWithRect:crop];
        [[NSColor colorWithWhite:0 alpha:0.5] setFill];
        [dim fill];
    }
    if (!NSIsEmptyRect(crop)) {
        [NSGraphicsContext saveGraphicsState];
        NSRectClip(crop);
        if (_edits.count && !_composite)
            _composite = [[RSLayer alloc] initWithFrame:_frameImage edits:_edits];
        RSBitmap *base = _edits.count ? _composite.image : _frameImage;
        BOOL rendered = base != nil;
        if (_composite)
            [base draw];
        else if (!base) {
            [NSColor.blackColor setFill];
            NSRectFill(crop);
        }
        if (rendered && _liveEdit)
            rendered = [_liveEdit drawOn:base];
        if (_editor) {
            if (_textEdit.tool == RSTag)
                [_textEdit drawTag];
            if (_textEdit.tool == RSWatermark) {
                if (_textEdit.text.length)
                    [_textEdit drawOn:_frameImage];
                [NSColor.whiteColor setFill];
                NSRectFill(NSInsetRect(_editor.frame, -10, -8));
                if (!_editor.string.length) {
                    [_labels[@"输入水印文字"] drawAtPoint:NSMakePoint(NSMinX(_editor.frame) + 3, NSMinY(_editor.frame))
                                           withAttributes:@{
                                               NSFontAttributeName : _editor.font,
                                               NSForegroundColorAttributeName : RSColor(0x8f959e)
                                           }];
                }
            }
            NSRect focus = NSInsetRect(_editor.frame, -12, -10);
            if (_textEdit.tool == RSTag)
                focus = NSInsetRect(NSUnionRect(focus, NSMakeRect(_textEdit.from.x - 4, _textEdit.from.y - 4, 8, 8)),
                                    -10, -10);
            [RSColor(0x3370ff) setStroke];
            NSBezierPath *outline = [NSBezierPath bezierPathWithRoundedRect:focus xRadius:4 yRadius:4];
            outline.lineWidth = 1.5;
            [outline stroke];
        }
        if (!rendered)
            pill(_labels[@"截图失败，请重试"], crop.origin, self.bounds);
        [NSGraphicsContext restoreGraphicsState];
        [RSColor(0x4580ff) set];
        NSFrameRectWithWidth(crop, 1);
        if (selection == self && !self.busy && (_preview || _style.tool == RSSelect) && !_dragging) {
            for (NSInteger i = 0; i < 9; i++) {
                if (i == 4)
                    continue;
                NSPoint p = anchor(crop, i);
                NSRect dot = NSMakeRect(p.x - 3.5, p.y - 3.5, 7, 7);
                NSBezierPath *knob = [NSBezierPath bezierPathWithOvalInRect:dot];
                [RSColor(0x3370ff) setFill];
                [knob fill];
                [NSColor.whiteColor setStroke];
                [knob stroke];
            }
        }
        NSRect pixels = [_frameImage pixels:crop];
        NSString *label = [NSString stringWithFormat:@"%.0f x %.0f", NSWidth(pixels), NSHeight(pixels)];
        pill(label, NSMakePoint(crop.origin.x - 2, crop.origin.y - 38), self.bounds);
    }
    if (self.busy) {
        pill(_outputWork.localizedDescription, NSMakePoint(NSMidX(crop) - 50, NSMidY(crop)), self.bounds);
    } else if (!selection && hover == self) {
        pill(_labels[_extract ? @"框选区域以提取文字" : @"拖动选择区域，或单击选择窗口"],
             NSMakePoint(18, NSHeight(self.bounds) - 50), self.bounds);
    }
}

- (void)showLoupe {
    if (!_loupe) {
        _loupe = [RSLoupe new];
        [self addSubview:_loupe];
    }
    _loupe.hidden = NO;
    [_loupe follow:_cursor avoiding:_modes.superview ? _modes.frame : NSZeroRect];
}

- (void)buildModes {
    CGFloat w = 0;
    _modes = [NSView new];
    _modes.wantsLayer = YES;
    _modes.layer.backgroundColor = NSColor.whiteColor.CGColor;
    _modes.layer.cornerRadius = 9;
    for (int i = 0; i < 2; i++) {
        NSString *label = _labels[i ? @"提取文字" : @"截图"];
        NSButton *button = [NSButton buttonWithTitle:label target:self action:@selector(switchMode:)];
        button.tag = i;
        button.bordered = NO;
        button.font = [NSFont systemFontOfSize:14 weight:NSFontWeightMedium];
        button.imagePosition = NSImageLeft;
        button.image = [NSImage imageWithSystemSymbolName:i ? @"text.viewfinder" : @"crop"
                                 accessibilityDescription:label];
        button.wantsLayer = YES;
        button.layer.cornerRadius = 5;
        CGFloat width = ceil(button.fittingSize.width) + 30;
        button.frame = NSMakeRect(w + 6, 6, width, 30);
        [_modes addSubview:button];
        w += width;
    }
    _modes.frame = NSMakeRect(round((NSWidth(self.bounds) - w - 12) / 2), 32, w + 12, 42);
}
- (void)showModes {
    if (!_modes)
        [self buildModes];
    for (NSButton *button in _modes.subviews) {
        BOOL selected = _extract == button.tag;
        button.contentTintColor = RSColor(selected ? 0x3370ff : 0x1f2329);
        button.layer.backgroundColor = selected ? RSColor(0xe1eaff).CGColor : NULL;
        button.accessibilityValue = @(selected);
    }
    if (!_modes.superview)
        [self addSubview:_modes];
}
- (void)switchMode:(NSButton *)button {
    if (_extract == button.tag)
        return;
    _extract = button.tag == 1;
    [self showModes];
    self.needsDisplay = YES;
}
- (void)track:(NSPoint)point {
    if (selection)
        return;
    BOOL entered = hover != self || !_modes.superview;
    NSRect crop = _crop;
    BOOL hex = hover.loupe.hex;
    if (hover != self) {
        hover.loupe.hidden = YES;
        _extract = hover.extract;
        hover.extract = NO;
        [hover.modes removeFromSuperview];
        hover.crop = NSZeroRect;
        hover.needsDisplay = YES;
        hover = self;
    }
    if (!_modes.superview)
        [self showModes];
    _cursor = point;
    _crop = RSSnap(_windows, self.window.frame, point, _primaryTop);
    [self showLoupe];
    if (entered)
        _loupe.hex = hex;
    if (entered)
        self.needsDisplay = YES;
    else
        [self invalidateCropFrom:crop];
}
- (NSPoint)point:(NSEvent *)event {
    return bound([self convertPoint:event.locationInWindow fromView:nil], self.bounds);
}
- (void)mouseMoved:(NSEvent *)event {
    [self track:[self point:event]];
}
- (void)mouseEntered:(NSEvent *)event {
    [self mouseMoved:event];
}
- (void)rightMouseDown:(NSEvent *)event {
    goShotEnd(_owner);
}
- (void)focusSelection {
    if (selection == self && self.window.keyWindow && self.window.firstResponder == self)
        return;
    if (selection != self)
        [selection resetSelection];
    if (hover != self) {
        hover.loupe.hidden = YES;
        hover.crop = NSZeroRect;
        hover.needsDisplay = YES;
        hover = self;
    }
    [_modes removeFromSuperview];
    _loupe.hidden = YES;
    selection = self;
    [self.window makeKeyWindow];
    [self.window makeFirstResponder:self];
}

- (void)resetSelection {
    [self finishText];
    [self clearPreview];
    [self invalidateQR];
    // Each display keeps its edits until teardown. Only the active one needs a preview bitmap.
    _composite = nil;
    [self selectTool:RSSelect];
    [_toolbar resetPosition];
    _crop = NSZeroRect;
    _toolbar.hidden = YES;
    self.needsDisplay = YES;
}

- (void)mouseDown:(NSEvent *)event {
    if (selection.busy) {
        if (selection != self)
            [selection.window makeKeyWindow];
        return;
    }
    if (selection.preview) {
        [selection clearPreview];
        return;
    }
    if ([selection.toolbar dismissMenu])
        return;
    NSPoint point = [self point:event];
    if (selection.style.tool != RSSelect && (selection != self || !NSPointInRect(point, _crop))) {
        if (selection.editor) {
            [selection finishText];
            [selection layoutToolbar];
        }
        return;
    }
    [self invalidateQR];
    _start = _cursor = point;
    if (_textEdit.tool == RSTag && [self hitTag:_textEdit]) {
        if ([self canFlip:_textEdit]) {
            _textEdit.reversed = !_textEdit.reversed;
            [self fitEditor];
        }
        return;
    }
    [self finishText];
    _original = _crop;
    BOOL selected = selection == self;
    if (!selected)
        [self track:_start];
    [self focusSelection];
    _handle = -1;
    if (selected) {
        for (NSInteger i = 0; _style.tool == RSSelect && i < 9; i++) {
            if (i == 4)
                continue;
            NSPoint p = anchor(_crop, i);
            if (fabs(p.x - _start.x) < 6 && fabs(p.y - _start.y) < 6) {
                _handle = i;
                break;
            }
        }
        if (_handle < 0 && NSPointInRect(_start, _crop)) {
            RSTool tool = _style.tool;
            if ((tool == RSSelect || tool == RSTag) && [self flipTagAtStart])
                return;
            if (tool == RSSelect) {
                if (event.clickCount == 2) {
                    [self performTool:RSCopy];
                    return;
                }
                _handle = 4;
            } else if (tool == RSText || tool == RSTag || tool == RSWatermark) {
                [self beginText];
                return;
            } else {
                _liveEdit = _style.copy;
                _liveEdit.from = _liveEdit.to = _start;
                if (tool == RSBrush || tool == RSHighlight || _style.freehand) {
                    _liveEdit.stroke = [NSBezierPath bezierPath];
                    [_liveEdit.stroke moveToPoint:_start];
                    [_liveEdit.stroke lineToPoint:_start];
                }
                if (tool == RSStep) {
                    NSInteger number = 1;
                    for (RSEdit *item in _edits)
                        if (item.tool == RSStep)
                            number++;
                    _liveEdit.text = @(number).stringValue;
                }
            }
        }
    }
    if (_handle < 0 && !_liveEdit) {
        [self selectTool:RSSelect];
        _crop = RSSnap(_windows, self.window.frame, _start, _primaryTop);
        if (!NSIsEmptyRect(_crop))
            _original = _crop;
    }
    _dragging = YES;
    _toolbar.hidden = !_liveEdit;
    if (_liveEdit)
        [self setNeedsDisplayInRect:NSIntegralRect(_liveEdit.drawingBounds)];
    else {
        [self showLoupe];
        self.needsDisplay = YES;
    }
}

// During a drag only the bands swept by the moving edges and the size label change.
- (void)invalidateCropFrom:(NSRect)before {
    if (NSEqualRects(before, _crop))
        return;
    NSRect outer = NSUnionRect(before, _crop), inner = NSIntersectionRect(before, _crop);
    if (NSIsEmptyRect(inner)) {
        [self setNeedsDisplayInRect:NSInsetRect(outer, -2, -2)];
    } else {
        CGFloat widths[] = {
            [NSMinXEdge] = NSMinX(inner) - NSMinX(outer), [NSMaxXEdge] = NSMaxX(outer) - NSMaxX(inner),
            [NSMinYEdge] = NSMinY(inner) - NSMinY(outer), [NSMaxYEdge] = NSMaxY(outer) - NSMaxY(inner)
        };
        for (NSRectEdge edge = NSMinXEdge; edge <= NSMaxYEdge; edge++) {
            if (!widths[edge])
                continue;
            NSRect strip, rest;
            NSDivideRect(outer, &strip, &rest, widths[edge], edge);
            [self setNeedsDisplayInRect:NSIntegralRect(NSInsetRect(strip, -2, -2))];
        }
    }
    NSRect rects[] = {before, _crop};
    for (NSUInteger i = 0; i < 2; ++i) {
        if (NSIsEmptyRect(rects[i]))
            continue;
        NSPoint p = rects[i].origin;
        [self setNeedsDisplayInRect:NSMakeRect(p.x - 140, p.y - 40, 280, 72)];
    }
}

- (void)mouseDragged:(NSEvent *)event {
    if (!_dragging)
        return;
    NSRect before = _crop;
    _cursor = [self point:event];
    if (_liveEdit) {
        RSTool tool = _liveEdit.tool;
        NSRect previous = _liveEdit.drawingBounds;
        BOOL constrain =
            (event.modifierFlags & NSEventModifierFlagShift) && (tool == RSRect || tool == RSOval || tool == RSArrow || tool == RSLine);
        _liveEdit.to = constrain ? constrainedEnd(_start, _cursor, _crop, tool) : bound(_cursor, _crop);
        [_liveEdit.stroke lineToPoint:_liveEdit.to];
        [self setNeedsDisplayInRect:NSIntegralRect(NSUnionRect(previous, _liveEdit.drawingBounds))];
        return;
    } else if (_handle == 4) {
        _crop.origin = bound(
            NSMakePoint(_original.origin.x + _cursor.x - _start.x, _original.origin.y + _cursor.y - _start.y),
            NSMakeRect(0, 0, NSWidth(self.bounds) - NSWidth(_original), NSHeight(self.bounds) - NSHeight(_original)));
    } else if (_handle >= 0) {
        NSPoint end = _cursor;
        if (_handle % 3 == 1)
            end.x = NSMaxX(_original);
        if (_handle / 3 == 1)
            end.y = NSMaxY(_original);
        NSPoint opposite = anchor(_original, 8 - _handle);
        if (_handle % 3 == 1)
            opposite.x = NSMinX(_original);
        if (_handle / 3 == 1)
            opposite.y = NSMinY(_original);
        _crop = RSBox(opposite, end);
    } else if (!NSIsEmptyRect(_original) && hypot(_cursor.x - _start.x, _cursor.y - _start.y) < 2) {
        _crop = _original;
    } else {
        _crop = RSBox(_start, _cursor);
    }
    [self invalidateCropFrom:before];
    [self showLoupe];
}

- (void)mouseUp:(NSEvent *)event {
    if (!_dragging)
        return;
    if (!NSEqualPoints(_cursor, [self point:event]))
        [self mouseDragged:event];
    _dragging = NO;
    _loupe.hidden = YES;
    if (_liveEdit) {
        BOOL line = _liveEdit.tool == RSArrow || _liveEdit.tool == RSLine;
        BOOL mark = line ? !NSEqualPoints(_liveEdit.from, _liveEdit.to)
                         : !NSIsEmptyRect(RSBox(_liveEdit.from, _liveEdit.to));
        if (_liveEdit.stroke || _liveEdit.tool == RSStep || mark) {
            [self setEdit:_liveEdit atIndex:_edits.count];
        }
        [self setNeedsDisplayInRect:NSIntegralRect(_liveEdit.drawingBounds)];
        _liveEdit = nil;
        [self refreshToolbar];
        return;
    }
    if (NSIsEmptyRect(_crop))
        _crop = _original;
    if (NSIsEmptyRect(_crop)) {
        selection = nil;
        [self track:_cursor];
    }
    if (_extract && !NSIsEmptyRect(_crop)) {
        [self performTool:RSOCR];
        return;
    }
    [self layoutToolbar];
    self.needsDisplay = YES;
}

- (void)selectTool:(RSTool)tool {
    _style = _styles[@(tool)];
    if (!_style) {
        _style = [RSEdit new];
        _style.tool = tool;
        _style.freehand = tool == RSMosaic;
        if (tool == RSHighlight)
            _style.colorIndex = 1;
        if (tool == RSWatermark)
            _style.colorIndex = 4;
        if (tool == RSTag || tool == RSText)
            _style.fontSize = 12;
        _styles[@(tool)] = _style;
    }
}

- (void)setEdit:(RSEdit *)edit atIndex:(NSUInteger)index {
    [self invalidateQR];
    RSEdit *old = index < _edits.count ? _edits[index] : nil;
    if (_composite && (old || ![_composite append:edit]))
        _composite = nil;
    BOOL group = !_history.isUndoing && !_history.isRedoing;
    if (group)
        [_history beginUndoGrouping];
    [_history registerUndoWithTarget:self
                             handler:^(RSCanvas *canvas) {
                                 [canvas setEdit:old atIndex:index];
                             }];
    if (group)
        [_history endUndoGrouping];
    if (edit)
        _edits[index] = edit;
    else
        [_edits removeObjectAtIndex:index];
}

- (BOOL)hitTag:(RSEdit *)tag {
    return NSPointInRect(_start, _crop) && hypot(tag.from.x - _start.x, tag.from.y - _start.y) <= 8;
}

- (BOOL)flipTagAtStart {
    for (NSInteger i = (NSInteger)_edits.count - 1; i >= 0; i--) {
        RSEdit *edit = _edits[i];
        if (edit.tool != RSTag || ![self hitTag:edit])
            continue;
        if ([self canFlip:edit]) {
            RSEdit *flipped = edit.copy;
            flipped.reversed = !edit.reversed;
            [self setEdit:flipped atIndex:i];
            self.needsDisplay = YES;
        }
        [self layoutToolbar];
        return YES;
    }
    return NO;
}

- (BOOL)canFlip:(RSEdit *)tag {
    CGFloat room = tag.reversed ? NSMaxX(_crop) - tag.from.x : tag.from.x - NSMinX(_crop);
    return room >= NSWidth(tag.textFrame) + 38;
}

- (void)beginText {
    _textEdit = _style.copy;
    _textAnchor = _start;
    _textEdit.from = _start;
    if (_style.tool == RSTag)
        _textEdit.reversed = NSMaxX(_crop) - _start.x < 105 && _start.x > NSMidX(_crop);
    if (_style.tool == RSWatermark) {
        _textEdit.from = _crop.origin;
        _textEdit.to = NSMakePoint(NSMaxX(_crop), NSMaxY(_crop));
    }
    _editor = [[NSTextView alloc] initWithFrame:NSMakeRect(0, 0, 80, 32)];
    _editor.richText = NO;
    _editor.allowsUndo = YES;
    _editor.drawsBackground = NO;
    _editor.textContainer.lineFragmentPadding = 0;
    _editor.verticallyResizable = NO;
    _editor.horizontallyResizable = NO;
    _editor.delegate = self;
    [self styleChanged];
    [self addSubview:_editor positioned:NSWindowBelow relativeTo:_toolbar];
    [self.window makeFirstResponder:_editor];
    [self layoutToolbar];
}
- (void)styleChanged {
    if (!_editor)
        return;
    _textEdit.colorIndex = _style.colorIndex;
    _textEdit.fontSize = _style.fontSize;
    _textEdit.opacity = _style.opacity;
    _editor.font = _textEdit.font;
    _editor.textColor = _style.tool == RSTag         ? NSColor.whiteColor
                        : _style.tool == RSWatermark ? RSColor(0x1f2329)
                                                     : _style.color;
    _editor.insertionPointColor = _editor.textColor;
    [self fitEditor];
    [self.window makeFirstResponder:_editor];
}
- (void)textDidChange:(NSNotification *)notification {
    if (notification.object == _editor)
        [self fitEditor];
}
- (void)fitEditor {
    BOOL tag = _textEdit.tool == RSTag, watermark = _textEdit.tool == RSWatermark;
    _textEdit.text = _editor.string;
    CGFloat maxW = NSWidth(_crop), maxH = NSHeight(_crop);
    if (tag) {
        maxW = (_textEdit.reversed ? _textAnchor.x - NSMinX(_crop) : NSMaxX(_crop) - _textAnchor.x) - 38;
        maxH -= 20;
    }
    maxW = MAX(1, maxW);
    _editor.textContainer.widthTracksTextView = NO;
    _editor.textContainer.containerSize = NSMakeSize(maxW, CGFLOAT_MAX);
    [_editor.layoutManager ensureLayoutForTextContainer:_editor.textContainer];
    NSRect used = [_editor.layoutManager usedRectForTextContainer:_editor.textContainer];
    CGFloat w = MIN(maxW, MAX(watermark ? 180 : tag ? 38 : 26, ceil(NSWidth(used)) + 2));
    CGFloat h = MIN(MAX(1, maxH), MAX(ceil([_editor.layoutManager defaultLineHeightForFont:_editor.font]),
                                      ceil(MAX(NSMaxY(used), NSMaxY(_editor.layoutManager.extraLineFragmentRect)))));
    NSRect r;
    if (watermark) {
        r = NSMakeRect(NSMidX(_crop) - w / 2, NSMidY(_crop) - h / 2, w, h);
    } else {
        NSPoint p = _textAnchor;
        if (tag)
            p.y = MIN(MAX(p.y, NSMinY(_crop) + h / 2 + 10), NSMaxY(_crop) - h / 2 - 10);
        else {
            p.x = MIN(p.x, NSMaxX(_crop) - w);
            p.y = MIN(p.y, NSMaxY(_crop) - h);
        }
        _textEdit.from = p;
        _textEdit.to = NSMakePoint(p.x + w, p.y + h);
        r = _textEdit.textFrame;
    }
    _editor.frame = NSIntersectionRect(_crop, r);
    self.needsDisplay = YES;
}
- (void)finishText {
    if (!_editor)
        return;
    NSTextView *view = _editor;
    view.delegate = nil;
    if (view.string.length) {
        [self fitEditor];
        [self setEdit:_textEdit atIndex:_edits.count];
    }
    if (_textEdit.tool == RSWatermark)
        [self selectTool:RSSelect];
    _textEdit = nil;
    _editor = nil;
    [view removeFromSuperview];
    [self.window makeFirstResponder:self];
    self.needsDisplay = YES;
}
- (BOOL)textView:(NSTextView *)view doCommandBySelector:(SEL)selector {
    if ([view hasMarkedText])
        return NO;
    if (selector == @selector(cancelOperation:)) {
        if ([_toolbar dismissMenu])
            return YES;
        view.string = @"";
        [self finishText];
        [self layoutToolbar];
        return YES;
    }
    if (selector == @selector(insertNewline:) && !(NSEvent.modifierFlags & NSEventModifierFlagShift)) {
        [self finishText];
        [self layoutToolbar];
        return YES;
    }
    return NO;
}

- (void)invalidateQR {
    [_qrWork cancel];
    _qrWork = nil;
    _qrText = nil;
    [_toolbar updateQRButton:nil];
}

- (void)checkQR {
    if (_qrWork || _editor || NSIsEmptyRect(_crop) || _toolbar.hidden)
        return;
    NSProgress *work = _qrWork = [NSProgress discreteProgressWithTotalUnitCount:1];
    __weak RSCanvas *weakCanvas = self;
    // Coalesce rapid edits before rendering a possibly large crop.
    dispatch_after(dispatch_time(DISPATCH_TIME_NOW, 200 * NSEC_PER_MSEC), dispatch_get_main_queue(), ^{
        RSCanvas *canvas = weakCanvas;
        if (work.cancelled || !canvas.window)
            return;
        if (canvas.busy || canvas.preview) {
            [canvas invalidateQR];
            return;
        }
        RSBitmap *frame = canvas.frameImage;
        NSRect crop = canvas.crop;
        NSArray *edits = [[NSArray alloc] initWithArray:canvas.edits copyItems:YES];
        dispatch_async(dispatch_get_global_queue(QOS_CLASS_UTILITY, 0), ^{
            @autoreleasepool {
                if (work.cancelled)
                    return;
                RSBitmap *image;
                if (edits.count) {
                    image = RSRender(frame, crop, edits, work);
                } else {
                    CGImageRef region = CGImageCreateWithImageInRect(frame.image, [frame pixels:crop]);
                    image = [[RSBitmap alloc] initWithImage:region size:crop.size];
                    if (region)
                        CGImageRelease(region);
                }
                NSString *failure = image ? nil : @"无法识别二维码";
                NSString *text = image ? RSReadQR(image, work, &failure) : nil;
                dispatch_async(dispatch_get_main_queue(), ^{
                    RSCanvas *current = weakCanvas;
                    if (!current.window || work.cancelled || current.qrWork != work)
                        return;
                    current.qrText = text;
                    [current.toolbar updateQRButton:failure ? current.labels[failure] : nil];
                    work.completedUnitCount = 1;
                });
            }
        });
    });
}

- (void)refreshToolbar {
    [self checkQR];
    [_toolbar updateForCrop:_crop style:_style undo:_history.canUndo || _editor redo:_history.canRedo];
}
- (void)layoutToolbar {
    [self.window invalidateCursorRectsForView:self];
    if (!_toolbar) {
        _toolbar = [[RSToolbar alloc] initWithFrame:self.bounds];
        [self addSubview:_toolbar];
    }
    _toolbar.hidden = NSIsEmptyRect(_crop) || self.busy || _preview || selection != self;
    if (!_toolbar.hidden)
        [self refreshToolbar];
}
- (void)endScroll:(NSString *)error {
    [_scrollSession stop];
    _scrollSession = nil;
    [self layoutToolbar];
    self.needsDisplay = YES;
    if (error)
        RSNotice(_labels[error]);
}

- (void)performTool:(RSTool)tool {
    if (_scrollSession) {
        [_scrollSession finish:tool];
        return;
    }
    if (tool == RSCancel) {
        goShotEnd(_owner);
        return;
    }
    if (self.busy || _dragging)
        return;
    if (_preview) {
        if (tool == RSCopy)
            [self copyText];
        return;
    }
    if (NSIsEmptyRect(_crop))
        return;
    RSTool activeTool = _style.tool;
    BOOL emptyEditor = _editor && !_editor.string.length;
    [self focusSelection];
    [self finishText];
    if (tool <= RSStep) {
        [self selectTool:activeTool == tool ? RSSelect : tool];
        if (_style.tool == RSWatermark) {
            [self beginText];
            return;
        }
    } else if (tool == RSScroll) {
        if (!_edits.count && goShotCanStart(_owner)) {
            [self invalidateQR];
            _toolbar.hidden = YES;
            _scrollSession = [RSScrollSession new];
            [_scrollSession start:self crop:_crop];
        }
        return;
    } else if (tool == RSQR) {
        if (_qrText.length && goShotCanStart(_owner))
            [self showText:_qrText title:_labels[@"识别二维码"]];
        return;
    } else if (tool == RSUndo) {
        if (!emptyEditor)
            [_history undo];
    } else if (tool == RSRedo) {
        [_history redo];
    } else {
        [self output:tool];
        return;
    }
    [self layoutToolbar];
    if (tool > RSStep || activeTool == RSSelect || _style.tool == RSSelect)
        self.needsDisplay = YES;
}
- (BOOL)handleKey:(NSEvent *)event {
    BOOL picking = !selection && hover == self && _loupe && !_loupe.hidden;
    if (event.type == NSEventTypeFlagsChanged) {
        if (picking && (event.keyCode == 56 || event.keyCode == 60) && modifiers(event) == NSEventModifierFlagShift) {
            _loupe.hex = !_loupe.hex;
            return YES;
        }
        return NO;
    }
    if (picking && RSMatchesCommand(event, @"c", NO)) {
        NSString *value = _loupe.colorValue;
        if (value)
            [self copyPlainText:value];
        else
            RSNotice(_labels[@"无法读取色值"]);
        return YES;
    }
    if (!modifiers(event) && event.keyCode == 53) {
        if ([_toolbar dismissMenu])
            return YES;
        if (_preview)
            [self clearPreview];
        else
            [self performTool:RSCancel];
        return YES;
    }
    if (!modifiers(event) && (event.keyCode == 36 || event.keyCode == 76)) {
        [self performTool:!selection && _extract ? RSOCR : RSCopy];
        return YES;
    }
    if (RSMatchesCommand(event, @"z", NO))
        [self performTool:RSUndo];
    else if (RSMatchesCommand(event, @"z", YES))
        [self performTool:RSRedo];
    else if (RSMatchesCommand(event, @"c", NO))
        [self performTool:RSCopy];
    else if (RSMatchesCommand(event, @"s", NO))
        [self performTool:RSSave];
    else
        return NO;
    return YES;
}

- (void)finishOutput:(NSString *)error {
    _outputWork = nil;
    self.needsDisplay = YES;
    if (error) {
        [self layoutToolbar];
        RSNotice(error);
    } else
        goShotEnd(_owner);
}

- (void)output:(RSTool)tool {
    if (!goShotCanStart(_owner))
        return;
    __block RSBitmap *frame = _frameImage;
    NSRect crop = _crop, pixels = [frame pixels:crop];
    if (NSIsEmptyRect(pixels))
        return;
    uint64_t pin = 0;
    if (tool == RSPin) {
        pin = goShotReserve(_owner, (int64_t)pixels.size.width * 4, (int64_t)pixels.size.height);
        if (!pin) {
            RSNotice(_labels[@"已达到贴图数量或内存上限"]);
            return;
        }
    }
    NSProgress *work = [NSProgress discreteProgressWithTotalUnitCount:1];
    BOOL recognize = tool == RSOCR || tool == RSTranslate;
    work.localizedDescription = _labels[recognize ? @"正在识别文字…" : @"正在处理…"];
    [self invalidateQR];
    _outputWork = work;
    _extract = NO;
    _toolbar.hidden = YES;
    self.needsDisplay = YES;
    NSArray *edits = [[NSArray alloc] initWithArray:_edits copyItems:YES], *languages = _languages;
    __weak RSCanvas *weakCanvas = self;
    dispatch_async(dispatch_get_global_queue(QOS_CLASS_USER_INITIATED, 0), ^{
        @autoreleasepool {
            RSBitmap *image = RSRender(frame, crop, edits, work);
            frame = nil;
            NSString *failure = nil, *text = nil;
            if (image && recognize)
                text = RSRecognize(image, languages, work, &failure);
            dispatch_async(dispatch_get_main_queue(), ^{
                RSCanvas *canvas = weakCanvas;
                if (work.cancelled || !canvas.window || !image || (pin && !goShotCommitPin(pin))) {
                    if (pin)
                        goShotClose(pin, true);
                    if (!work.cancelled && canvas.window)
                        [canvas finishOutput:canvas.labels[@"截图失败，请重试"]];
                    return;
                }
                if (pin) {
                    NSRect location = [canvas.window convertRectToScreen:[canvas convertRect:crop toView:nil]];
                    RSShowPin(pin, image, location, canvas.labels);
                    [canvas finishOutput:nil];
                } else if (recognize) {
                    if (failure)
                        [canvas finishOutput:canvas.labels[failure]];
                    else if (tool == RSTranslate)
                        [canvas translate:text work:work];
                    else
                        [canvas showText:text title:canvas.labels[@"提取文字"]];
                } else {
                    RSExport(
                        canvas.owner, image, tool == RSSave, canvas.labels,
                        ^BOOL {
                            return !work.cancelled && weakCanvas.window != nil;
                        },
                        ^(NSString *error) {
                            RSCanvas *current = weakCanvas;
                            if (!work.cancelled && current.window)
                                [current finishOutput:error];
                        });
                }
            });
        }
    });
}

- (NSView *)translationForText:(NSString *)text completion:(void (^)(NSString *))completion {
    return RSTranslateText(self, text, _translationTarget, completion);
}
- (void)translate:(NSString *)text work:(NSProgress *)work {
    work.localizedDescription = _labels[@"正在翻译…"];
    self.needsDisplay = YES;
    __weak RSCanvas *weakCanvas = self;
    _translationView = [self translationForText:text completion:^(NSString *result) {
        RSCanvas *canvas = weakCanvas;
        if (!canvas.window || work.cancelled || canvas.outputWork != work)
            return;
        [canvas.translationView removeFromSuperview];
        canvas.translationView = nil;
        if (result.length)
            [canvas showText:result title:canvas.labels[@"翻译结果"]];
        else
            [canvas finishOutput:canvas.labels[@"翻译失败，请检查系统翻译语言包"]];
    }];
}

- (void)showText:(NSString *)text title:(NSString *)title {
    _outputWork = nil;
    _toolbar.hidden = YES;
    _preview = [[RSOCRCard alloc] initForCanvas:self crop:_crop title:title text:text];
    [self addSubview:_preview];
    if (NSApp.keyWindow != self.window && [NSApp.keyWindow isKindOfClass:RSOverlay.class])
        [self.window makeKeyWindow];
    [_preview focusText];
    [self.window invalidateCursorRectsForView:self];
    self.needsDisplay = YES;
}
- (void)clearPreview {
    if (!_preview)
        return;
    [_preview removeFromSuperview];
    _preview = nil;
    [self.window makeFirstResponder:self];
    [self layoutToolbar];
    self.needsDisplay = YES;
}
- (void)copyText {
    [self copyRecognized:_preview.text];
}
- (NSPasteboard *)textPasteboard {
    return NSPasteboard.generalPasteboard;
}
- (void)copyRecognized:(NSString *)text {
    if (_preview)
        [self copyPlainText:text];
}
- (void)copyPlainText:(NSString *)text {
    if (!self.window || !text.length || !goShotCanStart(_owner))
        return;
    if (RSWrite([self textPasteboard], nil, text))
        goShotEnd(_owner);
    else
        RSNotice(_labels[@"无法写入剪贴板"]);
}
@end

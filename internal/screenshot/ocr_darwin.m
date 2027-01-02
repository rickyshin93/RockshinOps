#import "shot.h"

@interface RSOCRText : NSTextView
@property(nonatomic, weak) RSCanvas *canvas;
@end

@implementation RSOCRText
- (NSMenu *)menuForEvent:(NSEvent *)event {
    if (!self.selectedRange.length)
        return nil;
    NSMenu *menu = [NSMenu new];
    NSMenuItem *item = [menu addItemWithTitle:_canvas.labels[@"复制"] action:@selector(copy:) keyEquivalent:@""];
    item.target = self;
    item.image = [NSImage imageWithSystemSymbolName:@"doc.on.doc" accessibilityDescription:nil];
    return menu;
}
- (void)copy:(id)sender {
    // A context menu can outlive the result that opened it.
    if (!self.window)
        return;
    if (self.selectedRange.length)
        [_canvas copyRecognized:[self.string substringWithRange:self.selectedRange]];
    else
        [_canvas copyText];
}
- (BOOL)performKeyEquivalent:(NSEvent *)event {
    if (![self hasMarkedText] && RSMatchesCommand(event, @"c", NO)) {
        [self copy:nil];
        return YES;
    }
    return [super performKeyEquivalent:event];
}
- (void)cancelOperation:(id)sender {
    if (self.window)
        [_canvas clearPreview];
}
@end

@interface RSOCRCard () <NSTextViewDelegate>
@property(nonatomic, strong) RSOCRText *content;
@property(nonatomic, strong) NSButton *confirmButton;
@property(nonatomic) BOOL below;
@property(nonatomic) CGFloat pointer;
@end

@implementation RSOCRCard
// Keep clicks on the card background from starting a new crop in the canvas.
- (void)mouseDown:(NSEvent *)event {
}
- (void)rightMouseDown:(NSEvent *)event {
}
- (BOOL)isFlipped {
    return YES;
}
- (void)resetCursorRects {
    [self addCursorRect:self.bounds cursor:NSCursor.arrowCursor];
}
- (instancetype)initForCanvas:(RSCanvas *)canvas crop:(NSRect)crop title:(NSString *)heading text:(NSString *)text {
    NSFont *font = [NSFont systemFontOfSize:14];
    CGFloat w = MIN(420, NSWidth(canvas.bounds) - 32);
    // Measure with a legacy scroller reserved, even when the system normally hides it.
    CGFloat gutter = [NSScroller scrollerWidthForControlSize:NSControlSizeRegular scrollerStyle:NSScrollerStyleLegacy];
    NSRect measured = [text boundingRectWithSize:NSMakeSize(w - 44 - gutter, 480)
                                       options:NSStringDrawingUsesLineFragmentOrigin | NSStringDrawingUsesFontLeading
                                    attributes:@{NSFontAttributeName : font}];
    CGFloat h = MIN(NSHeight(canvas.bounds) - 36, MAX(222, MIN(480, ceil(NSHeight(measured)) + 132)));
    CGFloat room = MAX(NSMinY(crop), NSHeight(canvas.bounds) - NSMaxY(crop)) - 24;
    if (room >= 255)
        h = MIN(h, room);
    CGFloat x = MAX(16, MIN(NSMidX(crop) - w / 2, NSWidth(canvas.bounds) - w - 16));
    CGFloat y = NSMaxY(crop) + 14;
    BOOL below = y + h + 10 <= NSHeight(canvas.bounds);
    if (!below) {
        y = NSMinY(crop) - h - 14;
        if (y < 10) {
            // On tall selections, use the free space alongside the crop.
            if (NSMinX(crop) > w + 30)
                x = NSMinX(crop) - w - 14;
            else if (NSMaxX(crop) + w + 30 < NSWidth(canvas.bounds))
                x = NSMaxX(crop) + 14;
            y = MIN(NSHeight(canvas.bounds) - h - 12, MAX(12, NSMidY(crop) - h / 2));
        }
    }
    if (!(self = [super initWithFrame:NSMakeRect(x - 10, y - 10, w + 20, h + 20)]))
        return nil;
    self.appearance = [NSAppearance appearanceNamed:NSAppearanceNameAqua];
    _below = below;
    if (below || y + h < NSMinY(crop))
        _pointer = MAX(24, MIN(w - 4, NSMidX(crop) - x + 10));
    NSTextField *title = [NSTextField labelWithString:heading];
    title.font = [NSFont systemFontOfSize:14 weight:NSFontWeightMedium];
    title.textColor = RSColor(0x646a73);
    title.frame = NSMakeRect(26, 27, w - 65, 22);
    [self addSubview:title];
    NSButton *close = RSButton(@"xmark", canvas.labels[@"返回标注"], canvas, @selector(clearPreview));
    close.contentTintColor = RSColor(0x8f959e);
    close.frame = NSMakeRect(w - 26, 24, 26, 26);
    [self addSubview:close];
    NSScrollView *scroll = [[NSScrollView alloc] initWithFrame:NSMakeRect(24, 59, w - 28, h - 108)];
    scroll.hasVerticalScroller = YES;
    scroll.autohidesScrollers = YES;
    scroll.hasHorizontalScroller = NO;
    scroll.drawsBackground = NO;
    _content = [[RSOCRText alloc] initWithFrame:(NSRect){NSZeroPoint, scroll.contentSize}];
    _content.canvas = canvas;
    _content.richText = NO;
    _content.allowsUndo = YES;
    _content.drawsBackground = NO;
    _content.textColor = RSColor(0x1f2329);
    _content.font = font;
    _content.textContainerInset = NSMakeSize(3, 1);
    _content.minSize = NSMakeSize(0, scroll.contentSize.height);
    _content.maxSize = NSMakeSize(CGFLOAT_MAX, CGFLOAT_MAX);
    _content.horizontallyResizable = NO;
    _content.textContainer.containerSize = NSMakeSize(scroll.contentSize.width - 6, CGFLOAT_MAX);
    _content.textContainer.widthTracksTextView = YES;
    _content.textContainer.lineBreakMode = NSLineBreakByWordWrapping;
    _content.textContainer.lineFragmentPadding = 0;
    _content.autoresizingMask = NSViewWidthSizable;
    _content.verticallyResizable = YES;
    _content.delegate = self;
    scroll.documentView = _content;
    [self addSubview:scroll];
    _content.string = text;
    // Start and end the viewport on complete rows, including the last row of a long result.
    if (text.length) {
        CGFloat line = NSHeight([_content.layoutManager lineFragmentRectForGlyphAtIndex:0 effectiveRange:nil]);
        CGFloat lines = floor((NSHeight(scroll.frame) - 2) / line);
        if (lines > 0) {
            NSRect viewport = scroll.frame;
            viewport.size.height = lines * line + 2;
            viewport.origin.y += floor((NSHeight(scroll.frame) - NSHeight(viewport)) / 2);
            _content.minSize = NSMakeSize(0, NSHeight(viewport));
            scroll.frame = viewport;
            [_content sizeToFit];
        }
    }
    _confirmButton = [NSButton buttonWithTitle:canvas.labels[@"复制"] target:canvas action:@selector(copyText)];
    _confirmButton.frame = NSMakeRect(w - 54, h - 38, 48, 32);
    _confirmButton.bordered = NO;
    _confirmButton.font = [NSFont systemFontOfSize:13];
    _confirmButton.wantsLayer = YES;
    _confirmButton.layer.cornerRadius = 6;
    _confirmButton.layer.backgroundColor = RSColor(0x1456f0).CGColor;
    _confirmButton.contentTintColor = NSColor.whiteColor;
    _confirmButton.accessibilityLabel = canvas.labels[@"复制文字"];
    [self addSubview:_confirmButton];
    return self;
}
- (void)textDidChange:(NSNotification *)note {
    _confirmButton.enabled = _content.string.length > 0;
    _confirmButton.alphaValue = _confirmButton.enabled ? 1 : 0.45;
}
- (void)focusText {
    [self.window makeFirstResponder:_content];
    _content.selectedRange = NSMakeRange(0, 0);
    [_content scrollPoint:NSZeroPoint];
    [_content.enclosingScrollView flashScrollers];
}
- (NSString *)text {
    return _content.string;
}
- (void)drawRect:(NSRect)dirty {
    [NSGraphicsContext saveGraphicsState];
    NSShadow *shadow = [NSShadow new];
    shadow.shadowColor = [NSColor colorWithWhite:0 alpha:0.18];
    shadow.shadowBlurRadius = 8;
    shadow.shadowOffset = NSMakeSize(0, -3);
    [shadow set];
    NSRect card = NSInsetRect(self.bounds, 10, 10);
    NSBezierPath *shape = [NSBezierPath bezierPathWithRoundedRect:card xRadius:8 yRadius:8];
    if (_pointer) {
        CGFloat edge = _below ? NSMinY(card) : NSMaxY(card);
        [shape moveToPoint:NSMakePoint(_pointer - 7, edge)];
        [shape lineToPoint:NSMakePoint(_pointer, edge + (_below ? -6 : 6))];
        [shape lineToPoint:NSMakePoint(_pointer + 7, edge)];
        [shape closePath];
    }
    [NSColor.whiteColor setFill];
    [shape fill];
    [NSGraphicsContext restoreGraphicsState];
}
@end

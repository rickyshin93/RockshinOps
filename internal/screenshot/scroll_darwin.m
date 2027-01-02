#import "shot.h"
#import <ScreenCaptureKit/ScreenCaptureKit.h>

// Match only the moving middle of a page. The first and last eighth may be fixed chrome.
enum { samples = 64 };
static const CGBitmapInfo stripFormat = kCGBitmapByteOrder32Little | (CGBitmapInfo)kCGImageAlphaPremultipliedFirst;
static NSData *fingerprint(CGImageRef image) {
    size_t h = CGImageGetHeight(image);
    NSMutableData *rows = [NSMutableData dataWithLength:h * samples];
    CGColorSpaceRef gray = CGColorSpaceCreateDeviceGray();
    CGContextRef ctx = CGBitmapContextCreate(rows.mutableBytes, samples, h, 8, samples, gray, (CGBitmapInfo)kCGImageAlphaNone);
    CGColorSpaceRelease(gray);
    if (!ctx)
        return nil;
    CGContextSetInterpolationQuality(ctx, kCGInterpolationMedium);
    CGContextDrawImage(ctx, CGRectMake(0, 0, samples, h), image);
    CGContextRelease(ctx);
    return rows;
}

static NSInteger displacement(NSData *previous, NSData *next, NSInteger h) {
    if ([previous isEqual:next])
        return 0;
    const uint8_t *a = previous.bytes, *b = next.bytes;
    NSInteger best = -1;
    double minimum = DBL_MAX, second = DBL_MAX;
    for (NSInteger dy = -h * 3 / 5; dy <= h * 3 / 5; dy++) {
        NSInteger begin = h / 8, end = h - begin - labs(dy);
        NSInteger stride = MAX(1, (end - begin) / 80);
        NSInteger count = ((end - begin + stride - 1) / stride) * (samples - 2);
        // Absolute differences can only grow. Keep every possible winner and ambiguous runner-up.
        NSInteger cutoff = ceil((MIN(minimum, 1.8) * 1.2 + 0.025) * count);
        NSInteger error = 0;
        for (NSInteger y = begin; y < end && error <= cutoff; y += stride) {
            const uint8_t *p = a + (y + MAX(0, dy)) * samples, *q = b + (y + MAX(0, -dy)) * samples;
            for (NSInteger x = 1; x < samples - 1; x++)
                error += abs(p[x] - q[x]);
        }
        if (error > cutoff)
            continue;
        double score = (double)error / count;
        if (score < minimum) {
            second = minimum;
            minimum = score;
            best = dy;
        } else if (score < second)
            second = score;
    }
    // Ambiguous rows (e.g. repeating blank tables) must not duplicate content.
    if (minimum > 1.8 || second <= minimum * 1.2 + 0.025)
        return NSIntegerMax;
    return best;
}

@interface RSScrollStrip ()
@property(nonatomic, readonly) NSInteger offset;
@end

@implementation RSScrollStrip {
    NSUInteger _limit, _width, _page;
    NSMutableData *_pixels;
    NSData *_last;
    CGColorSpaceRef _space;
    BOOL _shared;
    RSBitmap *_preview;
    NSUInteger _head, _changed;
    CGFloat _previewScale;
    BOOL _prepend;
}
- (instancetype)initWithLimit:(NSUInteger)limit {
    if ((self = [super init])) {
        _limit = limit;
        _pixels = [NSMutableData data];
    }
    return self;
}
- (void)dealloc {
    if (_space)
        CGColorSpaceRelease(_space);
}
- (NSString *)appendImage:(CGImageRef)image {
    if (!image)
        return @"滚动截图失败，请重试";
    NSUInteger w = CGImageGetWidth(image), h = CGImageGetHeight(image);
    if (w < 64 || h < 80 || h > _limit / w)
        return @"选区过小或过大，请重新框选";
    if (_last && (_width != w || _page != h))
        return @"显示器发生变化，请重新截图";
    NSData *rows = fingerprint(image);
    if (!rows)
        return @"滚动截图失败，请重试";
    NSInteger dy = _last ? displacement(_last, rows, h) : (NSInteger)h;
    if (dy == NSIntegerMax)
        return @"未找到重叠内容，请往回滚动一些";
    // The last viewport may be anywhere inside the merged strip after a direction change.
    NSInteger top = _last ? _offset + dy : 0;
    NSUInteger growth = top < 0 ? -top : MAX(0, top + (NSInteger)h - (NSInteger)_height);
    if (!growth) {
        _offset = top;
        _last = rows;
        return nil;
    }
    if (_height + growth > _limit / w)
        return @"已达长图上限";
    if (!_space)
        _space = CGColorSpaceRetain(CGImageGetColorSpace(image));
    // Cut halfway through the overlap so only the outermost header and footer survive.
    NSUInteger lines = h - (h - growth) / 2, newHeight = _height + growth;
    if (_shared) {
        // A failed export can resume capture. Keep the previous snapshot immutable.
        _pixels = _pixels.mutableCopy;
        _shared = NO;
    }
    [_pixels setLength:newHeight * w * 4];
    uint8_t *base = _pixels.mutableBytes;
    uint8_t *out = top < 0 ? base : base + (newHeight - lines) * w * 4;
    CGContextRef ctx = CGBitmapContextCreate(out, w, lines, 8, w * 4, _space, stripFormat);
    if (!ctx)
        return @"滚动截图失败，请重试";
    if (top < 0)
        memmove(base + growth * w * 4, base, _height * w * 4);
    CGContextSetBlendMode(ctx, kCGBlendModeCopy);
    CGContextDrawImage(ctx, CGRectMake(0, top < 0 ? (CGFloat)lines - h : 0, w, h), image);
    CGContextRelease(ctx);
    if (_changed)
        _preview = nil; // Multiple appends without a preview invalidate both ends.
    _changed = lines;
    _prepend = top < 0;
    if (_prepend)
        _head += growth;
    _offset = MAX(0, top);
    _height = newHeight;
    _width = w;
    _page = h;
    _last = rows;
    return nil;
}
// Anchor each end to the first page. Repeated single-row prepends must not accumulate rounding errors.
- (RSBitmap *)thumbnail {
    if (!_changed)
        return _preview;
    CGFloat scale = MIN(1, 640.0 / _width);
    while (_height * scale > 3200)
        scale *= 0.5;
    size_t w = MAX(1, round(_width * scale));
    size_t h = MAX(1, round(_head * scale) + round((_height - _head) * scale));
    CGContextRef ctx = CGBitmapContextCreate(NULL, w, h, 8, 0, _space, stripFormat);
    if (!ctx)
        return nil;
    CGContextSetBlendMode(ctx, kCGBlendModeCopy);
    size_t lines = _height;
    if (_preview && scale == _previewScale) {
        // The untouched rows are already scaled. Copy them 1:1 without resampling old text.
        size_t old = CGImageGetHeight(_preview.image);
        CGContextDrawImage(ctx, CGRectMake(0, _prepend ? 0 : h - old, w, old), _preview.image);
        lines = MIN(_height, _changed + (size_t)ceil(2 / scale));
    }
    size_t row = _prepend ? 0 : _height - lines;
    size_t stride = _width * 4;
    CGDataProviderRef data = CGDataProviderCreateWithData(NULL, (const uint8_t *)_pixels.bytes + row * stride, lines * stride, NULL);
    CGImageRef source = CGImageCreate(_width, lines, 8, 32, stride, _space, stripFormat, data, NULL, true, kCGRenderingIntentDefault);
    CGDataProviderRelease(data);
    CGContextSetInterpolationQuality(ctx, kCGInterpolationMedium);
    CGFloat y = round((_height - _head) * scale) - ((NSInteger)(row + lines) - (NSInteger)_head) * scale;
    CGContextDrawImage(ctx, CGRectMake(0, y, w, lines * scale), source);
    CGImageRelease(source);
    CGImageRef image = CGBitmapContextCreateImage(ctx);
    CGContextRelease(ctx);
    _preview = [[RSBitmap alloc] initWithImage:image size:NSMakeSize(_width, _height)];
    CGImageRelease(image);
    _previewScale = scale;
    _changed = 0;
    return _preview;
}

- (RSBitmap *)result {
    if (!_height)
        return nil;
    _shared = YES;
    CGDataProviderRef data = CGDataProviderCreateWithCFData((__bridge CFDataRef)_pixels);
    CGImageRef image = CGImageCreate(_width, _height, 8, 32, _width * 4, _space, stripFormat,
                                     data, NULL, false, kCGRenderingIntentDefault);
    CGDataProviderRelease(data);
    RSBitmap *result = [[RSBitmap alloc] initWithImage:image size:NSMakeSize(_width, _height)];
    if (image)
        CGImageRelease(image);
    return result;
}
@end

@interface RSLongDocument : NSView
@property(nonatomic, strong) RSBitmap *bitmap;
@property(nonatomic) RSTool tool;
@property(nonatomic, weak) NSButton *undo;
@property(nonatomic, strong) NSMutableArray<RSEdit *> *edits;
@property(nonatomic, readonly) RSEdit *drag;
@property(nonatomic, strong) RSLayer *composite;
@end

@implementation RSLongDocument
- (BOOL)isFlipped { return YES; }
- (BOOL)needsComposite {
    if (_drag.tool == RSMosaic && _edits.count)
        return YES;
    for (NSUInteger i = 1; i < _edits.count; i++)
        if (_edits[i].tool == RSMosaic)
            return YES;
    return NO;
}
- (void)drawRect:(NSRect)dirty {
    // Only a mosaic over existing marks needs a full-resolution source for sampling.
    if (_composite || [self needsComposite]) {
        if (!_composite)
            _composite = [[RSLayer alloc] initWithFrame:_bitmap edits:_edits];
        if (!_composite) {
            [NSColor.blackColor setFill];
            NSRectFill(dirty);
            return;
        }
        [_composite.image draw];
        [_drag drawOn:_composite.image];
        return;
    }
    [_bitmap draw];
    for (RSEdit *edit in _edits)
        if (NSIntersectsRect(edit.drawingBounds, dirty))
            [edit drawOn:_bitmap];
    [_drag drawOn:_bitmap];
}
- (void)mouseDown:(NSEvent *)event {
    _drag = [RSEdit new];
    _drag.tool = _tool;
    _drag.weight = 1;
    _drag.from = _drag.to = [self convertPoint:event.locationInWindow fromView:nil];
    if (_tool == RSBrush) {
        _drag.stroke = [NSBezierPath bezierPath];
        [_drag.stroke moveToPoint:_drag.from];
    }
}
- (void)mouseDragged:(NSEvent *)event {
    [self autoscroll:event];
    NSRect old = _drag.drawingBounds;
    _drag.to = [self convertPoint:event.locationInWindow fromView:nil];
    [_drag.stroke lineToPoint:_drag.to];
    [self setNeedsDisplayInRect:NSUnionRect(old, _drag.drawingBounds)];
}
- (void)mouseUp:(NSEvent *)event {
    [self mouseDragged:event];
    if (_drag.stroke || !NSEqualPoints(_drag.from, _drag.to)) {
        [_edits addObject:_drag];
        if (_composite && ![_composite append:_drag])
            _composite = nil;
    }
    _undo.enabled = _edits.count > 0;
    _drag = nil;
}
@end

@interface RSScrollSession ()
@property(nonatomic, weak) RSCanvas *canvas;
@property(nonatomic, strong) NSPanel *controls, *side, *toggle, *help;
@property(nonatomic, strong) NSTextField *status;
@property(nonatomic, strong) NSButton *save, *confirmButton, *edit, *automatic;
@property(nonatomic, strong) NSImageView *preview;
@property(nonatomic, strong) RSLongDocument *document;
@property(nonatomic, strong) NSScrollView *editor;
@property(nonatomic) BOOL scrolling;
@property(nonatomic) NSUInteger unchanged;
@property(nonatomic) NSRect region;
@property(nonatomic, strong) SCContentFilter *filter;
@property(nonatomic, strong) SCStreamConfiguration *config;
@property(nonatomic, strong) RSScrollStrip *strip;
@property(nonatomic, strong) NSTimer *timer;
@property(nonatomic) BOOL fetching, exporting, full;
@property(nonatomic) RSTool pending;
@end

@implementation RSScrollSession
- (void)stop {
    [_timer invalidate];
    _timer = nil;
    [_toggle close];
    [_help close];
    [_side close];
    [_editor removeFromSuperview];
    [_status removeFromSuperview];
    [_controls orderOut:nil];
    [_controls close];
    _controls = nil;
    NSWindow *window = _canvas.window;
    window.ignoresMouseEvents = NO;
    window.backgroundColor = NSColor.windowBackgroundColor;
    window.opaque = YES;
    _canvas = nil;
}

- (void)click:(NSButton *)button {
    [self finish:button.tag];
}

- (void)showControls:(NSRect)crop {
    NSWindow *window = _canvas.window;
    NSRect screen = window.frame;
    NSRect r = [window convertRectToScreen:[_canvas convertRect:crop toView:nil]];
    _region = r;
    CGFloat width = 166, y = NSMinY(r) - 56;
    if (y < NSMinY(screen) + 6)
        y = MIN(NSMaxY(screen) - 46, NSMaxY(r) + 16);
    CGFloat x = MAX(NSMinX(screen) + 6, MIN(NSMaxX(screen) - width - 6, NSMaxX(r) - width - 2));
    _controls = RSFloatingPanel(window, NSMakeRect(x, y, width, 40));
    _controls.movableByWindowBackground = YES;
    NSView *view = _controls.contentView;
    NSFont *font = [NSFont systemFontOfSize:14];
    CGFloat toggleWidth = 98;
    for (NSString *key in @[@"自动滚动", @"停止滚动"])
        toggleWidth = MAX(toggleWidth, 42 + ceil([_canvas.labels[key] sizeWithAttributes:@{NSFontAttributeName:font}].width));
    CGFloat ax = MAX(NSMinX(screen) + 6, MIN(NSMaxX(screen) - toggleWidth - 6, NSMidX(r) - toggleWidth / 2));
    CGFloat ay = MAX(NSMinY(screen) + 6, MIN(NSMaxY(screen) - 38, NSMinY(r) + 12));
    // Leave the scroll event's target at the center of short selections uncovered.
    if (NSHeight(r) <= 88) {
        ay = MAX(NSMaxY(r), NSMaxY(_controls.frame)) + 12;
        if (ay + 32 > NSMaxY(screen) - 6)
            ay = MIN(NSMinY(r), NSMinY(_controls.frame)) - 44;
    }
    _toggle = RSFloatingPanel(window, NSMakeRect(round(ax), ay, toggleWidth, 32));
    _toggle.hasShadow = NO;
    _toggle.contentView.layer.cornerRadius = 6;
    _toggle.contentView.layer.masksToBounds = YES;
    _toggle.contentView.layer.borderWidth = 1;
    _toggle.contentView.layer.borderColor = RSColor(0xc9cdd4).CGColor;
    _automatic = RSAction(_canvas.labels[@"自动滚动"], 0, self, @selector(toggleScroll));
    _automatic.frame = _toggle.contentView.bounds;
    _automatic.toolTip = _canvas.labels[@"缓慢向上或向下滚动"];
    _automatic.enabled = NO;
    [self setAuto:NO];
    [_toggle.contentView addSubview:_automatic];
    NSRect help = NSMakeRect(NSMaxX(screen) - 80, NSMinY(screen) + 44, 34, 34);
    if (NSIntersectsRect(help, _controls.frame) || NSIntersectsRect(help, _toggle.frame) ||
        NSPointInRect(NSMakePoint(NSMidX(r), NSMidY(r)), help))
        help.origin.x = NSMinX(screen) + 16;
    _help = RSFloatingPanel(window, help);
    _help.contentView.layer.cornerRadius = 17;
    NSButton *helpButton = RSButton(@"questionmark.circle", _canvas.labels[@"帮助"], self, @selector(showHelp));
    helpButton.frame = _help.contentView.bounds;
    helpButton.contentTintColor = RSColor(0x1f2329);
    [_help.contentView addSubview:helpButton];
    _side = RSFloatingPanel(window, NSMakeRect(NSMaxX(screen) - 200, NSMidY(screen), 180, 80));
    _side.level = window.level;
    _side.ignoresMouseEvents = YES;
    _side.contentView.hidden = YES;
    _side.hasShadow = NO;
    _side.contentView.layer.cornerRadius = 0;
    _preview = [[NSImageView alloc] initWithFrame:_side.contentView.bounds];
    _preview.imageScaling = NSImageScaleProportionallyUpOrDown;
    _preview.autoresizingMask = NSViewWidthSizable | NSViewHeightSizable;
    [_side.contentView addSubview:_preview];
    _status = [NSTextField labelWithString:_canvas.labels[@"正在获取画面…"]];
    _status.font = [NSFont monospacedDigitSystemFontOfSize:12 weight:NSFontWeightMedium];
    _status.textColor = NSColor.whiteColor;
    _status.alignment = NSTextAlignmentCenter;
    _status.wantsLayer = YES;
    _status.layer.cornerRadius = 5;
    _status.layer.backgroundColor = RSColor(0x1f2329).CGColor;
    CGFloat messageWidth = MIN(360, NSWidth(screen) - 16);
    CGFloat mx = MAX(8, MIN(NSWidth(screen) - messageWidth - 8, NSMidX(crop) - messageWidth / 2));
    _status.frame = NSMakeRect(mx, MAX(8, NSMinY(crop) - 32), messageWidth, 22);
    [_canvas addSubview:_status];
    NSArray *keys = @[@"编辑", @"保存", @"取消", @"完成并复制"];
    for (int i = 0; i < 4; i++) {
        RSTool tool = (RSTool[]){RSEditScroll, RSSave, RSCancel, RSCopy}[i];
        RSMarkupButton *button = RSScrollButton(tool, _canvas.labels[keys[i]], self, @selector(click:));
        button.monochrome = YES;
        button.frame = NSMakeRect(10 + 36 * i, 2, 36, 36);
        button.enabled = i == 2;
        [view addSubview:button];
        if (i == 0)
            _edit = button;
        if (i == 1)
            _save = button;
        if (i == 3)
            _confirmButton = button;
    }
}

- (void)start:(RSCanvas *)canvas crop:(NSRect)crop {
    NSRect pixel = [canvas.frameImage pixels:crop];
    if (NSWidth(pixel) < 64 || NSHeight(pixel) < 80 || NSWidth(pixel) * NSHeight(pixel) > canvas.maxScrollPixels) {
        [canvas endScroll:@"选区过小或过大，请重新框选"];
        return;
    }
    _canvas = canvas;
    _strip = [[RSScrollStrip alloc] initWithLimit:canvas.maxScrollPixels];
    canvas.window.opaque = NO;
    canvas.window.backgroundColor = NSColor.clearColor;
    canvas.window.ignoresMouseEvents = YES;
    canvas.needsDisplay = YES;
    [self showControls:crop];
    [_controls orderFrontRegardless];
    [_toggle orderFrontRegardless];
    [_help orderFrontRegardless];
    [_side orderFrontRegardless];
    RSRegion(canvas, crop, @[_controls, _side, _toggle, _help], ^(SCContentFilter *filter, SCStreamConfiguration *cfg) {
        if (!self.canvas.window)
            return;
        if (!filter) {
            [self.canvas endScroll:@"滚动截图失败，请重试"];
            return;
        }
        self.filter = filter;
        self.config = cfg;
        [self sample];
        __weak RSScrollSession *weak = self;
        self.timer = [NSTimer scheduledTimerWithTimeInterval:self.canvas.scrollIntervalMs / 1000.0 repeats:YES
                                                     block:^(NSTimer *timer) { [weak sample]; }];
    });
}

- (void)updatePreview:(RSBitmap *)thumb {
    NSRect screen = _canvas.window.frame;
    CGFloat right = NSMaxX(screen) - NSMaxX(_region) - 20, left = NSMinX(_region) - NSMinX(screen) - 20;
    CGFloat available = MIN(320, MAX(96, MAX(left, right)));
    CGFloat bottom = MAX(NSMinY(screen) + 8, NSMinY(_region));
    CGFloat scale = MIN(available / thumb.size.width, (NSMaxY(screen) - bottom - 8) / thumb.size.height);
    if (NSMaxY(screen) - bottom < 128) {
        // A short selection at the top can grow down once it exhausts the upper edge.
        scale = MIN(available / thumb.size.width, (NSHeight(screen) - 16) / thumb.size.height);
    }
    CGFloat w = MAX(2, round(thumb.size.width * scale)), h = MAX(2, round(thumb.size.height * scale));
    CGFloat x = right >= w ? NSMaxX(_region) + 12 : MAX(NSMinX(screen) + 8, NSMinX(_region) - w - 12);
    CGFloat y = MIN(bottom, NSMaxY(screen) - h - 8);
    [_side setFrame:NSMakeRect(x, y, w, h) display:NO];
    _side.contentView.hidden = NO;
    _preview.image = [[NSImage alloc] initWithCGImage:thumb.image size:thumb.size];
}

- (void)showHelp {
    [self setAuto:NO];
    RSNotice(_canvas.labels[@"仅框选滚动内容，避开滚动条、悬浮元素和动画。"]);
}
- (void)toggleScroll {
    if (!_scrolling && !CGPreflightPostEventAccess() && !CGRequestPostEventAccess()) {
        RSNotice(_canvas.labels[@"自动滚动需要辅助功能权限，仍可手动滚动"]);
        return;
    }
    if (_canvas.window)
        [self setAuto:!_scrolling];
}
- (void)setAuto:(BOOL)enabled {
    _scrolling = enabled;
    _unchanged = 0;
    _automatic.title = _automatic.accessibilityLabel = _canvas.labels[enabled ? @"停止滚动" : @"自动滚动"];
    _automatic.image = [[NSImage imageWithSystemSymbolName:enabled ? @"pause.fill" : @"arrow.down.circle.fill"
                                  accessibilityDescription:nil] copy];
    _automatic.image.size = NSMakeSize(14, 14);
}
- (void)scrollStep {
    CGEventRef wheel = CGEventCreateScrollWheelEvent(NULL, kCGScrollEventUnitPixel, 1, -(int32_t)(NSHeight(_region) / 4));
    if (!wheel) {
        [self setAuto:NO];
        RSNotice(_canvas.labels[@"滚动截图失败，请重试"]);
        return;
    }
    CGEventSetLocation(wheel, CGPointMake(NSMidX(_region), _canvas.primaryTop - NSMidY(_region)));
    CGEventPost(kCGHIDEventTap, wheel);
    CFRelease(wheel);
}

- (void)captureFrame:(void (^)(CGImageRef, NSError *))completion {
    [SCScreenshotManager captureImageWithFilter:_filter configuration:_config completionHandler:completion];
}

- (void)sample {
    if (!_canvas.window || _fetching || _exporting || _full || _document)
        return;
    _fetching = YES;
    BOOL finalFrame = _pending != RSSelect;
    [self captureFrame:^(CGImageRef image, NSError *error) {
        @autoreleasepool {
            NSUInteger before = self.strip.height;
            NSInteger previousTop = self.strip.offset;
            NSString *status = error ? @"滚动截图失败，请重试" : [self.strip appendImage:image];
            BOOL grew = self.strip.height != before;
            BOOL moved = grew || previousTop != self.strip.offset;
            RSBitmap *thumb = grew ? self.strip.thumbnail : nil;
            dispatch_async(dispatch_get_main_queue(), ^{
                if (!self.canvas.window)
                    return;
                self.fetching = NO;
                self.full = [status isEqual:@"已达长图上限"];
                if (status && !self.full && ![status isEqual:@"未找到重叠内容，请往回滚动一些"]) {
                    if ([error.domain isEqual:SCStreamErrorDomain] && error.code == SCStreamErrorUserDeclined)
                        goShotDenied(self.canvas.owner);
                    [self.canvas endScroll:status];
                    return;
                }
                self.status.hidden = !status;
                if (!self.status.hidden)
                    self.status.stringValue = self.canvas.labels[status];
                if (thumb)
                    [self updatePreview:thumb];
                self.automatic.enabled = !status && !self.pending;
                if (self.scrolling) {
                    self.unchanged = moved ? 0 : self.unchanged + 1;
                    if (status || self.pending || self.unchanged > 3)
                        [self setAuto:NO];
                    else
                        [self scrollStep];
                }
                if (status && !self.full) {
                    self.pending = RSSelect;
                    self.edit.enabled = self.save.enabled = self.confirmButton.enabled = NO;
                    return;
                }
                self.edit.enabled = self.save.enabled = self.confirmButton.enabled = YES;
                // A capture already in flight can predate the user's final scroll.
                if (self.pending) {
                    if (finalFrame || self.full)
                        [self exportResult];
                    else
                        [self sample];
                }
            });
        }
    }];
}

- (void)finish:(RSTool)tool {
    if (tool == RSCancel) {
        if (_exporting)
            goShotEnd(_canvas.owner);
        else
            [_canvas endScroll:nil];
        return;
    }
    // Only committed marks are exported. In particular, never save through a live redaction.
    if (_document.drag)
        return;
    if (_document && tool == RSUndo && !_exporting) {
        [_document.edits removeLastObject];
        _document.composite = nil;
        _document.undo.enabled = _document.edits.count > 0;
        _document.needsDisplay = YES;
        return;
    }
    if ((tool != RSSave && tool != RSCopy && tool != RSEditScroll) || _pending || !_save.enabled || !goShotCanStart(_canvas.owner))
        return;
    _pending = tool;
    [self setAuto:NO];
    _automatic.enabled = NO;
    if (_full || _document)
        [self exportResult];
    else if (!_fetching)
        [self sample];
}

- (void)selectEdit:(NSButton *)button {
    _document.tool = button.tag;
    for (RSMarkupButton *item in _controls.contentView.subviews)
        item.chosen = item == button;
}

- (void)editImage:(RSBitmap *)image {
    [_timer invalidate];
    [_toggle orderOut:nil];
    [_help orderOut:nil];
    [_side orderOut:nil];
    _pending = RSSelect;
    _strip = nil;
    _status.hidden = YES;
    _canvas.window.ignoresMouseEvents = NO;
    NSRect bounds = _canvas.bounds;
    CGFloat width = MIN(NSWidth(bounds) - 48, MAX(NSWidth(_region), MIN(image.size.width, 640)));
    CGFloat height = ceil(image.size.height * width / image.size.width);
    CGFloat visible = MIN(height, NSHeight(bounds) - 116);
    _editor = [[NSScrollView alloc] initWithFrame:NSMakeRect(round((NSWidth(bounds) - width) / 2), 36, width, visible)];
    _editor.hasVerticalScroller = YES;
    _editor.scrollerStyle = NSScrollerStyleOverlay;
    _document = [[RSLongDocument alloc] initWithFrame:NSMakeRect(0, 0, width, height)];
    _document.bitmap = [[RSBitmap alloc] initWithImage:image.image size:_document.frame.size];
    _document.edits = [NSMutableArray array];
    _editor.documentView = _document;
    [_canvas addSubview:_editor];
    [_document scrollPoint:NSZeroPoint];
    BOOL visibleControls = _controls.visible;
    [_controls close];
    NSArray *labels = @[@"箭头", @"矩形", @"椭圆", @"画笔", @"马赛克", @"撤销", @"保存", @"取消", @"完成并复制"];
    NSRect bar = NSMakeRect(NSMidX(bounds) - 184, NSMaxY(_editor.frame) + 12, 368, 40);
    _controls = RSFloatingPanel(_canvas.window, [_canvas.window convertRectToScreen:[_canvas convertRect:bar toView:nil]]);
    _controls.movableByWindowBackground = YES;
    for (NSInteger i = 0; i < labels.count; i++) {
        RSTool tool = (RSTool[]){RSArrow, RSRect, RSOval, RSBrush, RSMosaic, RSUndo, RSSave, RSCancel, RSCopy}[i];
        NSButton *button = RSScrollButton(tool, _canvas.labels[labels[i]], self,
                                          tool < RSUndo ? @selector(selectEdit:) : @selector(click:));
        button.frame = NSMakeRect(6 + i * 40, 2, 36, 36);
        if (tool == RSUndo) {
            _document.undo = button;
            button.enabled = NO;
        }
        [_controls.contentView addSubview:button];
        if (tool == RSSave)
            _save = button;
        if (tool == RSCopy)
            _confirmButton = button;
    }
    [self selectEdit:_controls.contentView.subviews.firstObject];
    if (visibleControls)
        [_controls orderFrontRegardless];
    [_canvas focusSelection];
}

- (void)exportResult {
    if (!goShotCanStart(_canvas.owner)) {
        _pending = RSSelect;
        return;
    }
    RSBitmap *image = _document ? _document.bitmap : _strip.result;
    if (!image) {
        [_canvas endScroll:@"滚动截图失败，请重试"];
        return;
    }
    if (_pending == RSEditScroll) {
        [self editImage:image];
        return;
    }
    _exporting = YES;
    _edit.enabled = _save.enabled = _confirmButton.enabled = NO;
    _status.hidden = NO;
    _status.stringValue = _canvas.labels[@"正在处理…"];
    if (!_document.edits.count || _document.composite) {
        [self deliver:_document.composite.image ?: image];
        return;
    }
    NSArray *edits = [[NSArray alloc] initWithArray:_document.edits copyItems:YES];
    dispatch_async(dispatch_get_global_queue(QOS_CLASS_USER_INITIATED, 0), ^{
        RSBitmap *output = RSRender(image, (NSRect){NSZeroPoint, image.size}, edits, nil);
        dispatch_async(dispatch_get_main_queue(), ^{
            if (self.canvas.window)
                [self deliver:output];
        });
    });
}

- (void)deliver:(RSBitmap *)image {
    if (!image) {
        [_canvas endScroll:@"滚动截图失败，请重试"];
        return;
    }
    RSExport(_canvas.owner, image, _pending == RSSave, _canvas.labels, ^BOOL {
        return self.canvas.window != nil;
    }, ^(NSString *error) {
        if (!self.canvas.window)
            return;
        if (!error)
            goShotEnd(self.canvas.owner);
        else {
            self.exporting = NO;
            self.status.hidden = YES;
            self.pending = RSSelect;
            self.edit.enabled = self.save.enabled = self.confirmButton.enabled = YES;
            RSNotice(error);
        }
    });
}
@end

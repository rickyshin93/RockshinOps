#import "shot.h"
#import <ScreenCaptureKit/ScreenCaptureKit.h>

// Match only the moving middle of a page. The first and last eighth may be fixed chrome.
enum { samples = 64 };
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
    for (NSInteger dy = 0; dy <= h * 3 / 5; dy++) {
        NSInteger begin = h / 8, end = h - begin - dy;
        NSInteger stride = MAX(1, (end - begin) / 80);
        NSInteger count = 0, error = 0;
        for (NSInteger y = begin; y < end; y += stride) {
            const uint8_t *p = a + (y + dy) * samples, *q = b + y * samples;
            for (NSInteger x = 1; x < samples - 1; x++)
                error += abs(p[x] - q[x]);
            count += samples - 2;
        }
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
        return -1;
    return best;
}

@implementation RSScrollStrip {
    NSUInteger _limit, _width, _page;
    NSMutableData *_pixels;
    NSData *_last;
    CGColorSpaceRef _space;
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
    if (dy < 0)
        return @"未找到重叠内容，请向上滚动一些";
    if (!dy)
        return nil;
    if (_height + dy > _limit / w)
        return @"已达长图上限";
    if (!_space)
        _space = CGColorSpaceRetain(CGImageGetColorSpace(image));
    // Cut in the middle of the overlap, preserving only the first header and last footer.
    NSUInteger start = (h - dy) / 2, newHeight = _height + dy;
    [_pixels setLength:newHeight * w * 4];
    uint8_t *out = (uint8_t *)_pixels.mutableBytes + (newHeight - h + start) * w * 4;
    CGContextRef ctx = CGBitmapContextCreate(out, w, h - start, 8, w * 4, _space, (CGBitmapInfo)kCGImageAlphaPremultipliedLast);
    if (!ctx)
        return @"滚动截图失败，请重试";
    CGContextDrawImage(ctx, CGRectMake(0, 0, w, h), image);
    CGContextRelease(ctx);
    _height = newHeight;
    _width = w;
    _page = h;
    _last = rows;
    return nil;
}
- (RSBitmap *)result {
    if (!_height)
        return nil;
    CGDataProviderRef data = CGDataProviderCreateWithCFData((__bridge CFDataRef)_pixels.copy);
    CGImageRef image = CGImageCreate(_width, _height, 8, 32, _width * 4, _space, (CGBitmapInfo)kCGImageAlphaPremultipliedLast,
                                     data, NULL, false, kCGRenderingIntentDefault);
    CGDataProviderRelease(data);
    RSBitmap *result = [[RSBitmap alloc] initWithImage:image size:NSMakeSize(_width, _height)];
    if (image)
        CGImageRelease(image);
    return result;
}
@end

@interface RSScrollSession ()
@property(nonatomic, weak) RSCanvas *canvas;
@property(nonatomic, strong) NSPanel *controls;
@property(nonatomic, strong) NSTextField *status;
@property(nonatomic, strong) NSButton *save, *confirmButton;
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
    CGFloat width = MIN(470, NSWidth(screen) - 16);
    CGFloat y = NSMinY(r) - 56;
    if (y < NSMinY(screen) + 8)
        y = MIN(NSMaxY(screen) - 52, NSMaxY(r) + 12);
    CGFloat x = MAX(NSMinX(screen) + 8, MIN(NSMaxX(screen) - width - 8, NSMidX(r) - width / 2));
    _controls = [[NSPanel alloc] initWithContentRect:NSMakeRect(x, y, width, 44)
                                          styleMask:NSWindowStyleMaskBorderless | NSWindowStyleMaskNonactivatingPanel
                                            backing:NSBackingStoreBuffered defer:NO];
    _controls.level = window.level + 1;
    _controls.collectionBehavior = window.collectionBehavior;
    _controls.hidesOnDeactivate = NO;
    _controls.releasedWhenClosed = NO;
    _controls.opaque = NO;
    _controls.backgroundColor = NSColor.clearColor;
    NSView *view = _controls.contentView;
    view.appearance = [NSAppearance appearanceNamed:NSAppearanceNameAqua];
    view.wantsLayer = YES;
    view.layer.backgroundColor = NSColor.whiteColor.CGColor;
    view.layer.cornerRadius = 8;
    _status = [NSTextField labelWithString:_canvas.labels[@"正在获取画面…"]];
    _status.font = [NSFont monospacedDigitSystemFontOfSize:12 weight:NSFontWeightMedium];
    _status.frame = NSMakeRect(12, 13, width - 160, 18);
    _status.lineBreakMode = NSLineBreakByTruncatingTail;
    [view addSubview:_status];
    NSArray *names = @[@"arrow.down.to.line", @"xmark", @"checkmark"];
    NSArray *keys = @[@"保存", @"取消", @"完成并复制"];
    for (int i = 0; i < 3; i++) {
        NSButton *button = RSButton(names[i], _canvas.labels[keys[i]], self, @selector(click:));
        button.frame = NSMakeRect(width - 132 + 42 * i, 5, 36, 34);
        button.tag = (RSTool[]){RSSave, RSCancel, RSCopy}[i];
        button.contentTintColor = RSColor((unsigned[]){0x2b3039, 0xff4d4f, 0x32ab45}[i]);
        button.enabled = i == 1;
        [view addSubview:button];
        if (i == 0)
            _save = button;
        if (i == 2)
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
    NSScreen *screen = canvas.window.screen;
    NSNumber *identifier = screen.deviceDescription[@"NSScreenNumber"];
    canvas.window.opaque = NO;
    canvas.window.backgroundColor = NSColor.clearColor;
    canvas.window.ignoresMouseEvents = YES;
    canvas.needsDisplay = YES;
    [self showControls:crop];
    [_controls orderFrontRegardless];
    NSSet *overlays = [NSSet setWithObjects:@(canvas.window.windowNumber), @(_controls.windowNumber), nil];
    [SCShareableContent getShareableContentExcludingDesktopWindows:NO onScreenWindowsOnly:NO
        completionHandler:^(SCShareableContent *content, NSError *error) {
            dispatch_async(dispatch_get_main_queue(), ^{
                if (!self.canvas.window)
                    return;
                NSMutableArray *skip = [NSMutableArray array];
                NSSet *pins = RSExcludedWindows();
                NSUInteger found = 0;
                for (SCWindow *w in content.windows) {
                    BOOL overlay = [overlays containsObject:@(w.windowID)];
                    if (overlay)
                        found++;
                    if (overlay || [pins containsObject:@(w.windowID)])
                        [skip addObject:w];
                }
                SCDisplay *display = nil;
                for (SCDisplay *d in content.displays)
                    if (d.displayID == identifier.unsignedIntValue)
                        display = d;
                if (error || !display || found != overlays.count) {
                    [self.canvas endScroll:@"滚动截图失败，请重试"];
                    return;
                }
                self.filter = [[SCContentFilter alloc] initWithDisplay:display excludingWindows:skip];
                self.filter.includeMenuBar = YES;
                SCStreamConfiguration *cfg = [SCStreamConfiguration new];
                cfg.sourceRect = crop;
                cfg.width = NSWidth(pixel);
                cfg.height = NSHeight(pixel);
                cfg.showsCursor = NO;
                cfg.captureDynamicRange = SCCaptureDynamicRangeSDR;
                cfg.colorSpaceName = CGColorSpaceIsWideGamutRGB(screen.colorSpace.CGColorSpace)
                                         ? kCGColorSpaceDisplayP3 : kCGColorSpaceSRGB;
                self.config = cfg;
                [self sample];
                __weak RSScrollSession *weak = self;
                self.timer = [NSTimer scheduledTimerWithTimeInterval:self.canvas.scrollIntervalMs / 1000.0 repeats:YES
                                                               block:^(NSTimer *timer) { [weak sample]; }];
            });
        }];
}

- (void)captureFrame:(void (^)(CGImageRef, NSError *))completion {
    [SCScreenshotManager captureImageWithFilter:_filter configuration:_config completionHandler:completion];
}

- (void)sample {
    if (!_canvas.window || _fetching || _exporting || _full)
        return;
    _fetching = YES;
    BOOL finalFrame = _pending != RSSelect;
    [self captureFrame:^(CGImageRef image, NSError *error) {
        @autoreleasepool {
            NSString *status = error ? @"滚动截图失败，请重试" : [self.strip appendImage:image];
            dispatch_async(dispatch_get_main_queue(), ^{
                if (!self.canvas.window)
                    return;
                self.fetching = NO;
                self.full = [status isEqual:@"已达长图上限"];
                if (status && !self.full && ![status isEqual:@"未找到重叠内容，请向上滚动一些"]) {
                    if ([error.domain isEqual:SCStreamErrorDomain] && error.code == SCStreamErrorUserDeclined)
                        goShotDenied(self.canvas.owner);
                    [self.canvas endScroll:status];
                    return;
                }
                self.status.stringValue = [NSString stringWithFormat:@"%@   %zu x %zu", self.canvas.labels[status ?: @"向下缓慢滚动"],
                                           self.config.width, self.strip.height];
                self.status.toolTip = self.status.stringValue;
                if (status && !self.full) {
                    self.pending = RSSelect;
                    self.save.enabled = self.confirmButton.enabled = NO;
                    return;
                }
                self.save.enabled = self.confirmButton.enabled = YES;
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
    if ((tool != RSSave && tool != RSCopy) || _pending || !_save.enabled || !goShotCanStart(_canvas.owner))
        return;
    _pending = tool;
    if (_full)
        [self exportResult];
    else if (!_fetching)
        [self sample];
}

- (void)exportResult {
    if (!goShotCanStart(_canvas.owner)) {
        _pending = RSSelect;
        return;
    }
    _exporting = YES;
    _save.enabled = _confirmButton.enabled = NO;
    _status.stringValue = _canvas.labels[@"正在处理…"];
    RSBitmap *image = _strip.result;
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
            self.pending = RSSelect;
            self.save.enabled = self.confirmButton.enabled = YES;
            RSNotice(error);
        }
    });
}
@end

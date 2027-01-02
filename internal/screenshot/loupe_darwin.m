#import "shot.h"

// Use the same native pixel for magnification, the sRGB readout and the clipboard.
@implementation RSLoupe {
    CGImageRef _tile;
    CGContextRef _sample;
    unsigned _rgb;
    NSImage *_hints;
}

- (instancetype)init {
    if ((self = [super initWithFrame:NSMakeRect(0, 0, 144, 232)])) {
        self.wantsLayer = YES;
        CGColorSpaceRef space = CGColorSpaceCreateWithName(kCGColorSpaceSRGB);
        _sample = CGBitmapContextCreate(NULL, 25, 25, 8, 100, space,
                                        kCGBitmapByteOrder32Big | (CGBitmapInfo)kCGImageAlphaPremultipliedLast);
        CGColorSpaceRelease(space);
    }
    return self;
}

- (void)dealloc {
    CGImageRelease(_tile);
    CGContextRelease(_sample);
}

- (BOOL)isFlipped { return YES; }
- (BOOL)isOpaque { return YES; }
- (NSView *)hitTest:(NSPoint)point { return nil; }

- (void)follow:(NSPoint)cursor avoiding:(NSRect)avoid {
    RSCanvas *canvas = (RSCanvas *)self.superview;
    NSRect bounds = canvas.bounds;
    CGFloat w = NSWidth(self.frame), h = NSHeight(self.frame);
    CGFloat x = cursor.x + 20, y = cursor.y + 20;
    if (x + w > NSWidth(bounds))
        x = cursor.x - w - 20;
    if (y + h > NSHeight(bounds))
        y = cursor.y - h - 20;
    x = MAX(0, MIN(x, NSWidth(bounds) - w));
    y = MAX(0, MIN(y, NSHeight(bounds) - h));
    if (NSIntersectsRect(NSMakeRect(x, y, w, h), avoid) && NSMaxY(avoid) + 8 + h <= NSHeight(bounds))
        y = NSMaxY(avoid) + 8;
    [self setFrameOrigin:NSMakePoint(round(x), round(y))];

    CGImageRef image = canvas.frameImage.image;
    CGFloat width = CGImageGetWidth(image), height = CGImageGetHeight(image);
    NSPoint p = NSMakePoint(MAX(0, MIN(width - 1, floor(cursor.x * width / NSWidth(bounds)))),
                            MAX(0, MIN(height - 1, floor(cursor.y * height / NSHeight(bounds)))));
    if (_tile && NSEqualPoints(p, _pixel))
        return;
    _pixel = p;
    CGImageRelease(_tile);
    _tile = NULL;
    self.needsDisplay = YES;
}

// AppKit coalesces pointer events. Read a tile only when a frame or a copy needs it.
- (BOOL)sample {
    if (_tile)
        return YES;
    CGImageRef image = ((RSCanvas *)self.superview).frameImage.image;
    if (!image || !_sample)
        return NO;
    CGRect region = CGRectIntersection(CGRectMake(_pixel.x - 12, _pixel.y - 12, 25, 25),
                                       CGRectMake(0, 0, CGImageGetWidth(image), CGImageGetHeight(image)));
    CGImageRef crop = CGImageCreateWithImageInRect(image, region);
    if (!crop)
        return NO;
    if (region.size.width < 25 || region.size.height < 25)
        CGContextClearRect(_sample, CGRectMake(0, 0, 25, 25));
    CGContextSetBlendMode(_sample, kCGBlendModeCopy);
    CGContextDrawImage(_sample, CGRectMake(12 - (_pixel.x - region.origin.x), 13 + _pixel.y - CGRectGetMaxY(region),
                                          region.size.width, region.size.height), crop);
    CGImageRelease(crop);
    _tile = CGBitmapContextCreateImage(_sample);
    const uint8_t *p = (uint8_t *)CGBitmapContextGetData(_sample) + (12 * 25 + 12) * 4;
    _rgb = p[0] << 16 | p[1] << 8 | p[2];
    return _tile != NULL;
}

- (NSString *)colorValue {
    if (![self sample])
        return nil;
    return _hex ? [NSString stringWithFormat:@"#%06X", _rgb]
                : [NSString stringWithFormat:@"%u,%u,%u", _rgb >> 16, (_rgb >> 8) & 255, _rgb & 255];
}

- (void)setHex:(BOOL)hex {
    _hex = hex;
    self.needsDisplay = YES;
}

static void drawLine(NSString *line, CGFloat x, CGFloat y, NSDictionary *attrs) {
    NSSize size = [line sizeWithAttributes:attrs];
    [line drawAtPoint:NSMakePoint(x - size.width / 2, y - size.height / 2) withAttributes:attrs];
}

- (void)drawRect:(NSRect)dirty {
    NSDictionary *labels = ((RSCanvas *)self.superview).labels;
    [RSColor(0x1d2025) setFill];
    NSRectFill(self.bounds);
    NSDictionary *attrs = @{ NSFontAttributeName : [NSFont systemFontOfSize:12 weight:NSFontWeightSemibold],
                             NSForegroundColorAttributeName : NSColor.whiteColor };
    NSString *value = self.colorValue;
    if (!value) {
        drawLine(labels[@"无法读取色值"], 72, 157.5, attrs);
        return;
    }

    NSRect lens = NSMakeRect(0, 0, 144, 144), cell = NSMakeRect(69, 72, 6, 6);
    CGFloat hairline = 1 / self.window.backingScaleFactor;
    [NSGraphicsContext saveGraphicsState];
    NSRectClip(lens);
    CGContextRef ctx = NSGraphicsContext.currentContext.CGContext;
    CGContextSetInterpolationQuality(ctx, kCGInterpolationNone);
    CGContextTranslateCTM(ctx, NSMinX(cell) - 12 * NSWidth(cell), NSMaxY(cell) + 12 * NSHeight(cell));
    CGContextScaleCTM(ctx, NSWidth(cell), -NSHeight(cell));
    CGContextDrawImage(ctx, CGRectMake(0, 0, 25, 25), _tile);
    [NSGraphicsContext restoreGraphicsState];

    [[RSColor(0x456beb) colorWithAlphaComponent:0.45] setFill];
    NSRectFillUsingOperation(NSMakeRect(69, 0, 6, 144), NSCompositingOperationSourceOver);
    NSRectFillUsingOperation(NSMakeRect(0, 72, 144, 6), NSCompositingOperationSourceOver);
    [RSColor(_rgb) setFill];
    NSRectFill(cell);
    [NSColor.blackColor setFill];
    NSFrameRectWithWidth(cell, hairline);
    [RSColor(0x90959d) setFill];
    NSFrameRectWithWidth(self.bounds, hairline);

    NSString *position = [NSString stringWithFormat:@"%@: %.0f,%.0f", labels[@"坐标"], _pixel.x, _pixel.y];
    drawLine(position, 72, 157.5, attrs);
    NSString *color = [(_hex ? @"HEX:" : @"RGB:") stringByAppendingString:value];
    NSSize size = [color sizeWithAttributes:attrs];
    CGFloat left = 78 - size.width / 2;
    [RSColor(_rgb) setFill];
    NSRectFill(NSMakeRect(left - 12, 172.5, 8, 8));
    [color drawAtPoint:NSMakePoint(left, 176.5 - size.height / 2) withAttributes:attrs];

    if (!_hints) {
        _hints = [NSImage imageWithSize:NSMakeSize(142, 42) flipped:YES drawingHandler:^BOOL(NSRect rect) {
            drawLine(labels[@"按 ⌘ + C 复制色值"], 71, 9.5, attrs);
            drawLine(labels[@"按 Shift 切换 RGB/HEX"], 71, 28.5, attrs);
            return YES;
        }];
    }
    [_hints drawInRect:NSMakeRect(1, 186, 142, 42)];
}
@end

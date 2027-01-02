#import "shot.h"
#import <QuartzCore/QuartzCore.h>

// Use the same native pixel for magnification, the sRGB readout and the clipboard.
@implementation RSLoupe {
    CGImageRef _tile;
    CGContextRef _sample;
    unsigned _rgb;
    CALayer *_zoom, *_cell, *_readout, *_guide;
    BOOL _displayedHex, _recording;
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
    BOOL recording = canvas.captureMode == RSRecordMode;
    NSSize size = recording ? NSMakeSize(124, 160) : NSMakeSize(144, 232);
    if (!NSEqualSizes(self.frame.size, size)) {
        [self setFrameSize:size];
        self.needsDisplay = YES;
    }
    CGFloat gap = recording ? 10 : 20;
    CGFloat w = size.width, h = size.height;
    CGFloat x = cursor.x + gap, y = cursor.y + gap;
    if (x + w > NSWidth(bounds))
        x = cursor.x - w - gap;
    if (y + h > NSHeight(bounds))
        y = cursor.y - h - gap;
    x = MAX(0, MIN(x, NSWidth(bounds) - w));
    y = MAX(0, MIN(y, NSHeight(bounds) - h));
    if (NSIntersectsRect(NSMakeRect(x, y, w, h), avoid) && NSMaxY(avoid) + 8 + h <= NSHeight(bounds))
        y = NSMaxY(avoid) + 8;
    CGFloat scale = self.window.backingScaleFactor;
    [self setFrameOrigin:NSMakePoint(round(x * scale) / scale, round(y * scale) / scale)];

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

- (BOOL)wantsUpdateLayer { return YES; }

- (void)updateLayer {
    BOOL recording = ((RSCanvas *)self.superview).captureMode == RSRecordMode;
    if (_tile && _zoom.contents == (__bridge id)_tile && _displayedHex == _hex && recording == _recording)
        return;
    NSDictionary *labels = ((RSCanvas *)self.superview).labels;
    NSDictionary *attrs = @{ NSFontAttributeName : [NSFont systemFontOfSize:12 weight:NSFontWeightSemibold],
                             NSForegroundColorAttributeName : NSColor.whiteColor };
    CGFloat scale = self.window.backingScaleFactor;
    [CATransaction begin];
    [CATransaction setDisableActions:YES];
    if (!_zoom) {
        self.layer.masksToBounds = YES;
        _zoom = [CALayer layer];
        _zoom.magnificationFilter = kCAFilterNearest;
        [self.layer addSublayer:_zoom];

        _guide = [CALayer layer];
        _guide.contentsScale = scale;
        [self.layer addSublayer:_guide];
        // Match the copied sRGB value even if the compositor filters the zoomed texture.
        _cell = [CALayer layer];
        _cell.frame = NSMakeRect(69, 72, 6, 6);
        _cell.borderWidth = 1 / scale;
        _cell.borderColor = NSColor.blackColor.CGColor;
        [self.layer addSublayer:_cell];
        _readout = [CALayer layer];
        _readout.contentsScale = scale;
        [self.layer addSublayer:_readout];
    }

    if (!_guide.contents || recording != _recording) {
        _recording = recording;
        self.layer.backgroundColor = RSColor(recording ? 0 : 0x1d2025).CGColor;
        self.layer.borderWidth = recording ? 2 : 1 / scale;
        self.layer.borderColor = RSColor(recording ? 0x9e9e9e : 0x90959d).CGColor;
        // In both modes, the center of the guide points to source pixel (12,12).
        _zoom.frame = recording ? NSMakeRect(2, 2, 120, 118) : NSMakeRect(0, 0, 144, 144);
        _zoom.contentsRect = recording ? CGRectMake(0, 0, 1, 1) : CGRectMake(0.5 / 25, 0, 24.0 / 25, 24.0 / 25);
        _guide.frame = self.bounds;
        _cell.hidden = recording;
        _readout.frame = recording ? NSMakeRect(2, 120, 120, 38) : NSMakeRect(1, 148, 142, 38);
        _guide.contents = [NSImage imageWithSize:self.bounds.size flipped:YES drawingHandler:^BOOL(NSRect rect) {
            if (recording) {
                [RSColor(RSRecordingPink) setFill];
                NSRectFill(NSMakeRect(61, 2, 2, 118));
                NSRectFill(NSMakeRect(2, 61, 120, 2));
                return YES;
            }
            [[RSColor(0x456beb) colorWithAlphaComponent:0.45] setFill];
            NSRectFillUsingOperation(NSMakeRect(69, 0, 6, 144), NSCompositingOperationSourceOver);
            NSRectFillUsingOperation(NSMakeRect(0, 72, 144, 6), NSCompositingOperationSourceOver);
            drawLine(labels[@"按 ⌘ + C 复制色值"], 72, 195.5, attrs);
            drawLine(labels[@"按 Shift 切换 RGB/HEX"], 72, 214.5, attrs);
            return YES;
        }];
    }
    NSString *value = self.colorValue;
    _zoom.contents = (__bridge id)_tile;
    if (!recording)
        _cell.backgroundColor = value ? RSColor(_rgb).CGColor : NULL;
    _displayedHex = _hex;
    NSString *pattern = recording ? @"%@: (%.0f, %.0f)" : @"%@: %.0f,%.0f";
    NSString *position = value ? [NSString stringWithFormat:pattern, labels[@"坐标"], _pixel.x, _pixel.y]
                               : labels[@"无法读取色值"];
    NSString *color = value ? [(_hex ? @"HEX:" : @"RGB:") stringByAppendingString:value] : nil;
    unsigned rgb = _rgb;
    _readout.contents = [NSImage imageWithSize:_readout.bounds.size flipped:YES drawingHandler:^BOOL(NSRect rect) {
        if (recording) {
            NSDictionary *coords = attrs;
            if ([position sizeWithAttributes:attrs].width > 118)
                coords = @{NSFontAttributeName:[NSFont systemFontOfSize:10 weight:NSFontWeightSemibold],
                           NSForegroundColorAttributeName:NSColor.whiteColor};
            drawLine(position, 60, 7, coords);
            if (color)
                drawLine(color, 60, 29, attrs);
            return YES;
        }
        drawLine(position, 71, 9.5, attrs);
        if (color) {
            NSSize size = [color sizeWithAttributes:attrs];
            CGFloat left = 77 - size.width / 2;
            [RSColor(rgb) setFill];
            NSRectFill(NSMakeRect(left - 12, 24.5, 8, 8));
            [color drawAtPoint:NSMakePoint(left, 28.5 - size.height / 2) withAttributes:attrs];
        }
        return YES;
    }];
    [CATransaction commit];
}
@end

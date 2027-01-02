#import "shot.h"
#import <CoreImage/CoreImage.h>
#import <ImageIO/ImageIO.h>
#import <Vision/Vision.h>

NSRect RSBox(NSPoint a, NSPoint b) {
    return NSMakeRect(MIN(a.x, b.x), MIN(a.y, b.y), fabs(b.x - a.x), fabs(b.y - a.y));
}

NSRect RSSnap(NSArray<NSValue *> *windows, NSRect display, NSPoint local, CGFloat top) {
    NSPoint quartz = NSMakePoint(NSMinX(display) + local.x, top - NSMaxY(display) + local.y);
    for (NSValue *value in windows) {
        NSRect r = value.rectValue;
        if (!NSPointInRect(quartz, r))
            continue;
        r.origin.x -= NSMinX(display);
        r.origin.y -= top - NSMaxY(display);
        return NSIntersectionRect(r, (NSRect){NSZeroPoint, display.size});
    }
    return NSZeroRect;
}

static void drawImage(CGImageRef image, NSRect r) {
    CGContextRef ctx = NSGraphicsContext.currentContext.CGContext;
    CGContextSaveGState(ctx);
    CGContextTranslateCTM(ctx, r.origin.x, NSMaxY(r));
    CGContextScaleCTM(ctx, 1, -1);
    CGContextDrawImage(ctx, (CGRect){CGPointZero, r.size}, image);
    CGContextRestoreGState(ctx);
}

@implementation RSBitmap
- (instancetype)initWithImage:(CGImageRef)image size:(NSSize)size {
    if (!image)
        return nil;
    if ((self = [super init])) {
        _image = CGImageRetain(image);
        _size = size;
    }
    return self;
}
- (void)dealloc {
    CGImageRelease(_image);
}
- (BOOL)performRequest:(VNRequest *)request error:(NSError **)error {
    VNImageRequestHandler *handler = [[VNImageRequestHandler alloc] initWithCGImage:_image options:@{}];
    return [handler performRequests:@[ request ] error:error];
}
- (NSRect)pixels:(NSRect)rect {
    if (NSIsEmptyRect(rect))
        return NSZeroRect;
    CGFloat w = CGImageGetWidth(_image), h = CGImageGetHeight(_image);
    CGFloat sx = w / _size.width, sy = h / _size.height;
    NSRect scaled = NSMakeRect(rect.origin.x * sx, rect.origin.y * sy, rect.size.width * sx, rect.size.height * sy);
    return CGRectIntersection(CGRectIntegral(scaled), CGRectMake(0, 0, w, h));
}
- (NSRect)pointsForPixels:(NSRect)pixels {
    CGFloat x = _size.width / CGImageGetWidth(_image), y = _size.height / CGImageGetHeight(_image);
    return NSMakeRect(NSMinX(pixels) * x, NSMinY(pixels) * y, NSWidth(pixels) * x, NSHeight(pixels) * y);
}
- (void)draw {
    drawImage(_image, (NSRect){NSZeroPoint, _size});
}
@end

NSColor *RSColor(unsigned rgb) {
    return [NSColor colorWithSRGBRed:(rgb >> 16) / 255.0
                               green:((rgb >> 8) & 255) / 255.0
                                blue:(rgb & 255) / 255.0
                               alpha:1];
}

NSArray<NSColor *> *RSPalette(void) {
    static NSArray *colors;
    static dispatch_once_t once;
    dispatch_once(&once, ^{
        colors = @[
            RSColor(0xe2584d), RSColor(0xf5c746), RSColor(0x61ba5a), RSColor(0x426cec), RSColor(0x000000),
            RSColor(0x8f949c), RSColor(0xffffff)
        ];
    });
    return colors;
}

// Snapshot only a mask's source pixels before it writes to the same full-size RGBA canvas.
static CGImageRef copyRegion(CGContextRef ctx, NSRect pixels) {
    if (!CGRectContainsRect(CGRectMake(0, 0, CGBitmapContextGetWidth(ctx), CGBitmapContextGetHeight(ctx)), pixels))
        return NULL;
    size_t w = NSWidth(pixels), h = NSHeight(pixels);
    size_t stride = CGBitmapContextGetBytesPerRow(ctx);
    CGContextRef block = CGBitmapContextCreate(NULL, w, h, 8, w * 4, CGBitmapContextGetColorSpace(ctx),
                                               CGBitmapContextGetBitmapInfo(ctx));
    if (!block)
        return NULL;
    CGContextFlush(ctx);
    const unsigned char *src = CGBitmapContextGetData(ctx);
    unsigned char *dst = CGBitmapContextGetData(block);
    src += (size_t)NSMinY(pixels) * stride + (size_t)NSMinX(pixels) * 4;
    for (size_t row = 0; row < h; row++)
        memcpy(dst + row * w * 4, src + row * stride, w * 4);
    CGImageRef result = CGBitmapContextCreateImage(block);
    CGContextRelease(block);
    return result;
}

static BOOL redact(RSBitmap *frame, NSRect r, BOOL blur, CGFloat strength, BOOL composite) {
    NSRect pixels = [frame pixels:r];
    if (NSIsEmptyRect(pixels))
        return YES;
    NSRect destination = [frame pointsForPixels:pixels];
    CGImageRef sub = composite ? copyRegion(NSGraphicsContext.currentContext.CGContext, pixels)
                               : CGImageCreateWithImageInRect(frame.image, pixels);
    if (!sub) {
        [NSColor.blackColor setFill];
        NSRectFill(destination);
        return NO;
    }
    CIImage *ci = [CIImage imageWithCGImage:sub];
    CGFloat scale = CGImageGetWidth(frame.image) / frame.size.width;
    CIImage *filtered = [[ci imageByClampingToExtent]
        imageByApplyingFilter:blur ? @"CIGaussianBlur" : @"CIPixellate"
          withInputParameters:blur
                                  ? @{kCIInputRadiusKey : @(strength * 0.75 * scale)}
                                  : @{
                                        kCIInputScaleKey : @(strength * scale),
                                        kCIInputCenterKey : [CIVector vectorWithX:-pixels.origin.x Y:NSMaxY(pixels)]
                                    }];
    static CIContext *context;
    static dispatch_once_t once;
    dispatch_once(&once, ^{
        context = [CIContext contextWithOptions:@{kCIContextCacheIntermediates : @NO}];
    });
    CGImageRef result = [context createCGImage:filtered
                                      fromRect:ci.extent
                                        format:kCIFormatRGBA8
                                    colorSpace:CGImageGetColorSpace(sub)];
    CGImageRelease(sub);
    if (result) {
        drawImage(result, destination);
        CGImageRelease(result);
    } else {
        [NSColor.blackColor setFill];
        NSRectFill(destination);
    }
    return result != NULL;
}

@implementation RSEdit
- (instancetype)init {
    if ((self = [super init])) {
        _weight = 1;
        _fontSize = 16;
        _opacity = 0.3;
    }
    return self;
}
- (id)copyWithZone:(NSZone *)zone {
    RSEdit *edit = [RSEdit new];
    edit.tool = _tool;
    edit.colorIndex = _colorIndex;
    edit.weight = _weight;
    edit.fontSize = _fontSize;
    edit.opacity = _opacity;
    edit.freehand = _freehand;
    edit.reversed = _reversed;
    edit.from = _from;
    edit.to = _to;
    edit.text = _text;
    edit.stroke = _stroke.copy;
    return edit;
}
- (NSColor *)color {
    return RSPalette()[_colorIndex];
}
- (NSFont *)font {
    return [NSFont systemFontOfSize:_fontSize];
}
- (CGFloat)brushSize {
    if (_tool == RSArrow)
        return (CGFloat[]){16, 32, 48}[_weight];
    if (_tool == RSMosaic || _tool == RSBlur)
        return (CGFloat[]){12, 24, 40}[_weight];
    if (_tool == RSHighlight)
        return (CGFloat[]){8, 16, 24}[_weight];
    return (CGFloat[]){2, 4, 6}[_weight];
}
- (NSRect)textFrame {
    NSRect r = RSBox(_from, _to);
    if (_tool == RSTag) {
        r.origin.x = _reversed ? _from.x - r.size.width - 26 : _from.x + 26;
        r.origin.y = _from.y - r.size.height / 2;
    }
    return r;
}
- (NSRect)drawingBounds {
    NSRect r = RSBox(_from, _to);
    CGFloat padding = 1;
    switch (_tool) {
    case RSTag:
        return NSUnionRect(NSInsetRect(self.textFrame, -13, -11), NSMakeRect(_from.x - 5, _from.y - 5, 10, 10));
    case RSText:
    case RSWatermark:
        break;
    case RSStep:
        padding += MAX(_fontSize / 2 + 6, _fontSize * _text.length / 2);
        r = (NSRect){_from, NSZeroSize};
        break;
    default:
        if (_stroke)
            r = _stroke.controlPointBounds;
        padding += self.brushSize / 2;
    }
    return NSInsetRect(r, -padding, -padding);
}
- (void)drawTag {
    NSRect bubble = NSInsetRect(self.textFrame, -12, -10);
    [RSColor(0x494e58) setFill];
    [[NSBezierPath bezierPathWithRoundedRect:bubble xRadius:5 yRadius:5] fill];
    CGFloat side = _reversed ? -1 : 1;
    NSBezierPath *tip = [NSBezierPath bezierPath];
    [tip moveToPoint:NSMakePoint(_from.x + side * 15, _from.y - 8)];
    [tip lineToPoint:NSMakePoint(_from.x + side * 6, _from.y)];
    [tip lineToPoint:NSMakePoint(_from.x + side * 15, _from.y + 8)];
    [tip fill];
    [self.color setFill];
    [[NSBezierPath bezierPathWithOvalInRect:NSMakeRect(_from.x - 4, _from.y - 4, 8, 8)] fill];
}
- (void)drawWatermark:(NSRect)rect {
    NSDictionary *attributes = @{
        NSFontAttributeName : self.font,
        NSForegroundColorAttributeName : [self.color colorWithAlphaComponent:_opacity]
    };
    NSSize size = [_text sizeWithAttributes:attributes];
    [NSGraphicsContext saveGraphicsState];
    NSRectClip(rect);
    NSAffineTransform *transform = [NSAffineTransform transform];
    [transform translateXBy:NSMidX(rect) yBy:NSMidY(rect)];
    [transform rotateByDegrees:-25];
    [transform concat];
    CGFloat radius = hypot(NSWidth(rect), NSHeight(rect)) / 2;
    CGFloat dx = size.width + 84, dy = size.height + 64;
    for (NSInteger row = -ceil(radius / dy); row <= ceil(radius / dy); row++)
        for (NSInteger column = -ceil(radius / dx); column <= ceil(radius / dx); column++)
            [_text drawAtPoint:NSMakePoint(column * dx - size.width / 2, row * dy - size.height / 2)
                withAttributes:attributes];
    [NSGraphicsContext restoreGraphicsState];
}
- (BOOL)drawOn:(RSBitmap *)frame {
    return [self drawOn:frame composite:NO];
}
- (BOOL)drawOn:(RSBitmap *)frame composite:(BOOL)composite {
    NSRect rect = RSBox(_from, _to);
    [self.color set];
    NSBezierPath *path = nil;
    switch (_tool) {
    case RSRect:
        path = [NSBezierPath bezierPathWithRect:rect];
        break;
    case RSOval:
        path = [NSBezierPath bezierPathWithOvalInRect:rect];
        break;
    case RSHighlight:
        [[self.color colorWithAlphaComponent:0.38] set];
        // fall through
    case RSBrush:
        path = _stroke.copy;
        break;
    case RSLine:
        path = [NSBezierPath bezierPath];
        [path moveToPoint:_from];
        [path lineToPoint:_to];
        break;
    case RSArrow: {
        CGFloat dx = _to.x - _from.x, dy = _to.y - _from.y;
        CGFloat length = hypot(dx, dy);
        if (!length)
            return YES;
        CGFloat headLimit = (CGFloat[]){0.4, 0.55, 0.7}[_weight];
        CGFloat head = MIN(self.brushSize, length * headLimit);
        CGFloat neck = length - head, radius = head * (3.0 / 32);
        CGFloat tail = head * (2.5 / 32), shaft = head / 4;
        // Extend the 2:1 slopes so the rounded tip still ends at the cursor.
        CGFloat apex = length + radius * (sqrt(5) - 1);
        CGFloat wing = (apex - neck) / 2;
        NSPoint top = NSMakePoint(neck, -wing), tip = NSMakePoint(apex, 0), bottom = NSMakePoint(neck, wing);
        NSAffineTransform *t = [NSAffineTransform transform];
        [t translateXBy:_from.x yBy:_from.y];
        [t rotateByRadians:atan2(dy, dx)];
        path = [NSBezierPath bezierPath];
        [path moveToPoint:NSMakePoint(0, -tail)];
        [path lineToPoint:NSMakePoint(neck, -shaft)];
        [path appendBezierPathWithArcFromPoint:top toPoint:tip radius:radius];
        [path appendBezierPathWithArcFromPoint:tip toPoint:bottom radius:radius];
        [path appendBezierPathWithArcFromPoint:bottom toPoint:NSMakePoint(neck, shaft) radius:radius];
        [path lineToPoint:NSMakePoint(neck, shaft)];
        [path lineToPoint:NSMakePoint(0, tail)];
        [path closePath];
        [path transformUsingAffineTransform:t];
        [path fill];
        return YES;
    }
    case RSBlur:
    case RSMosaic: {
        CGFloat strength = (CGFloat[]){7, 12, 20}[_weight];
        if (!_freehand)
            return redact(frame, rect, _tool == RSBlur, strength, composite);
        CGContextRef ctx = NSGraphicsContext.currentContext.CGContext;
        CGContextSaveGState(ctx);
        CGContextAddPath(ctx, _stroke.CGPath);
        CGContextSetLineCap(ctx, kCGLineCapRound);
        CGContextSetLineJoin(ctx, kCGLineJoinRound);
        CGContextSetLineWidth(ctx, self.brushSize);
        CGContextReplacePathWithStrokedPath(ctx);
        NSRect region = CGRectIntegral(CGContextGetPathBoundingBox(ctx));
        CGContextClip(ctx);
        BOOL ok = redact(frame, NSIntersectionRect(region, (NSRect){NSZeroPoint, frame.size}), _tool == RSBlur,
                         strength, composite);
        CGContextRestoreGState(ctx);
        return ok;
    }
    case RSTag:
    case RSText:
        if (_tool == RSTag)
            [self drawTag];
        [_text drawInRect:self.textFrame
            withAttributes:@{
                NSFontAttributeName : self.font,
                NSForegroundColorAttributeName : _tool == RSTag ? NSColor.whiteColor : self.color
            }];
        return YES;
    case RSWatermark:
        [self drawWatermark:rect];
        return YES;
    case RSStep: {
        CGFloat d = _fontSize + 12;
        [[NSBezierPath bezierPathWithOvalInRect:NSMakeRect(_from.x - d / 2, _from.y - d / 2, d, d)] fill];
        NSDictionary *style = @{
            NSFontAttributeName : [NSFont boldSystemFontOfSize:_fontSize],
            NSForegroundColorAttributeName : _colorIndex == 6 || _colorIndex == 1 ? NSColor.blackColor
                                                                                  : NSColor.whiteColor
        };
        NSSize s = [_text sizeWithAttributes:style];
        [_text drawAtPoint:NSMakePoint(_from.x - s.width / 2, _from.y - s.height / 2) withAttributes:style];
        return YES;
    }
    default:
        return YES;
    }
    path.lineWidth = self.brushSize;
    path.lineCapStyle = NSLineCapStyleRound;
    path.lineJoinStyle = NSLineJoinStyleRound;
    [path stroke];
    return YES;
}
@end

static BOOL samplesEdits(RSEdit *edit, NSArray<RSEdit *> *edits, NSUInteger count) {
    if (edit.tool != RSMosaic && edit.tool != RSBlur)
        return NO;
    NSRect area = edit.drawingBounds;
    for (NSUInteger i = 0; i < count; i++)
        if (NSIntersectsRect(area, edits[i].drawingBounds))
            return YES;
    return NO;
}

static RSBitmap *snapshot(CGContextRef ctx, NSSize size) {
    CGImageRef cg = CGBitmapContextCreateImage(ctx);
    if (!cg)
        return nil;
    RSBitmap *image = [[RSBitmap alloc] initWithImage:cg size:size];
    CGImageRelease(cg);
    return image;
}

static RSBitmap *render(RSBitmap *frame, NSRect crop, NSArray<RSEdit *> *edits, NSProgress *work, CGContextRef *layer) {
    NSRect pixels = [frame pixels:crop];
    if (NSIsEmptyRect(pixels))
        return nil;
    size_t w = pixels.size.width, h = pixels.size.height;
    CGColorSpaceRef space = CGImageGetColorSpace(frame.image);
    CGContextRef ctx = CGBitmapContextCreate(NULL, w, h, 8, w * 4, space, (CGBitmapInfo)kCGImageAlphaPremultipliedLast);
    if (!ctx)
        return nil;
    CGContextTranslateCTM(ctx, -pixels.origin.x, h + pixels.origin.y);
    CGContextScaleCTM(ctx, CGImageGetWidth(frame.image) / frame.size.width,
                      -(CGImageGetHeight(frame.image) / frame.size.height));
    [NSGraphicsContext saveGraphicsState];
    NSGraphicsContext.currentContext = [NSGraphicsContext graphicsContextWithCGContext:ctx flipped:YES];
    [frame draw];
    BOOL rendered = YES, full = NSEqualRects(crop, (NSRect){NSZeroPoint, frame.size});
    for (NSUInteger i = 0; rendered && i < edits.count; i++) {
        @autoreleasepool {
            RSEdit *edit = edits[i];
            rendered = !work.cancelled && [edit drawOn:frame composite:(full && i > 0)];
        }
    }
    [NSGraphicsContext restoreGraphicsState];
    RSBitmap *result = rendered && !work.cancelled ? snapshot(ctx, [frame pointsForPixels:pixels].size) : nil;
    if (layer && result)
        *layer = ctx;
    else
        CGContextRelease(ctx);
    return result;
}

@implementation RSLayer {
    CGContextRef _ctx;
    RSBitmap *_frame;
}
- (instancetype)initWithFrame:(RSBitmap *)frame edits:(NSArray<RSEdit *> *)edits {
    if ((self = [super init])) {
        _frame = frame;
        _image = render(frame, (NSRect){NSZeroPoint, frame.size}, edits, nil, &_ctx);
        if (!_image)
            return nil;
    }
    return self;
}
- (void)dealloc {
    if (_ctx)
        CGContextRelease(_ctx);
}
- (BOOL)append:(RSEdit *)edit {
    // Drop the preview snapshot before updating its backing store to avoid a full-frame copy.
    _image = nil;
    [NSGraphicsContext saveGraphicsState];
    NSGraphicsContext.currentContext = [NSGraphicsContext graphicsContextWithCGContext:_ctx flipped:YES];
    BOOL rendered = [edit drawOn:_frame composite:YES];
    [NSGraphicsContext restoreGraphicsState];
    _image = rendered ? snapshot(_ctx, _frame.size) : nil;
    return _image != nil;
}
@end

RSBitmap *RSRender(RSBitmap *frame, NSRect crop, NSArray<RSEdit *> *edits, NSProgress *work) {
    if (work.cancelled || NSIsEmptyRect(crop))
        return nil;
    // A filter sampling previous marks needs their full extent, even after re-cropping.
    NSRect full = (NSRect){NSZeroPoint, frame.size};
    if (!NSEqualRects(full, crop)) {
        for (NSUInteger i = 1; i < edits.count; i++) {
            if (samplesEdits(edits[i], edits, i)) {
                RSBitmap *base = render(frame, full, edits, work, NULL);
                return base ? render(base, crop, @[], work, NULL) : nil;
            }
        }
    }
    return render(frame, crop, edits, work, NULL);
}

static NSData *encode(CGImageRef image, BOOL jpeg) {
    NSMutableData *data = [NSMutableData data];
    CGImageDestinationRef dest = CGImageDestinationCreateWithData(
        (__bridge CFMutableDataRef)data, jpeg ? CFSTR("public.jpeg") : CFSTR("public.png"), 1, NULL);
    if (!dest)
        return nil;
    CGImageDestinationAddImage(dest, image, NULL);
    BOOL ok = CGImageDestinationFinalize(dest);
    CFRelease(dest);
    return ok ? data : nil;
}

NSData *RSPNG(RSBitmap *image) { return encode(image.image, NO); }

void *shotEncode(void *image, bool jpeg, size_t *size) {
    @autoreleasepool {
        NSData *data = encode((CGImageRef)image, jpeg);
        if (!data.length)
            return NULL;
        *size = data.length;
        void *copy = malloc(*size);
        if (copy)
            memcpy(copy, data.bytes, *size);
        return copy;
    }
}

BOOL RSWrite(NSPasteboard *board, NSData *image, NSString *text) {
    NSPasteboardItem *item = [NSPasteboardItem new];
    BOOL ok = text ? [item setString:text forType:NSPasteboardTypeString]
                   : (image.length && [item setData:image forType:NSPasteboardTypePNG]);
    if (!ok)
        return NO;
    [board clearContents];
    return [board writeObjects:@[ item ]];
}

static BOOL recognizeText(RSBitmap *image, VNRecognizeTextRequest *request, NSArray<NSString *> *languages,
                          NSProgress *work, NSError **error, NSString **failure) {
    request.recognitionLevel = VNRequestTextRecognitionLevelAccurate;
    NSArray *available = [request supportedRecognitionLanguagesAndReturnError:nil];
    if (!available)
        return NO;
    for (NSString *lang in languages) {
        if (![available containsObject:lang]) {
            if (failure)
                *failure = @"不支持所选识别语言";
            return NO;
        }
    }
    request.recognitionLanguages = languages;
    work.cancellationHandler = ^{ [request cancel]; };
    return !work.cancelled && [image performRequest:request error:error];
}

NSString *RSRecognize(RSBitmap *image, NSArray<NSString *> *languages, NSProgress *work, NSString **failure) {
    if (work.cancelled)
        return nil;
    VNRecognizeTextRequest *request = [VNRecognizeTextRequest new];
    NSError *error = nil;
    NSString *reason = @"无法识别文字";
    BOOL ok = recognizeText(image, request, languages, work, &error, &reason);
    // A cold Vision reader can fail creating its E5RT compute operation before reading any text.
    if (!ok && !work.cancelled && [error.domain isEqual:@"TextRecognition.CRImageReaderError"] && error.code == 1) {
        NSUInteger previous = [VNRecognizeTextRequest.supportedRevisions indexLessThanIndex:request.revision];
        if (previous != NSNotFound) {
            request = [VNRecognizeTextRequest new];
            request.revision = previous;
            ok = recognizeText(image, request, languages, work, nil, nil);
        }
    }
    if (work.cancelled)
        return nil;
    if (!ok) {
        *failure = reason;
        return nil;
    }
    NSMutableArray *lines = [NSMutableArray array];
    for (VNRecognizedTextObservation *obs in request.results) {
        NSString *line = [obs topCandidates:1].firstObject.string;
        if (line.length)
            [lines addObject:line];
    }
    if (!lines.count) {
        *failure = @"未识别到文字";
        return nil;
    }
    return [lines componentsJoinedByString:@"\n"];
}

NSString *RSReadQR(RSBitmap *image, NSProgress *work, NSString **failure) {
    VNDetectBarcodesRequest *request = [VNDetectBarcodesRequest new];
    request.symbologies = @[ VNBarcodeSymbologyQR ];
    work.cancellationHandler = ^{ [request cancel]; };
    if (work.cancelled)
        return nil;
    if (![image performRequest:request error:nil]) {
        *failure = @"无法识别二维码";
        return nil;
    }
    NSMutableOrderedSet *values = [NSMutableOrderedSet orderedSet];
    for (VNBarcodeObservation *code in request.results)
        if (code.payloadStringValue.length)
            [values addObject:code.payloadStringValue];
    if (!values.count) {
        *failure = @"未检测到二维码";
        return nil;
    }
    return [values.array componentsJoinedByString:@"\n"];
}

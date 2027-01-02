#import "../shot.h"
#import <ImageIO/ImageIO.h>
#include <assert.h>

bool goShotReady(uint64_t id) { abort(); }
void goShotDenied(uint64_t id) { abort(); }
static bool paused;
bool goShotCanStart(uint64_t id) { return !paused; }
bool goShotCommitPin(uint64_t id) { abort(); }
void goShotEnd(uint64_t id) { assert(id == 42); }
uint64_t goShotReserve(uint64_t id, int64_t stride, int64_t height) {
    assert(id == 42 && stride == 612 * 4 && height == 190);
    return 93;
}
static unsigned closed;
void goShotClose(uint64_t owner, bool release) {
    assert(owner == 93 && release);
    closed++;
}
static uint64_t savedOwner;
static NSData *savedPNG;
char *goShotSave(uint64_t owner, void *image) {
    assert(owner == 42 || owner == 93);
    size_t size = 0;
    void *bytes = shotEncode(image, false, &size);
    assert(bytes && size);
    savedPNG = [NSData dataWithBytesNoCopy:bytes length:size freeWhenDone:YES];
    savedOwner = owner;
    return NULL;
}

@interface HiddenOverlay : RSOverlay
@end
@implementation HiddenOverlay
- (void)makeKeyWindow {
}
@end

static RSOverlay *hiddenPanel(NSRect rect) {
    RSOverlay *panel =
        [[HiddenOverlay alloc] initWithContentRect:rect
                                         styleMask:NSWindowStyleMaskNonactivatingPanel | NSWindowStyleMaskBorderless
                                           backing:NSBackingStoreBuffered
                                             defer:NO];
    panel.releasedWhenClosed = NO;
    return panel;
}

@interface RSCanvas (Test)
@property(nonatomic) NSRect crop;
@property(nonatomic, readonly) BOOL extract;
@property(nonatomic, readonly) NSProgress *outputWork;
@property(nonatomic, readonly) RSLayer *composite;
@property(nonatomic, strong) NSView *modes;
@property(nonatomic, strong) RSOCRCard *preview;
@property(nonatomic, strong) NSMutableArray *edits;
@property(nonatomic, strong) RSToolbar *toolbar;
@property(nonatomic, strong) NSTextView *editor;
- (void)finishText;
- (void)performTool:(RSTool)tool;
- (void)layoutToolbar;
@end
@interface RSToolbar (Test)
@property(nonatomic, readonly) NSRect menuRect;
@end
extern NSPanel *RSCreatePin(uint64_t, RSBitmap *, NSRect, NSDictionary *);

static RSBitmap *fixture(BOOL text) {
    CGColorSpaceRef space = CGColorSpaceCreateWithName(kCGColorSpaceDisplayP3);
    CGContextRef ctx =
        CGBitmapContextCreate(NULL, 800, 320, 8, 3200, space, (CGBitmapInfo)kCGImageAlphaPremultipliedLast);
    CGColorSpaceRelease(space);
    CGContextSetRGBFillColor(ctx, 1, 1, 1, 1);
    CGContextFillRect(ctx, CGRectMake(0, 0, 800, 320));
    if (text) {
        CGContextSetRGBFillColor(ctx, 1, 0, 0, 1);
        CGContextFillRect(ctx, CGRectMake(0, 240, 100, 80));
        [NSGraphicsContext saveGraphicsState];
        NSGraphicsContext.currentContext = [NSGraphicsContext graphicsContextWithCGContext:ctx flipped:NO];
        [@"SCREEN 12345" drawAtPoint:NSMakePoint(90, 105)
                      withAttributes:@{
                          NSFontAttributeName : [NSFont boldSystemFontOfSize:72],
                          NSForegroundColorAttributeName : NSColor.blackColor
                      }];
        [NSGraphicsContext restoreGraphicsState];
    }
    CGImageRef cg = CGBitmapContextCreateImage(ctx);
    RSBitmap *bitmap = [[RSBitmap alloc] initWithImage:cg size:NSMakeSize(400, 160)];
    CGImageRelease(cg);
    CGContextRelease(ctx);
    return bitmap;
}

static void stackedRedactions(void) {
    RSBitmap *frame = fixture(NO);
    NSRect crop = NSMakeRect(22, 21, 354, 103);
    RSEdit *brush = [RSEdit new];
    brush.tool = RSBrush;
    brush.colorIndex = 4;
    brush.weight = 2;
    brush.stroke = [NSBezierPath bezierPath];
    [brush.stroke moveToPoint:NSMakePoint(70, 50)];
    [brush.stroke lineToPoint:NSMakePoint(145, 50)];
    RSEdit *mask = [RSEdit new];
    mask.from = NSMakePoint(90, 49);
    mask.to = NSMakePoint(125, 51);
    for (RSTool tool = RSMosaic; tool <= RSBlur; tool++) {
        mask.tool = tool;
        RSBitmap *result = RSRender(frame, crop, @[ brush, mask ], nil);
        NSBitmapImageRep *rep = [[NSBitmapImageRep alloc] initWithCGImage:result.image];
        assert([[rep colorAtX:170 y:58] colorUsingColorSpace:NSColorSpace.displayP3ColorSpace].redComponent < 0.05);
    }
    frame = fixture(YES);
    RSEdit *wide = [RSEdit new];
    wide.from = NSMakePoint(10, 5);
    wide.to = NSMakePoint(130, 96);
    wide.tool = RSBlur;
    wide.weight = 2;
    mask.from = NSMakePoint(49, 20);
    mask.to = NSMakePoint(50, 21);
    NSRect pixel = NSMakeRect(49, 20, 1, 1);
    RSBitmap *first = RSRender(frame, pixel, @[ wide ], nil);
    RSBitmap *both = RSRender(frame, pixel, @[ wide, mask ], nil);
    NSRect full = (NSRect){NSZeroPoint, frame.size};
    RSLayer *layer = [[RSLayer alloc] initWithFrame:frame edits:@[ wide ]];
    RSBitmap *previous = layer.image;
    assert([layer append:mask]);
    assert([RSPNG(RSRender(previous, pixel, @[], nil)) isEqual:RSPNG(first)]);
    assert([RSPNG(RSRender(layer.image, pixel, @[], nil)) isEqual:RSPNG(both)]);
    assert([RSPNG(layer.image) isEqual:RSPNG(RSRender(frame, full, @[ wide, mask ], nil))]);
    for (RSBitmap *image in @[ first, both ]) {
        NSBitmapImageRep *rep = [[NSBitmapImageRep alloc] initWithCGImage:image.image];
        assert(rep.pixelsWide == 2 && rep.pixelsHigh == 2 && CGImageGetBytesPerRow(image.image) == 8);
        assert([[rep colorAtX:0 y:0] colorUsingColorSpace:NSColorSpace.displayP3ColorSpace].greenComponent > 0.25);
    }
}

static void imageTests(void) {
    stackedRedactions();
    NSValue *top = [NSValue valueWithRect:NSMakeRect(-80, -100, 160, 100)];
    NSValue *bottom = [NSValue valueWithRect:NSMakeRect(-240, -110, 160, 110)];
    NSRect r = RSSnap(@[ top, bottom ], NSMakeRect(-200, 900, 200, 200), NSMakePoint(130, 110), 900);
    assert(NSEqualRects(r, NSMakeRect(120, 100, 80, 100)));
    RSBitmap *frame = fixture(YES);
    NSRect bounds = NSMakeRect(0, 0, 400, 160);
    assert(NSEqualRects([frame pixels:NSMakeRect(5.25, 3.25, 2, 10)], NSMakeRect(10, 6, 5, 21)));
    assert(NSIsEmptyRect([frame pixels:NSMakeRect(5.25, 3.25, 0, 10)]));
    assert(!RSRender(frame, NSMakeRect(5.25, 3.25, 0, 10), @[], nil));
    RSBitmap *clipped = RSRender(frame, NSMakeRect(-5, -2, 15, 12), @[], nil);
    assert(NSEqualSizes(clipped.size, NSMakeSize(10, 10)));
    RSEdit *mask = [RSEdit new];
    mask.tool = RSBlur;
    mask.from = NSMakePoint(34.25, 0);
    mask.to = NSMakePoint(78.75, 38);
    NSRect inside = NSMakeRect(36, 4, 40, 30);
    NSData *fractional = RSPNG(RSRender(frame, inside, @[ mask ], nil));
    mask.from = NSMakePoint(34, 0);
    mask.to = NSMakePoint(79, 38);
    assert([fractional isEqual:RSPNG(RSRender(frame, inside, @[ mask ], nil))]);
    RSBitmap *crop = RSRender(frame, NSMakeRect(10, 5, 20, 10), @[], nil);
    assert(CGImageGetWidth(crop.image) == 40 && CGImageGetHeight(crop.image) == 20);
    assert(CGImageGetBytesPerRow(crop.image) == 160);
    NSBitmapImageRep *rep = [[NSBitmapImageRep alloc] initWithCGImage:crop.image];
    NSColor *red = [[rep colorAtX:10 y:10] colorUsingColorSpace:NSColorSpace.displayP3ColorSpace];
    NSBitmapImageRep *source = [[NSBitmapImageRep alloc] initWithCGImage:frame.image];
    NSColor *expected = [[source colorAtX:30 y:20] colorUsingColorSpace:NSColorSpace.displayP3ColorSpace];
    assert(expected.redComponent > 0.8 && expected.greenComponent < 0.4 && expected.blueComponent < 0.4);
    assert(fabs(red.redComponent - expected.redComponent) < 0.01 &&
           fabs(red.greenComponent - expected.greenComponent) < 0.01 &&
           fabs(red.blueComponent - expected.blueComponent) < 0.01);
    for (int jpeg = 0; jpeg <= 1; jpeg++) {
        size_t count = 0;
        void *encoded = shotEncode((void *)crop.image, jpeg, &count);
        assert(encoded && count);
        NSData *data = [NSData dataWithBytesNoCopy:encoded length:count freeWhenDone:YES];
        CGImageSourceRef src = CGImageSourceCreateWithData((__bridge CFDataRef)data, NULL);
        CGImageRef restored = CGImageSourceCreateImageAtIndex(src, 0, NULL);
        assert(CGImageGetWidth(restored) == 40);
        assert(CFEqual(CGColorSpaceGetName(CGImageGetColorSpace(restored)), kCGColorSpaceDisplayP3));
        CGImageRelease(restored);
        CFRelease(src);
    }
    NSArray *languages = @[ @"zh-Hans", @"zh-Hant", @"en-US" ];
    NSString *failure = nil;
    RSBitmap *rendered = RSRender(frame, bounds, @[], nil);
    NSProgress *cancelled = [NSProgress discreteProgressWithTotalUnitCount:1];
    [cancelled cancel];
    assert(!RSRender(frame, bounds, @[ mask ], cancelled));
    assert(!RSRecognize(rendered, languages, cancelled, &failure) && !failure);
    NSString *text = RSRecognize(rendered, languages, nil, &failure);
    assert([text containsString:@"12345"]);
    RSEdit *chinese = [RSEdit new];
    chinese.tool = RSText;
    chinese.fontSize = 32;
    chinese.colorIndex = 4;
    chinese.text = @"本地文字识别 12345";
    chinese.from = NSMakePoint(20, 24);
    chinese.to = NSMakePoint(380, 128);
    NSString *recognized = RSRecognize(RSRender(fixture(NO), bounds, @[ chinese ], nil), languages, nil, &failure);
    printf("Vision zh-Hans + digits: %s\n", recognized.UTF8String);
    assert([recognized containsString:@"文字"] && [recognized containsString:@"12345"]);
    assert(!RSRecognize(fixture(NO), languages, nil, &failure) && [failure isEqual:@"未识别到文字"]);
    assert(!RSRecognize(frame, @[ @"bad-language" ], nil, &failure) && [failure isEqual:@"不支持所选识别语言"]);
    for (RSTool tool = RSRect; tool <= RSStep; tool++) {
        RSEdit *edit = [RSEdit new];
        edit.tool = tool;
        edit.from = NSMakePoint(30, 40);
        edit.to = NSMakePoint(380, 134);
        edit.text = tool == RSText ? @"测试 Text" : @"1";
        edit.stroke = [NSBezierPath bezierPath];
        [edit.stroke moveToPoint:edit.from];
        [edit.stroke lineToPoint:edit.to];
        RSBitmap *result = RSRender(frame, bounds, @[ edit ], nil);
        assert(result && ![RSPNG(rendered) isEqual:RSPNG(result)]);
    }
    NSPasteboard *board = [NSPasteboard pasteboardWithUniqueName];
    assert(RSWrite(board, RSPNG(crop), nil));
    assert([board.pasteboardItems.firstObject.types isEqual:@[ NSPasteboardTypePNG ]]);
    assert(RSWrite(board, nil, text));
    assert([board.pasteboardItems.firstObject.types isEqual:@[ NSPasteboardTypeString ]]);
    [board releaseGlobally];
    printf("PASS mixed displays, clipping, orientation, P3 PNG/JPEG, annotations, Vision, private pasteboard\n");
}

static NSEvent *mouseWithFlags(RSCanvas *canvas, NSEventType type, NSPoint point, NSEventModifierFlags flags) {
    return [NSEvent mouseEventWithType:type
                              location:[canvas convertPoint:point toView:nil]
                         modifierFlags:flags
                             timestamp:0
                          windowNumber:canvas.window.windowNumber
                               context:nil
                           eventNumber:1
                            clickCount:1
                              pressure:1];
}

static NSEvent *mouse(RSCanvas *canvas, NSEventType type, NSPoint point) {
    return mouseWithFlags(canvas, type, point, 0);
}

static NSEvent *keyDown(NSWindow *window, NSString *key, unsigned short code, NSEventModifierFlags flags) {
    return [NSEvent keyEventWithType:NSEventTypeKeyDown
                            location:NSZeroPoint
                       modifierFlags:flags
                           timestamp:0
                        windowNumber:window.windowNumber
                             context:nil
                          characters:key
         charactersIgnoringModifiers:key
                           isARepeat:NO
                             keyCode:code];
}

static NSEvent *shortcut(NSWindow *window, NSString *key, unsigned short code, NSEventModifierFlags extra) {
    return keyDown(window, key, code, NSEventModifierFlagCommand | extra);
}

static void drag(RSCanvas *canvas, NSPoint from, NSPoint to) {
    [canvas mouseDown:mouse(canvas, NSEventTypeLeftMouseDown, from)];
    [canvas mouseDragged:mouse(canvas, NSEventTypeLeftMouseDragged, to)];
    [canvas mouseUp:mouse(canvas, NSEventTypeLeftMouseUp, to)];
}

static NSDictionary *catalog(NSString *language) {
    NSString *path = [NSString stringWithFormat:@"../localization/%@.json", language];
    NSData *data = [NSData dataWithContentsOfFile:path];
    assert(data);
    return [NSJSONSerialization JSONObjectWithData:data options:0 error:nil];
}

static RSBitmap *example(void) {
    NSSize size = NSMakeSize(870, 625);
    CGColorSpaceRef space = CGColorSpaceCreateWithName(kCGColorSpaceSRGB);
    CGContextRef ctx =
        CGBitmapContextCreate(NULL, 870, 625, 8, 870 * 4, space, (CGBitmapInfo)kCGImageAlphaPremultipliedLast);
    CGColorSpaceRelease(space);
    CGContextTranslateCTM(ctx, 0, 625);
    CGContextScaleCTM(ctx, 1, -1);
    [NSGraphicsContext saveGraphicsState];
    NSGraphicsContext.currentContext = [NSGraphicsContext graphicsContextWithCGContext:ctx flipped:YES];
    [NSColor.whiteColor setFill];
    NSRectFill((NSRect){NSZeroPoint, size});
    [RSColor(0xf0f1f3) setFill];
    NSRectFill(NSMakeRect(0, 0, 290, 625));
    [RSColor(0xeaecef) setFill];
    NSRectFill(NSMakeRect(290, 64, 580, 1));
    [[NSBezierPath bezierPathWithRoundedRect:NSMakeRect(356, 130, 314, 40) xRadius:8 yRadius:8] fill];
    [RSColor(0x57baa1) setFill];
    [[NSBezierPath bezierPathWithOvalInRect:NSMakeRect(316, 130, 32, 32)] fill];
    [@"Please finish the weekly report before Friday" drawAtPoint:NSMakePoint(368, 141)
                                                   withAttributes:@{
                                                       NSFontAttributeName : [NSFont systemFontOfSize:14],
                                                       NSForegroundColorAttributeName : RSColor(0x1f2329)
                                                   }];
    [NSGraphicsContext restoreGraphicsState];
    CGImageRef cg = CGBitmapContextCreateImage(ctx);
    RSBitmap *bitmap = [[RSBitmap alloc] initWithImage:cg size:size];
    CGImageRelease(cg);
    CGContextRelease(ctx);
    return bitmap;
}
static void snapshot(RSCanvas *canvas, const char *output, NSString *name) {
    if (!output)
        return;
    [canvas.window.contentView layoutSubtreeIfNeeded];
    BOOL detail = [name isEqual:@"toolbar"];
    NSRect area =
        detail ? NSMakeRect(96 * 870.0 / 688, 24 * 625.0 / 494, 564 * 870.0 / 688, 395 * 625.0 / 494) : canvas.bounds;
    NSBitmapImageRep *rep = [[NSBitmapImageRep alloc] initWithBitmapDataPlanes:NULL
                                                                    pixelsWide:detail ? 564 : 688
                                                                    pixelsHigh:detail ? 395 : 494
                                                                 bitsPerSample:8
                                                               samplesPerPixel:4
                                                                      hasAlpha:YES
                                                                      isPlanar:NO
                                                                colorSpaceName:NSCalibratedRGBColorSpace
                                                                   bytesPerRow:0
                                                                  bitsPerPixel:0];
    rep = [rep bitmapImageRepByRetaggingWithColorSpace:NSColorSpace.sRGBColorSpace];
    rep.size = area.size;
    [canvas cacheDisplayInRect:area toBitmapImageRep:rep];
    NSString *path = [[@(output) stringByDeletingLastPathComponent]
        stringByAppendingPathComponent:[name stringByAppendingString:@".png"]];
    assert([[rep representationUsingType:NSBitmapImageFileTypePNG properties:@{}] writeToFile:path atomically:YES]);
}

static NSButton *button(RSCanvas *canvas, NSString *key) {
    for (NSButton *b in canvas.toolbar.subviews)
        if ([b.toolTip hasPrefix:canvas.labels[key] ?: key]) {
            assert([canvas hitTest:NSMakePoint(NSMidX(b.frame), NSHeight(canvas.bounds) - NSMidY(b.frame))] == b);
            return b;
        }
    NSLog(@"missing button %@", key);
    abort();
}

static void choose(RSCanvas *canvas, NSString *key) {
    NSButton *b = button(canvas, key);
    assert(b.enabled);
    [b sendAction:b.action to:b.target];
}

@interface TestCanvas : RSCanvas
@property(nonatomic, strong) NSPasteboard *board;
@end
@implementation TestCanvas
- (NSPasteboard *)textPasteboard {
    return _board;
}
@end

static void waitForOutput(id owner) {
    assert([owner busy]);
    NSDate *end = [NSDate dateWithTimeIntervalSinceNow:15];
    while ([owner busy] && end.timeIntervalSinceNow > 0)
        [NSRunLoop.currentRunLoop runUntilDate:[NSDate dateWithTimeIntervalSinceNow:0.01]];
    assert(![owner busy]);
}

static void waitForText(RSCanvas *canvas, NSString *word) {
    waitForOutput(canvas);
    assert([canvas.preview.text localizedCaseInsensitiveContainsString:word]);
}

static void interactionTests(const char *output) {
    RSBitmap *bitmap = example();
    NSRect rect = (NSRect){NSZeroPoint, bitmap.size};
    RSOverlay *panel = hiddenPanel(rect);
    TestCanvas *canvas = [[TestCanvas alloc] initWithFrame:rect];
    canvas.owner = 42;
    canvas.frameImage = bitmap;
    canvas.labels = catalog(@"en");
    canvas.languages = @[ @"zh-Hans", @"zh-Hant", @"en-US" ];
    panel.contentView = canvas;
    [canvas track:NSMakePoint(260, 235)];
    snapshot(canvas, output, @"modes");
    [canvas mouseDown:mouse(canvas, NSEventTypeLeftMouseDown, NSMakePoint(324, 91))];
    [canvas mouseDragged:mouse(canvas, NSEventTypeLeftMouseDragged, NSMakePoint(733, 338))];
    [canvas mouseUp:mouse(canvas, NSEventTypeLeftMouseUp, NSMakePoint(752, 353))];
    assert(NSEqualRects(canvas.crop, NSMakeRect(324, 91, 428, 262)));
    RSToolbar *bar = canvas.toolbar;
    assert(NSEqualRects(bar.mainRect, NSMakeRect(222, 367, 528, 40)));
    assert(NSIsEmptyRect(bar.optionsRect) && !button(canvas, @"撤销").enabled);
    assert([canvas hitTest:NSMakePoint(350, 420)] == canvas);
    snapshot(canvas, output, @"selection");
    NSButton *rectangle = button(canvas, @"矩形");
    choose(canvas, @"矩形");
    assert(NSEqualRects(bar.optionsRect, NSMakeRect(222, 420, 289, 40)));
    NSButton *red = button(canvas, @"红色"), *yellow = button(canvas, @"黄色");
    choose(canvas, @"黄色");
    choose(canvas, @"细线");
    assert(button(canvas, @"矩形") == rectangle && [rectangle.accessibilityValue boolValue]);
    assert(button(canvas, @"黄色") == yellow && [yellow.accessibilityValue boolValue]);
    assert(button(canvas, @"红色") == red && ![red.accessibilityValue boolValue]);
    snapshot(canvas, output, @"shapes");
    snapshot(canvas, output, @"toolbar");
    choose(canvas, @"粗线");
    drag(canvas, NSMakePoint(365, 120), NSMakePoint(680, 184));
    assert(canvas.edits.count == 1);
    RSEdit *shape = canvas.edits.firstObject;
    choose(canvas, @"蓝色");
    choose(canvas, @"细线");
    assert(shape.weight == 2 && shape.colorIndex == 1);
    choose(canvas, @"矩形");
    assert(NSIsEmptyRect(bar.optionsRect) && ![rectangle.accessibilityValue boolValue]);
    choose(canvas, @"撤销");
    assert(canvas.edits.count == 0);
    choose(canvas, @"文字");
    [canvas mouseDown:mouse(canvas, NSEventTypeLeftMouseDown, NSMakePoint(550, 210))];
    choose(canvas, @"绿色");
    snapshot(canvas, output, @"text");
    NSButton *size = button(canvas, @"字号");
    choose(canvas, @"字号");
    assert(size.isAccessibilityExpanded && [size.accessibilityValue isEqual:@"12pt"]);
    [canvas.editor doCommandBySelector:@selector(cancelOperation:)];
    assert(!size.isAccessibilityExpanded && canvas.editor);
    choose(canvas, @"字号");
    choose(canvas, @"24pt");
    assert(!size.isAccessibilityExpanded && [size.accessibilityValue isEqual:@"24pt"] &&
           canvas.editor.font.pointSize == 24);
    canvas.editor.string = @"完成报告";
    [canvas mouseDown:mouse(canvas, NSEventTypeLeftMouseDown, NSMakePoint(392, 150))];
    assert(NSEqualPoints(((RSEdit *)canvas.edits.firstObject).from, NSMakePoint(550, 210)));
    [canvas finishText];
    assert(((RSEdit *)canvas.edits.firstObject).fontSize == 24);
    choose(canvas, @"撤销");
    choose(canvas, @"标签");
    NSPoint dot = NSMakePoint(550, 213);
    [canvas mouseDown:mouse(canvas, NSEventTypeLeftMouseDown, dot)];
    canvas.editor.string = @"Friday";
    choose(canvas, @"黄色");
    snapshot(canvas, output, @"tag");
    [canvas finishText];
    RSEdit *tag = canvas.edits.lastObject;
    assert(!tag.reversed);
    [canvas mouseDown:mouse(canvas, NSEventTypeLeftMouseDown, dot)];
    assert(((RSEdit *)canvas.edits.lastObject).reversed);
    choose(canvas, @"撤销");
    assert(canvas.edits.count == 1 && !((RSEdit *)canvas.edits.lastObject).reversed);
    [canvas performTool:RSRedo];
    assert(((RSEdit *)canvas.edits.lastObject).reversed);
    choose(canvas, @"马赛克");
    drag(canvas, NSMakePoint(dot.x + 2, dot.y), NSMakePoint(dot.x + 65, dot.y + 37));
    assert(canvas.edits.count == 2 && ((RSEdit *)canvas.edits.lastObject).tool == RSMosaic);
    assert(((RSEdit *)canvas.edits.firstObject).reversed);
    choose(canvas, @"撤销");
    choose(canvas, @"标签");
    choose(canvas, @"撤销");
    choose(canvas, @"撤销");
    NSPoint edge = NSMakePoint(NSMinX(canvas.crop) + 9, 214);
    [canvas mouseDown:mouse(canvas, NSEventTypeLeftMouseDown, edge)];
    canvas.editor.string = @"Tag";
    [canvas finishText];
    [canvas mouseDown:mouse(canvas, NSEventTypeLeftMouseDown, edge)];
    assert(NSContainsRect(canvas.crop, ((RSEdit *)canvas.edits.lastObject).textFrame));
    choose(canvas, @"撤销");
    assert(!canvas.edits.count);
    choose(canvas, @"马赛克");
    choose(canvas, @"自由涂抹");
    drag(canvas, NSMakePoint(425, 144), NSMakePoint(515, 144));
    assert(((RSEdit *)canvas.edits.lastObject).freehand);
    snapshot(canvas, output, @"mosaic");
    choose(canvas, @"框选涂抹");
    drag(canvas, NSMakePoint(545, 134), NSMakePoint(598, 165));
    assert(!((RSEdit *)canvas.edits.lastObject).freehand);
    snapshot(canvas, output, @"rectangle-mosaic");
    choose(canvas, @"撤销");
    choose(canvas, @"撤销");
    NSPoint grip = NSMakePoint(NSMinX(bar.mainRect) + 20, NSMidY(bar.mainRect));
    NSRect start = bar.mainRect, options = bar.optionsRect;
    [bar mouseDown:mouse(canvas, NSEventTypeLeftMouseDown, grip)];
    [bar mouseDragged:mouse(canvas, NSEventTypeLeftMouseDragged, NSMakePoint(200, 395))];
    [bar mouseUp:mouse(canvas, NSEventTypeLeftMouseUp, grip)];
    assert(NSEqualRects(start, bar.mainRect) && NSEqualRects(options, bar.optionsRect));
    [bar mouseDown:mouse(canvas, NSEventTypeLeftMouseDown, grip)];
    [bar mouseDragged:mouse(canvas, NSEventTypeLeftMouseDragged, NSMakePoint(115, 512))];
    [bar mouseUp:mouse(canvas, NSEventTypeLeftMouseUp, NSMakePoint(20, 615))];
    assert(NSMinX(bar.mainRect) == 8 && NSMaxY(bar.optionsRect) < NSMinY(bar.mainRect));
    grip = NSMakePoint(NSMinX(bar.mainRect) + 20, NSMidY(bar.mainRect));
    [bar mouseDown:mouse(canvas, NSEventTypeLeftMouseDown, grip)];
    [bar mouseUp:mouse(canvas, NSEventTypeLeftMouseUp, grip)];
    assert(button(canvas, @"水印").image);
    assert(button(canvas, @"模糊").image);
    assert(button(canvas, @"序号").image);
    snapshot(canvas, output, @"more");
    choose(canvas, @"水印");
    assert(canvas.editor);
    canvas.editor.string = @"Draft";
    choose(canvas, @"不透明度");
    choose(canvas, @"50%");
    [canvas finishText];
    assert(((RSEdit *)canvas.edits.lastObject).opacity == 0.5);
    choose(canvas, @"撤销");
    for (int i = 0; i < 2; ++i) {
        [bar mouseDown:mouse(canvas, NSEventTypeLeftMouseDown, grip)];
        [bar mouseUp:mouse(canvas, NSEventTypeLeftMouseUp, grip)];
        choose(canvas, @"水印");
        assert((canvas.editor != nil) == (i == 0));
    }
    assert(!canvas.editor && !canvas.edits.count);
    [canvas performTool:RSSelect];
    [bar resetPosition];
    [canvas layoutToolbar];
    puts("PASS toolbar hit testing, colors, weight, size, tags, mosaic modes, drag, edge placement and watermark");
    [canvas resetSelection];
    panel.contentView = nil;
    canvas = [[TestCanvas alloc] initWithFrame:rect];
    panel.contentView = canvas;
    canvas.owner = 42;
    canvas.frameImage = bitmap;
    canvas.labels = catalog(@"zh");
    canvas.languages = @[ @"zh-Hans", @"zh-Hant", @"en-US" ];
    canvas.board = [NSPasteboard pasteboardWithUniqueName];
    TestCanvas *otherScreen = [[TestCanvas alloc] initWithFrame:rect];
    RSOverlay *second = hiddenPanel(NSOffsetRect(rect, NSWidth(rect), 0));
    second.contentView = otherScreen;
    otherScreen.labels = canvas.labels;
    otherScreen.frameImage = bitmap;
    [otherScreen track:NSMakePoint(260, 235)];
    NSButton *extract = otherScreen.modes.subviews.lastObject;
    [extract sendAction:extract.action to:extract.target];
    assert(otherScreen.modes.subviews.lastObject == extract && [extract.accessibilityValue boolValue]);
    [canvas track:NSMakePoint(260, 235)];
    assert(canvas.extract && !otherScreen.extract && !otherScreen.modes.superview);
    snapshot(canvas, output, @"modes-zh");
    drag(canvas, NSMakePoint(355, 122), NSMakePoint(681, 179));
    waitForText(canvas, @"report");
    assert(!canvas.extract);
    snapshot(canvas, output, @"ocr");
    NSString *recognized = canvas.preview.text.copy;
    NSInteger beforeReturn = canvas.board.changeCount;
    assert([second performKeyEquivalent:keyDown(second, @"\r", 36, 0)]);
    assert(canvas.board.changeCount == beforeReturn && canvas.preview && ![canvas.preview.text isEqual:recognized]);
    NSRect card = canvas.preview.frame;
    NSPoint background = NSMakePoint(NSMinX(card) + 35, NSMaxY(card) - 27);
    NSView *hit = [canvas hitTest:NSMakePoint(background.x, NSHeight(canvas.bounds) - background.y)];
    assert(hit == canvas.preview);
    [hit mouseDown:mouse(canvas, NSEventTypeLeftMouseDown, background)];
    [hit mouseUp:mouse(canvas, NSEventTypeLeftMouseUp, background)];
    assert(canvas.preview && NSEqualRects(canvas.crop, NSMakeRect(355, 122, 326, 57)));
    NSTextView *content = (NSTextView *)panel.firstResponder;
    assert([content isKindOfClass:NSTextView.class]);
    content.string = @"完成报告\nFriday";
    content.selectedRange = NSMakeRange(0, 4);
    paused = true;
    [canvas copyText];
    assert(canvas.board.changeCount == beforeReturn && canvas.preview);
    paused = false;
    assert([content performKeyEquivalent:shortcut(panel, @"c", 31, 0)]);
    assert([[canvas.board stringForType:NSPasteboardTypeString] isEqual:@"完成报告"]);
    [canvas copyText];
    assert([[canvas.board stringForType:NSPasteboardTypeString] isEqual:content.string]);
    assert([canvas.board.pasteboardItems.firstObject.types isEqual:@[ NSPasteboardTypeString ]]);
    [canvas clearPreview];
    assert(!canvas.preview && !canvas.toolbar.hidden && canvas.toolbar.superview == canvas);
    assert(!panel.visible && !panel.keyWindow);
    choose(canvas, @"识别文字");
    waitForText(canvas, @"Friday");
    NSInteger writes = canvas.board.changeCount;
    [content copy:nil];
    [content cancelOperation:nil];
    assert(canvas.board.changeCount == writes && canvas.preview);
    [(NSTextView *)panel.firstResponder cancelOperation:nil];
    assert(!canvas.preview && !canvas.toolbar.hidden);
    NSRect snap = NSMakeRect(40, 35, 538, 368);
    for (RSCanvas *screen in @[ otherScreen, canvas ]) {
        screen.primaryTop = NSMaxY(screen.window.frame);
        screen.windows = @[ [NSValue valueWithRect:NSOffsetRect(snap, NSMinX(screen.window.frame), 0)] ];
        drag(screen, NSMakePoint(100, 100), NSMakePoint(101, screen == canvas ? 101 : 100));
        assert(NSEqualRects(screen.crop, snap) && !screen.toolbar.hidden);
    }
    second.contentView = nil;
    [second close];
    choose(canvas, @"识别文字");
    NSProgress *pending = canvas.outputWork;
    assert(pending && !pending.cancelled);
    panel.contentView = nil;
    assert(pending.cancelled && !canvas.outputWork && !canvas.frameImage);
    [canvas.board releaseGlobally];
    [panel close];
    puts("PASS auto Vision OCR, edited text, selected and full plain text copy on private board, return to markup");
}

static void compactMenuTests(void) {
    for (NSNumber *value in @[ @560, @870 ]) {
        CGFloat width = value.doubleValue;
        NSRect rect = NSMakeRect(0, 0, width, 224);
        RSOverlay *panel = hiddenPanel(rect);
        RSCanvas *canvas = [[RSCanvas alloc] initWithFrame:rect];
        canvas.owner = 42;
        canvas.labels = catalog(@"zh");
        canvas.frameImage = [[RSBitmap alloc] initWithImage:fixture(NO).image size:rect.size];
        panel.contentView = canvas;
        drag(canvas, NSMakePoint(20, 20), NSMakePoint(width - 117, 135));
        choose(canvas, @"文字");
        choose(canvas, @"字号");
        RSToolbar *bar = canvas.toolbar;
        NSRect menu = bar.menuRect;
        assert(!NSIsEmptyRect(menu) && NSContainsRect(rect, menu));
        for (NSButton *control in bar.subviews)
            if (!control.hidden && ![control.toolTip hasSuffix:@"pt"])
                assert(!NSIntersectsRect(control.frame, menu));
        assert([bar hitTest:NSMakePoint(NSMinX(menu) + 2, NSMidY(menu))] == bar);
        assert([canvas handleKey:keyDown(panel, @"\e", 53, 0)] && NSIsEmptyRect(bar.menuRect));
        choose(canvas, @"字号");
        [canvas mouseDown:mouse(canvas, NSEventTypeLeftMouseDown, NSMakePoint(35, 32))];
        assert(NSIsEmptyRect(bar.menuRect) && !canvas.editor);
        choose(canvas, @"字号");
        choose(canvas, @"24pt");
        assert([button(canvas, @"字号").accessibilityValue isEqual:@"24pt"]);
        panel.contentView = nil;
        [panel close];
    }
}

static void crossDisplayTests(void) {
    NSRect rect = NSMakeRect(0, 0, 800, 320);
    RSOverlay *panel = hiddenPanel(rect), *second = hiddenPanel(NSOffsetRect(rect, NSWidth(rect), 0));
    RSCanvas *a = [[TestCanvas alloc] initWithFrame:rect], *b = [[TestCanvas alloc] initWithFrame:rect];
    NSMutableDictionary *labels = catalog(@"en").mutableCopy;
    labels[@"截图已保存"] = @""; // No desktop toast for a fixture.
    labels[@"未识别到文字"] = @"";
    for (RSCanvas *c in @[ a, b ]) {
        c.owner = 42;
        c.labels = labels;
        c.frameImage = [[RSBitmap alloc] initWithImage:fixture(YES).image size:rect.size];
        c.languages = @[ @"zh-Hans", @"zh-Hant", @"en-US" ];
    }
    panel.contentView = a;
    second.contentView = b;
    NSPoint start = NSMakePoint(30, 20), end = NSMakePoint(740, 295);
    drag(a, start, end);
    [a performTool:RSBlur];
    choose(a, @"粗线");
    drag(a, NSMakePoint(62, 85), NSMakePoint(715, 235));
    [a performTool:RSBlur];
    NSData *masked = RSPNG(RSRender(a.frameImage, a.crop, a.edits, nil));
    NSData *plain = RSPNG(RSRender(a.frameImage, a.crop, @[], nil));
    assert(![masked isEqual:plain]);
    drag(b, start, end);
    assert(!a.composite && b.edits.count == 0);
    drag(a, start, end);
    assert([masked isEqual:RSPNG(RSRender(a.frameImage, a.crop, a.edits, nil))]);
    [a performTool:RSUndo];
    assert(a.edits.count == 0);
    [a performTool:RSRedo];
    assert(a.edits.count == 1);
    [a performTool:RSText];
    [a mouseDown:mouse(a, NSEventTypeLeftMouseDown, NSMakePoint(180, 36))];
    assert(panel.firstResponder == a.editor);
    [a.editor setMarkedText:@"输入" selectedRange:NSMakeRange(2, 0) replacementRange:NSMakeRange(NSNotFound, 0)];
    assert(a.editor.hasMarkedText);
    [panel performKeyEquivalent:shortcut(panel, @"s", 1, 0)];
    assert(!a.busy && a.editor.hasMarkedText);
    [a.editor unmarkText];
    a.editor.string = @"PUBLIC 67890";
    assert([panel performKeyEquivalent:shortcut(panel, @"s", 1, 0)]);
    waitForOutput(a);
    assert(!a.editor && a.edits.count == 2 && savedOwner == 42);
    assert([savedPNG isEqual:RSPNG(RSRender(a.frameImage, a.crop, a.edits, nil))] && ![savedPNG isEqual:masked]);
    [a performTool:RSOCR];
    waitForText(a, @"67890");
    assert(![a.preview.text containsString:@"12345"] &&
           ![a.preview.text localizedCaseInsensitiveContainsString:@"SCREEN"]);
    printf("PASS reselected mask, undo/redo, IME, Cmd+S, Vision on annotated crop: %s\n", a.preview.text.UTF8String);
    panel.contentView = nil;
    second.contentView = nil;
    [panel close];
    [second close];
}

static void panelTests(const char *output) {
    NSDictionary *labels = catalog(@"zh");
    __weak RSBitmap *oldFrame;
    __weak RSBitmap *pinImage;
    NSPanel *pin;
    NSData *expected;
    @autoreleasepool {
        RSBitmap *original = fixture(YES);
        oldFrame = original;
        RSBitmap *crop = RSRender(original, NSMakeRect(28, 26, 320, 105), @[], nil);
        pinImage = crop;
        expected = RSPNG(crop);
        assert(CGImageGetBytesPerRow(crop.image) == 640 * 4);
        pin = RSCreatePin(93, crop, NSMakeRect(-99999, -99999, 320, 105), labels);
    }
    assert(!oldFrame);
    assert(!pin.visible && pin.level == NSFloatingWindowLevel && NSContainsRect(pin.screen.visibleFrame, pin.frame));
    NSButton *save = [pin.contentView viewWithTag:RSSave];
    assert([save.toolTip isEqual:labels[@"保存"]]);
    NSMutableDictionary *english = catalog(@"en").mutableCopy;
    english[@"截图已保存"] = @"";
    NSData *json = [NSJSONSerialization dataWithJSONObject:english options:0 error:nil];
    shotLocalizePins([[NSString alloc] initWithData:json encoding:NSUTF8StringEncoding].UTF8String);
    assert([save.toolTip isEqual:english[@"保存"]] && [save.accessibilityLabel isEqual:save.toolTip]);
    RSBitmap *bitmap = fixture(YES);
    NSRect rect = NSMakeRect(0, 0, 800, 320);
    RSOverlay *panel = hiddenPanel(rect);
    RSCanvas *canvas = [[RSCanvas alloc] initWithFrame:rect];
    canvas.owner = 42;
    canvas.frameImage = [[RSBitmap alloc] initWithImage:bitmap.image size:rect.size];
    canvas.labels = labels;
    panel.contentView = canvas;
    assert(panel.canBecomeKeyWindow && !panel.visible);
    drag(canvas, NSMakePoint(68, 50), NSMakePoint(540, 240));
    assert(NSEqualRects(canvas.crop, NSMakeRect(68, 50, 472, 190)));
    @autoreleasepool {
        assert(pinImage);
        [save sendAction:save.action to:save.target];
        waitForOutput(pin);
        assert(savedOwner == 93 && [savedPNG isEqual:expected] && !canvas.busy && canvas.window == panel);
        [pin close];
    }
    assert(closed == 1);
    assert(!pinImage);
    puts("PASS previous frame released, localized pin saved unchanged during new capture and released on close");
    drag(canvas, NSMakePoint(540, 145), NSMakePoint(680, 120));
    assert(NSEqualRects(canvas.crop, NSMakeRect(68, 50, 612, 190)));
    assert(canvas.toolbar.subviews.count == 14);
    assert(NSWidth(canvas.toolbar.mainRect) == 528 && NSHeight(canvas.toolbar.mainRect) == 40);
    for (RSTool tool = RSRect; tool <= RSArrow; tool++) {
        [canvas performTool:tool];
        NSPoint start = NSMakePoint(660, 80);
        [canvas mouseDown:mouse(canvas, NSEventTypeLeftMouseDown, start)];
        [canvas
            mouseUp:mouseWithFlags(canvas, NSEventTypeLeftMouseUp, NSMakePoint(755, 162), NSEventModifierFlagShift)];
        assert(NSEqualPoints(((RSEdit *)canvas.edits.lastObject).to, NSMakePoint(680, 100)));
        [canvas performTool:RSUndo];
        [canvas performTool:tool];
    }
    [canvas performTool:RSArrow];
    [canvas mouseDown:mouse(canvas, NSEventTypeLeftMouseDown, NSMakePoint(600, 80))];
    [canvas mouseDragged:mouse(canvas, NSEventTypeLeftMouseDragged, NSMakePoint(571, 105))];
    [canvas mouseUp:mouse(canvas, NSEventTypeLeftMouseUp, NSMakePoint(555, 133))];
    assert(canvas.edits.count == 1 && NSEqualPoints(((RSEdit *)canvas.edits.lastObject).to, NSMakePoint(555, 133)));
    assert(![canvas handleKey:shortcut(panel, @"y", 6, 0)]);
    assert(![canvas handleKey:shortcut(panel, @"z", 6, NSEventModifierFlagOption)]);
    for (int redo = 0; redo <= 1; ++redo) {
        NSEvent *event = shortcut(panel, redo ? @"Z" : @"z", 16, redo ? NSEventModifierFlagShift : 0);
        assert([panel performKeyEquivalent:event]);
        assert(canvas.edits.count == redo);
    }
    [canvas performTool:RSText];
    [canvas mouseDown:mouse(canvas, NSEventTypeLeftMouseDown, NSMakePoint(124, 68))];
    assert(canvas.editor);
    [canvas performTool:RSUndo];
    assert(!canvas.editor && canvas.edits.count == 1);
    [canvas mouseDown:mouse(canvas, NSEventTypeLeftMouseDown, NSMakePoint(124, 68))];
    assert(canvas.editor);
    canvas.editor.string = @"本地识别";
    NSRect selection = canvas.crop;
    drag(canvas, NSMakePoint(36, 32), NSMakePoint(45, 39));
    assert(NSEqualRects(canvas.crop, selection));
    assert(canvas.edits.count == 2 && !canvas.editor);
    [canvas performTool:RSMosaic];
    drag(canvas, NSMakePoint(365, 104), NSMakePoint(530, 217));
    assert(canvas.edits.count == 3);
    RSBitmap *masked = RSRender(canvas.frameImage, canvas.crop, canvas.edits, nil);
    RSBitmap *unmasked =
        RSRender(canvas.frameImage, canvas.crop, [canvas.edits subarrayWithRange:NSMakeRange(0, 2)], nil);
    assert(![RSPNG(masked) isEqual:RSPNG(unmasked)]);
    NSBitmapImageRep *rep = [canvas bitmapImageRepForCachingDisplayInRect:rect];
    [canvas cacheDisplayInRect:rect toBitmapImageRep:rep];
    assert(rep.pixelsWide >= 800 && rep.pixelsHigh >= 320);
    if (output)
        assert([[rep representationUsingType:NSBitmapImageFileTypePNG properties:@{}] writeToFile:@(output)
                                                                                       atomically:YES]);
    assert(canvas.composite.image);
    [canvas performTool:RSUndo];
    assert(!canvas.composite && canvas.edits.count == 2);
    [canvas cacheDisplayInRect:rect toBitmapImageRep:rep];
    assert(canvas.composite.image);
    [canvas performTool:RSRedo];
    assert(canvas.edits.count == 3);
    assert([RSPNG(canvas.composite.image) isEqual:RSPNG(RSRender(canvas.frameImage, rect, canvas.edits, nil))]);
    assert(!panel.visible && !panel.keyWindow);
    paused = true;
    [canvas performTool:RSOCR];
    [canvas performTool:RSPin];
    assert(!canvas.busy && !canvas.toolbar.hidden);
    paused = false;
    [canvas performTool:RSPin];
    NSProgress *pinWork = canvas.outputWork;
    panel.contentView = nil;
    assert(pinWork.cancelled && !canvas.busy && !canvas.window && !canvas.frameImage && !canvas.composite);
    NSDate *deadline = [NSDate dateWithTimeIntervalSinceNow:5];
    while (closed < 2 && deadline.timeIntervalSinceNow > 0)
        [NSRunLoop.currentRunLoop runUntilDate:[NSDate dateWithTimeIntervalSinceNow:0.01]];
    assert(closed == 2);
    [panel close];
    puts("PASS offscreen canvas drag/resize, toolbar, undo/redo, CJK text, rendered mosaic, teardown and pin clamping");
}

int main(int argc, char **argv) {
    @autoreleasepool {
        [NSApplication sharedApplication];
        [NSApp setActivationPolicy:NSApplicationActivationPolicyProhibited];
        imageTests();
        interactionTests(argc > 1 ? argv[1] : NULL);
        compactMenuTests();
        panelTests(argc > 1 ? argv[1] : NULL);
        crossDisplayTests();
    }
    return 0;
}

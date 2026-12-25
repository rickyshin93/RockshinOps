#import <Cocoa/Cocoa.h>
#import <ApplicationServices/ApplicationServices.h>
#import <objc/message.h>
#import <dlfcn.h>
#import "events_darwin.h"

extern void rockshin_menubar_action(char *action);
extern void rockshin_menubar_image(unsigned int wid, int pid, const char *image);

#ifndef MB_FORCE_OS_MAJOR
static NSInteger MBOSMajorVersion(void) {
    static NSInteger major = 0;
    static dispatch_once_t once;
    dispatch_once(&once, ^{
        major = NSProcessInfo.processInfo.operatingSystemVersion.majorVersion;
    });
    return major;
}
#else
static NSInteger MBOSMajorVersion(void) { return MB_FORCE_OS_MAJOR; }
#endif
static BOOL MBUsesMenuBarAgent(void) { return MBOSMajorVersion() >= 27; }
static BOOL MBIsMacOS26(void) { return MBOSMajorVersion() == 26; }

#ifndef MB_CUSTOM_OWN_ITEMS
// MyGo owns these status items. AppKit's status windows retain their item,
// allowing this manager to change visibility without replacing the tray.
@interface NSWindow (MBStatusItem)
- (NSStatusItem *)statusItem;
@end
static NSArray<NSStatusItem *> *MBOwnItems(void) {
    NSMutableArray *items=[NSMutableArray new];
    for(NSWindow *window in NSApp.windows) {
        if(![window respondsToSelector:@selector(statusItem)])continue;
        NSStatusItem *item=[window statusItem];
        if(![item isKindOfClass:NSStatusItem.class])continue;
        if(![item.autosaveName isEqualToString:@"rockshinops.storage"] &&
           ![item.autosaveName isEqualToString:@"rockshinops.charge"])continue;
        if(![items containsObject:item])[items addObject:item];
    }
    return items;
}
#endif

static uint32_t MBHashID(NSString *key) {
    const char *s = key.UTF8String ?: "";
    uint32_t h = 2166136261u;
    for (const unsigned char *p = (const unsigned char *)s; *p; p++) {
        h ^= (uint32_t)*p;
        h *= 16777619u;
    }
    return h ? h : 1u;
}
static id MBAXCopyAttribute(AXUIElementRef el, CFStringRef attr) {
    if (!el) return nil;
    CFTypeRef val = NULL;
    if (AXUIElementCopyAttributeValue(el, attr, &val) != kAXErrorSuccess || !val) return nil;
    return CFBridgingRelease(val);
}
static NSString *MBAXString(AXUIElementRef el, CFStringRef attr) {
    id val = MBAXCopyAttribute(el, attr);
    return [val isKindOfClass:NSString.class] ? (NSString *)val : nil;
}
static CGRect MBAXFrame(AXUIElementRef el) {
    id posVal = MBAXCopyAttribute(el, kAXPositionAttribute);
    id sizeVal = MBAXCopyAttribute(el, kAXSizeAttribute);
    if (!posVal || !sizeVal) return CGRectNull;
    CGPoint pt = CGPointZero;
    CGSize sz = CGSizeZero;
    if (!AXValueGetValue((__bridge AXValueRef)posVal, kAXValueTypeCGPoint, &pt)) return CGRectNull;
    if (!AXValueGetValue((__bridge AXValueRef)sizeVal, kAXValueTypeCGSize, &sz)) return CGRectNull;
    return CGRectMake(pt.x, pt.y, sz.width, sz.height);
}
static CGRect MBAgentRect(NSDictionary *slot) {
    return CGRectMake([slot[@"x"] doubleValue], [slot[@"y"] doubleValue],
                      [slot[@"width"] doubleValue], [slot[@"height"] doubleValue]);
}
// AX buttons can extend a point past either edge of their MenuBarAgent slot.
static CGRect MBAgentSlotBounds(NSDictionary *slot) {
    return slot[@"bounds"] ? [slot[@"bounds"] rectValue] : MBAgentRect(slot);
}
static CGRect MBAgentBarAtPoint(CGPoint point) {
    CGDirectDisplayID display;
    uint32_t count=0;
    if(CGGetDisplaysWithPoint(point,1,&display,&count)!=kCGErrorSuccess || !count)return CGRectNull;
    CGRect bar=CGDisplayBounds(display);
    bar.size.height=64;
    return bar;
}
static NSDictionary *MBOwnSlot(NSStatusItem *item, NSArray *slots) {
    if(!item.visible)return nil;
    // AX can lag behind the button's identifier on its first appearance.
    NSRect frame=item.button.window.frame;
    NSDictionary *match=nil;
    for(NSDictionary *slot in slots) {
        if([slot[@"pid"] intValue]!=getpid())continue;
        NSString *identifier=slot[@"identifier"];
        if([identifier isEqual:item.autosaveName])return slot;
        if(identifier.length || NSIsEmptyRect(frame))continue;
        CGRect rect=MBAgentRect(slot);
        if(fabs(CGRectGetMidX(rect)-NSMidX(frame))<1 && fabs(rect.size.width-frame.size.width)<1)match=slot;
    }
    return match;
}
static BOOL MBSystemHost(NSString *bundle) {
    return [bundle isEqual:@"com.apple.MenuBarAgent"] || [bundle isEqual:@"com.apple.controlcenter"]
        || [bundle isEqual:@"com.apple.systemuiserver"] || [bundle isEqual:@"com.apple.campo"];
}
static NSInteger MBSystemItemID(NSString *bundle, NSString *identifier) {
    if ([bundle isEqualToString:@"com.apple.TextInputMenuAgent"]) return 4;
    if (!MBSystemHost(bundle) || !identifier.length) return -1;
    NSString *low = identifier.lowercaseString;
    if ([low isEqualToString:@"bentobox"] || [low hasPrefix:@"bentobox-"] || [low isEqualToString:@"primarybentobox"] || [low hasSuffix:@".primarybentobox"] || [low hasSuffix:@".bentobox"] || [low hasSuffix:@".controlcenter"]) return 8;
    if ([low isEqualToString:@"battery"] || [low hasSuffix:@".battery"]) return 0;
    if ([low isEqualToString:@"bluetooth"] || [low hasSuffix:@".bluetooth"]) return 1;
    if ([low isEqualToString:@"clock"] || [low hasSuffix:@".clock"]) return 2;
    if ([low isEqualToString:@"display"] || [low isEqualToString:@"displays"] || [low hasSuffix:@".display"] || [low hasSuffix:@".displays"]) return 3;
    if ([low isEqualToString:@"textinput"] || [low isEqualToString:@"keyboard"] || [low hasSuffix:@".textinput"] || [low hasSuffix:@".keyboard"]) return 4;
    if ([low isEqualToString:@"sound"] || [low isEqualToString:@"volume"] || [low hasSuffix:@".sound"] || [low hasSuffix:@".volume"]) return 5;
    if ([low isEqualToString:@"wifi"] || [low hasSuffix:@".wifi"]) return 6;
    if ([low isEqualToString:@"screenmirroring"] || [low isEqualToString:@"screen-mirroring"] || [low hasSuffix:@".screen-mirroring"] || [low hasSuffix:@".screenmirroring"]) return 7;
    return -1;
}
static BOOL MBIsOverflowIndicatorSlot(NSString *bundle, NSString *ident, NSString *title, NSString *desc) {
    NSString *lowID = ident.lowercaseString;
    if ([lowID containsString:@"overflow-indicator"] || [lowID containsString:@"overflowindicator"]) return YES;
    if (![bundle isEqualToString:@"com.apple.MenuBarAgent"] && ![bundle isEqualToString:@"com.apple.controlcenter"]) return NO;
    if ([title isEqualToString:@"«"] || [title isEqualToString:@"»"]) return YES;
    NSString *lowDesc = desc.lowercaseString;
    if ([lowDesc containsString:@"hidden menu bar items"] || [lowDesc containsString:@"overflow"] || [desc containsString:@"隐藏的菜单栏项目"]) return YES;
    return NO;
}
static NSArray<NSDictionary *> *MBFilterAndTagAgentSlots(NSArray<NSDictionary *> *raw) {
    if (!raw.count) return raw;
    CGFloat overflowEdge = -CGFLOAT_MAX;
    NSMutableArray<NSDictionary *> *kept = [NSMutableArray arrayWithCapacity:raw.count];
    for (NSDictionary *slot in raw) {
        NSString *bundle = slot[@"bundle"] ?: @"";
        NSString *ident = slot[@"identifier"] ?: @"";
        NSString *title = slot[@"title"] ?: @"";
        NSString *desc = slot[@"desc"] ?: @"";
        if (MBIsOverflowIndicatorSlot(bundle, ident, title, desc)) {
            overflowEdge = MAX(overflowEdge, CGRectGetMaxX(MBAgentSlotBounds(slot)));
            continue;
        }
        [kept addObject:slot];
    }
    BOOL (^behindChevron)(NSDictionary *) = ^BOOL(NSDictionary *slot) {
        return CGRectGetMinX(MBAgentSlotBounds(slot)) < overflowEdge;
    };
    // Accessibility may expose two presentations of one status button.
    // The first visible button can start exactly where the overflow chevron ends.
    // Preserve overlapping overflow entries, which can represent separate items.
    NSMutableArray<NSDictionary *> *distinct=[NSMutableArray arrayWithCapacity:kept.count];
    for(NSDictionary *slot in kept) {
        CGRect f=MBAgentRect(slot);
        BOOL duplicate=NO;
        if(!behindChevron(slot) && [slot[@"pid"] intValue]>0 && [slot[@"bundle"] length] && f.size.width>0 && f.size.height>0) {
            for(NSDictionary *previous in distinct) {
                NSString *a=slot[@"identifier"] ?: @"", *b=previous[@"identifier"] ?: @"";
                if(![slot[@"pid"] isEqual:previous[@"pid"]] ||
                   ![slot[@"bundle"] isEqual:previous[@"bundle"]] ||
                   (a.length && b.length && ![a isEqualToString:b]))continue;
                CGRect p=MBAgentRect(previous);
                if(fabs(f.origin.x-p.origin.x)<1 && fabs(f.origin.y-p.origin.y)<1 &&
                   fabs(f.size.width-p.size.width)<1 && fabs(f.size.height-p.size.height)<1){duplicate=YES;break;}
            }
        }
        if(!duplicate)[distinct addObject:slot];
    }
    kept=distinct;
    NSMutableArray<NSDictionary *> *tagged = [NSMutableArray arrayWithCapacity:kept.count];
    for (NSUInteger i = 0; i < kept.count; i++) {
        NSDictionary *slot = kept[i];
        CGRect f = MBAgentRect(slot);
        BOOL overflowed = behindChevron(slot);
        if (!overflowed && f.size.width > 0) {
            for (NSUInteger j = 0; j < kept.count; j++) {
                if (i == j) continue;
                NSDictionary *other = kept[j];
                CGRect o = MBAgentRect(other);
                if (fabs(f.origin.y - o.origin.y) > 12.0 || o.size.width <= 0) continue;
                CGFloat overlap = MIN(CGRectGetMaxX(f), CGRectGetMaxX(o)) - MAX(CGRectGetMinX(f), CGRectGetMinX(o));
                if (overlap > MIN(f.size.width, o.size.width) * 0.4) { overflowed = YES; break; }
            }
        }
        if (overflowed) {
            NSMutableDictionary *m = slot.mutableCopy;
            m[@"overflowed"] = @YES;
            [tagged addObject:m];
        } else {
            [tagged addObject:slot];
        }
    }
    return tagged;
}
static NSString *MBSystemItemSymbol(NSInteger sysID) {
    switch (sysID) {
        case 0: return @"battery.100";
        case 1: return @"dot.radiowaves.left.and.right";
        case 2: return @"clock";
        case 3: return @"display";
        case 4: return @"keyboard";
        case 5: return @"speaker.wave.2";
        case 6: return @"wifi";
        case 7: return @"rectangle.on.rectangle";
        case 8: return @"switch.2";
        default: return @"app.dashed";
    }
}
static NSString *MBSystemItemNameKey(NSInteger sysID) {
    switch (sysID) {
        case 0: return @"电池";
        case 1: return @"蓝牙";
        case 2: return @"时钟";
        case 3: return @"显示器";
        case 4: return @"输入源";
        case 5: return @"声音";
        case 6: return @"Wi-Fi";
        case 7: return @"屏幕镜像";
        case 8: return @"控制中心";
        default: return @"系统";
    }
}
static CGRect MBAgentCaptureRect(CGRect slotRect, CGRect barBounds) {
    CGFloat x = slotRect.origin.x, w = slotRect.size.width;
    CGFloat y = slotRect.origin.y, h = slotRect.size.height;
    if (!CGRectIsNull(barBounds) && barBounds.size.width > 0 && barBounds.size.height >= 20.0 && barBounds.size.height <= 64.0) {
        y = barBounds.origin.y;
        h = barBounds.size.height;
        CGFloat minX = CGRectGetMinX(barBounds), maxX = CGRectGetMaxX(barBounds);
        if (x < minX) { w -= (minX - x); x = minX; }
        if (x + w > maxX) w = maxX - x;
    }
    if (w <= 0 || h <= 0) return CGRectZero;
    return CGRectMake(x, y, w, h);
}
static NSImage *MBApplicationIcon(NSRunningApplication *app) {
    // The workspace may composite a rounded tile and shadow behind transparent artwork.
    NSURL *url=app.bundleURL;
    NSBundle *bundle=url ? [NSBundle bundleWithURL:url] : nil;
    NSString *file=[bundle objectForInfoDictionaryKey:@"CFBundleIconFile"];
    if([file isKindOfClass:NSString.class] && file.length) {
        NSURL *resource=[bundle URLForResource:file withExtension:file.pathExtension.length ? nil : @"icns"];
        NSImage *original=resource ? [[NSImage alloc] initWithContentsOfURL:resource] : nil;
        if(original.isValid)return original;
    }
    return app.icon ?: (url.path.length ? [NSWorkspace.sharedWorkspace iconForFile:url.path] : nil);
}
static const CGFloat MBPanelIconSize = 24.0;
static const CGFloat MBOverflowIconSize = 20.0;

static NSImage *MBFallbackIconForEntry(NSRunningApplication *app, NSInteger sysID, NSString *name, BOOL dark) {
    NSImage *source = nil;
    BOOL isTemplate = NO;
    if (sysID >= 0) {
        source = [NSImage imageWithSystemSymbolName:MBSystemItemSymbol(sysID) accessibilityDescription:name];
        isTemplate = source != nil;
    }
    if (!source) source = MBApplicationIcon(app);
    if (!source) return nil;
    const CGFloat side = MBPanelIconSize;
    NSBitmapImageRep *rep = [[NSBitmapImageRep alloc]
        initWithBitmapDataPlanes:NULL pixelsWide:side*2 pixelsHigh:side*2 bitsPerSample:8 samplesPerPixel:4
        hasAlpha:YES isPlanar:NO colorSpaceName:NSDeviceRGBColorSpace bytesPerRow:0 bitsPerPixel:0];
    if (!rep) return nil;
    rep.size = NSMakeSize(side, side);
    [NSGraphicsContext saveGraphicsState];
    NSGraphicsContext *ctx = [NSGraphicsContext graphicsContextWithBitmapImageRep:rep];
    [NSGraphicsContext setCurrentContext:ctx];
    ctx.imageInterpolation = NSImageInterpolationHigh;
    NSImage *drawImg = source;
    if (isTemplate) {
        NSColor *ink = dark ? [NSColor colorWithWhite:1.0 alpha:0.92] : [NSColor colorWithWhite:0.08 alpha:0.90];
        NSImageSymbolConfiguration *cfg = [[NSImageSymbolConfiguration configurationWithPointSize:14.5 weight:NSFontWeightMedium]
            configurationByApplyingConfiguration:[NSImageSymbolConfiguration configurationWithHierarchicalColor:ink]];
        drawImg = [source imageWithSymbolConfiguration:cfg] ?: source;
    }
    NSSize s = drawImg.size;
    CGFloat scale = (s.width > 0 && s.height > 0) ? side / MAX(s.width, s.height) : 1.0;
    NSSize drawn = NSMakeSize(s.width * scale, s.height * scale);
    [drawImg drawInRect:NSMakeRect((side - drawn.width) / 2.0, (side - drawn.height) / 2.0, drawn.width, drawn.height)
               fromRect:NSZeroRect operation:NSCompositingOperationSourceOver fraction:1.0 respectFlipped:YES hints:nil];
    [NSGraphicsContext restoreGraphicsState];
    NSImage *out = [[NSImage alloc] initWithSize:rep.size];
    [out addRepresentation:rep];
    out.template = NO;
    return out;
}
// Remove the opaque frosted menu bar backdrop from macOS 27 layer-24 MenuBarAgent captures.
// Interpolates per-column top-to-bottom background RGB so translucent gradients strip cleanly,
// preserving anti-aliased glyph edges for monochrome icons and opaque white interiors for colorful icons.
static CGImageRef MBStripMenuBarBackground(CGImageRef src, BOOL fixedSystemItem) {
    if (!src) return NULL;
    size_t w = CGImageGetWidth(src), h = CGImageGetHeight(src);
    if (w < 4 || h < 4 || w > 4096 || h > 512) return CGImageRetain(src);
    CGColorSpaceRef cs = CGColorSpaceCreateDeviceRGB();
    uint8_t *buf = (uint8_t *)calloc(w * h, 4);
    if (!buf) { CGColorSpaceRelease(cs); return CGImageRetain(src); }
    CGContextRef ctx = CGBitmapContextCreate(buf, w, h, 8, w * 4, cs, (CGBitmapInfo)kCGImageAlphaPremultipliedLast | kCGBitmapByteOrder32Big);
    CGColorSpaceRelease(cs);
    if (!ctx) { free(buf); return CGImageRetain(src); }
    CGContextDrawImage(ctx, CGRectMake(0, 0, (CGFloat)w, (CGFloat)h), src);

    size_t transparentBorder = 0, totalBorder = 0;
    for (size_t x = 0; x < w; x++) {
        if (buf[(0 * w + x) * 4 + 3] < 16) transparentBorder++;
        if (buf[((h - 1) * w + x) * 4 + 3] < 16) transparentBorder++;
        totalBorder += 2;
    }
    for (size_t y = 1; y + 1 < h; y++) {
        if (buf[(y * w + 0) * 4 + 3] < 16) transparentBorder++;
        if (buf[(y * w + (w - 1)) * 4 + 3] < 16) transparentBorder++;
        totalBorder += 2;
    }
    if (transparentBorder * 10 >= totalBorder * 7) {
        CGContextRelease(ctx); free(buf); return CGImageRetain(src);
    }

    // Estimate per-column top & bottom border RGB so vertical translucent gradients interpolate accurately.
    double *topR = (double *)calloc(w, sizeof(double)), *topG = (double *)calloc(w, sizeof(double)), *topB = (double *)calloc(w, sizeof(double));
    double *botR = (double *)calloc(w, sizeof(double)), *botG = (double *)calloc(w, sizeof(double)), *botB = (double *)calloc(w, sizeof(double));
    double avgBgLum = 0;
    size_t t1 = MIN((size_t)1, h - 1), b0 = h >= 2 ? h - 2 : 0, b1 = h - 1;
    for (size_t x = 0; x < w; x++) {
        const uint8_t *pt0 = &buf[(0 * w + x) * 4], *pt1 = &buf[(t1 * w + x) * 4];
        const uint8_t *pb0 = &buf[(b0 * w + x) * 4], *pb1 = &buf[(b1 * w + x) * 4];
        topR[x] = 0.5 * (pt0[0] + pt1[0]); topG[x] = 0.5 * (pt0[1] + pt1[1]); topB[x] = 0.5 * (pt0[2] + pt1[2]);
        botR[x] = 0.5 * (pb0[0] + pb1[0]); botG[x] = 0.5 * (pb0[1] + pb1[1]); botB[x] = 0.5 * (pb0[2] + pb1[2]);
        double mr = 0.5 * (topR[x] + botR[x]), mg = 0.5 * (topG[x] + botG[x]), mb = 0.5 * (topB[x] + botB[x]);
        avgBgLum += (0.299 * mr + 0.587 * mg + 0.114 * mb) / 255.0;
    }
    avgBgLum /= (double)w;
    double invH = h > 1 ? 1.0 / (double)(h - 1) : 0.0;

    size_t colorfulCount = 0, highlightRows = 0, firstRow = h, lastRow = 0;
    double peakChroma = 0;
    uint8_t tint[3] = {0};
    for (size_t y = 0; y < h; y++) {
        double ty = (double)y * invH, wy = 1.0 - ty;
        for (size_t x = 0; x < w; x++) {
            const uint8_t *p = &buf[(y * w + x) * 4];
            double er = topR[x] * wy + botR[x] * ty, eg = topG[x] * wy + botG[x] * ty, eb = topB[x] * wy + botB[x] * ty;
            double dr = fabs((double)p[0] - er), dg = fabs((double)p[1] - eg), db = fabs((double)p[2] - eb);
            if (MAX(dr, MAX(dg, db)) <= 22.0) continue;
            double chroma = (double)(MAX(p[0], MAX(p[1], p[2])) - MIN(p[0], MIN(p[1], p[2])));
            double bgChroma = MAX(er, MAX(eg, eb)) - MIN(er, MIN(eg, eb));
            if (chroma - bgChroma > 36.0) {
                colorfulCount++;
                if (chroma > peakChroma) {
                    peakChroma = chroma;
                    memcpy(tint, p, sizeof(tint));
                }
            }
            // The system activity capsule extends beyond both edges of its glyph's AX frame.
            if (fixedSystemItem && w <= h && x == 0 && chroma < 10) {
                const uint8_t *right = p + (w - 1) * 4;
                if (abs(p[0]-right[0]) < 10 && abs(p[1]-right[1]) < 10 && abs(p[2]-right[2]) < 10) {
                    firstRow = MIN(firstRow,y);
                    lastRow = y;
                    highlightRows++;
                }
            }
        }
    }
    BOOL isColorful = colorfulCount >= MAX((size_t)6, (w * h) / 400);

    if (isColorful && highlightRows >= h / 4) {
        // On a neutral background, the single-color indicator's chroma scales
        // with its opacity, including antialiased edges and enclosed cutouts.
        memset(buf, 0, firstRow*w*4);
        memset(buf+(lastRow+1)*w*4, 0, (h-lastRow-1)*w*4);
        for (size_t i = firstRow*w; i < (lastRow+1)*w; i++) {
            uint8_t *p = buf + i*4;
            int chroma = MAX(p[0], MAX(p[1], p[2])) - MIN(p[0], MIN(p[1], p[2]));
            double a = chroma < 10 ? 0 : MIN(1.0, chroma / peakChroma);
            for (int k = 0; k < 3; k++) p[k] = (uint8_t)lrint(tint[k]*a);
            p[3] = (uint8_t)lrint(255*a);
        }
    } else if (!isColorful) {
        BOOL lightBar = avgBgLum > 0.5;
        for (size_t y = 0; y < h; y++) {
            double ty = (double)y * invH, wy = 1.0 - ty;
            for (size_t x = 0; x < w; x++) {
                uint8_t *p = &buf[(y * w + x) * 4];
                double r = p[0], g = p[1], b = p[2];
                double er = topR[x] * wy + botR[x] * ty, eg = topG[x] * wy + botG[x] * ty, eb = topB[x] * wy + botB[x] * ty;
                double bLum = (0.299 * er + 0.587 * eg + 0.114 * eb) / 255.0;
                double cLum = (0.299 * r + 0.587 * g + 0.114 * b) / 255.0;
                double a = 0;
                if (lightBar) {
                    double dDark = bLum - cLum, dBright = cLum - bLum;
                    if (dDark >= dBright) a = (dDark - 0.035) / MAX(bLum - 0.035, 0.25);
                    else a = (dBright - 0.055) / MAX(1.0 - bLum - 0.055, 0.15);
                } else {
                    double dLight = cLum - bLum, dDark = bLum - cLum;
                    if (dLight >= dDark) a = (dLight - 0.035) / MAX(1.0 - bLum - 0.035, 0.25);
                    else a = (dDark - 0.055) / MAX(bLum - 0.055, 0.15);
                }
                if (a <= 0.004) { p[0] = p[1] = p[2] = p[3] = 0; continue; }
                if (a > 1.0) a = 1.0;
                double invA = 1.0 / a;
                double fgR = MIN(255.0, MAX(0.0, (r - (1.0 - a) * er) * invA));
                double fgG = MIN(255.0, MAX(0.0, (g - (1.0 - a) * eg) * invA));
                double fgB = MIN(255.0, MAX(0.0, (b - (1.0 - a) * eb) * invA));
                p[0] = (uint8_t)lrint(fgR * a);
                p[1] = (uint8_t)lrint(fgG * a);
                p[2] = (uint8_t)lrint(fgB * a);
                p[3] = (uint8_t)lrint(a * 255.0);
            }
        }
    } else {
        uint8_t *bgMask = (uint8_t *)calloc(w * h, 1);
        size_t *queue = (size_t *)malloc(w * h * sizeof(size_t));
        size_t qHead = 0, qTail = 0;
        const double bgThresh = 26.0;
        if (bgMask && queue) {
            for (size_t x = 0; x < w; x++) {
                size_t topIdx = x, botIdx = (h - 1) * w + x;
                const uint8_t *pt = &buf[topIdx * 4], *pb = &buf[botIdx * 4];
                if (!bgMask[topIdx] && MAX(fabs(pt[0]-topR[x]), MAX(fabs(pt[1]-topG[x]), fabs(pt[2]-topB[x]))) <= bgThresh) { bgMask[topIdx] = 1; queue[qTail++] = topIdx; }
                if (!bgMask[botIdx] && MAX(fabs(pb[0]-botR[x]), MAX(fabs(pb[1]-botG[x]), fabs(pb[2]-botB[x]))) <= bgThresh) { bgMask[botIdx] = 1; queue[qTail++] = botIdx; }
            }
            for (size_t y = 1; y + 1 < h; y++) {
                double ty = (double)y * invH, wy = 1.0 - ty;
                size_t lIdx = y * w, rIdx = y * w + (w - 1);
                const uint8_t *pl = &buf[lIdx * 4], *pr = &buf[rIdx * 4];
                double lr = topR[0]*wy+botR[0]*ty, lg = topG[0]*wy+botG[0]*ty, lb = topB[0]*wy+botB[0]*ty;
                double rr = topR[w-1]*wy+botR[w-1]*ty, rg = topG[w-1]*wy+botG[w-1]*ty, rb = topB[w-1]*wy+botB[w-1]*ty;
                if (!bgMask[lIdx] && MAX(fabs(pl[0]-lr), MAX(fabs(pl[1]-lg), fabs(pl[2]-lb))) <= bgThresh) { bgMask[lIdx] = 1; queue[qTail++] = lIdx; }
                if (!bgMask[rIdx] && MAX(fabs(pr[0]-rr), MAX(fabs(pr[1]-rg), fabs(pr[2]-rb))) <= bgThresh) { bgMask[rIdx] = 1; queue[qTail++] = rIdx; }
            }
            while (qHead < qTail) {
                size_t idx = queue[qHead++];
                size_t cx = idx % w, cy = idx / w;
                size_t nbrs[4]; int nCount = 0;
                if (cx > 0) nbrs[nCount++] = idx - 1;
                if (cx + 1 < w) nbrs[nCount++] = idx + 1;
                if (cy > 0) nbrs[nCount++] = idx - w;
                if (cy + 1 < h) nbrs[nCount++] = idx + w;
                for (int k = 0; k < nCount; k++) {
                    size_t ni = nbrs[k];
                    if (bgMask[ni]) continue;
                    size_t nx = ni % w, ny = ni / w;
                    double ty = (double)ny * invH, wy = 1.0 - ty;
                    double er = topR[nx]*wy+botR[nx]*ty, eg = topG[nx]*wy+botG[nx]*ty, eb = topB[nx]*wy+botB[nx]*ty;
                    const uint8_t *pn = &buf[ni * 4];
                    if (MAX(fabs(pn[0]-er), MAX(fabs(pn[1]-eg), fabs(pn[2]-eb))) <= bgThresh) {
                        bgMask[ni] = 1; queue[qTail++] = ni;
                    }
                }
            }
            for (size_t y = 0; y < h; y++) {
                double ty = (double)y * invH, wy = 1.0 - ty;
                for (size_t x = 0; x < w; x++) {
                    size_t idx = y * w + x;
                    uint8_t *p = &buf[idx * 4];
                    if (bgMask[idx]) { p[0] = p[1] = p[2] = p[3] = 0; continue; }
                    BOOL nearBg = NO;
                    for (int dy = -2; dy <= 2 && !nearBg; dy++) {
                        int ny = (int)y + dy;
                        if (ny < 0 || ny >= (int)h) continue;
                        for (int dx = -2; dx <= 2; dx++) {
                            int nx = (int)x + dx;
                            if (nx < 0 || nx >= (int)w || abs(dx) + abs(dy) > 2) continue;
                            if (bgMask[(size_t)ny * w + (size_t)nx]) { nearBg = YES; break; }
                        }
                    }
                    if (!nearBg) continue;
                    double er = topR[x]*wy+botR[x]*ty, eg = topG[x]*wy+botG[x]*ty, eb = topB[x]*wy+botB[x]*ty;
                    double d = MAX(fabs(p[0]-er), MAX(fabs(p[1]-eg), fabs(p[2]-eb))) / 255.0;
                    double a = (d - 0.04) / 0.22;
                    if (a >= 1.0) continue;
                    if (a <= 0.004) { p[0] = p[1] = p[2] = p[3] = 0; continue; }
                    double invA = 1.0 / a;
                    double fgR = MIN(255.0, MAX(0.0, (p[0] - (1.0 - a) * er) * invA));
                    double fgG = MIN(255.0, MAX(0.0, (p[1] - (1.0 - a) * eg) * invA));
                    double fgB = MIN(255.0, MAX(0.0, (p[2] - (1.0 - a) * eb) * invA));
                    p[0] = (uint8_t)lrint(fgR * a);
                    p[1] = (uint8_t)lrint(fgG * a);
                    p[2] = (uint8_t)lrint(fgB * a);
                    p[3] = (uint8_t)lrint(a * 255.0);
                }
            }
        }
        free(bgMask);
        free(queue);
    }

    CGImageRef out = CGBitmapContextCreateImage(ctx);
    CGContextRelease(ctx);
    free(buf); free(topR); free(topG); free(topB); free(botR); free(botG); free(botB);
    return out ?: CGImageRetain(src);
}
#ifndef MB_CUSTOM_AX_EXTRAS
// On macOS 26 (Tahoe), WindowServer reports Control Center as the owner of third-party status windows.
// Match AXExtrasMenuBar frames across running apps to recover real owner names.
static NSArray<NSDictionary *> *MBAXExtrasList(void) {
    if (!AXIsProcessTrusted()) return @[];
    NSArray<NSRunningApplication *> *apps = NSWorkspace.sharedWorkspace.runningApplications;
    NSMutableArray<NSDictionary *> *found = [NSMutableArray new];
    NSLock *lock = [NSLock new];
    dispatch_apply(apps.count, dispatch_get_global_queue(QOS_CLASS_USER_INITIATED, 0), ^(size_t idx) {
        @autoreleasepool {
            NSRunningApplication *app = apps[idx];
            NSString *bundle = app.bundleIdentifier ?: @"";
            if ([bundle isEqualToString:@"com.apple.controlcenter"] || [bundle isEqualToString:@"com.apple.systemuiserver"]) return;
            pid_t pid = app.processIdentifier;
            if (pid <= 0) return;
            AXUIElementRef appEl = AXUIElementCreateApplication(pid);
            if (!appEl) return;
            AXUIElementSetMessagingTimeout(appEl, 0.1);
            id bar = MBAXCopyAttribute(appEl, CFSTR("AXExtrasMenuBar"));
            CFRelease(appEl);
            if (!bar) return;
            NSArray *children = MBAXCopyAttribute((__bridge AXUIElementRef)bar, kAXChildrenAttribute);
            if (![children isKindOfClass:NSArray.class] || !children.count) return;
            NSString *owner = app.localizedName ?: bundle;
            NSMutableArray *local = [NSMutableArray new];
            for (id childObj in children) {
                AXUIElementRef child = (__bridge AXUIElementRef)childObj;
                CGRect frame = MBAXFrame(child);
                if (CGRectIsNull(frame) || frame.size.width <= 0) continue;
                NSString *title = MBAXString(child, kAXTitleAttribute) ?: MBAXString(child, kAXDescriptionAttribute) ?: @"";
                [local addObject:@{@"x": @(frame.origin.x), @"y": @(frame.origin.y), @"pid": @(pid), @"owner": owner, @"title": title}];
            }
            if (local.count) {
                [lock lock];
                [found addObjectsFromArray:local];
                [lock unlock];
            }
        }
    });
    return found;
}
#endif
#ifndef MB_CUSTOM_AGENT_SLOTS
static id MBUnwrapAgentSlot(id slotObj, pid_t agentPID, int depth) {
    if (!slotObj || depth > 3) return slotObj;
    AXUIElementRef slot = (__bridge AXUIElementRef)slotObj;
    NSArray *children = MBAXCopyAttribute(slot, kAXChildrenAttribute);
    if (![children isKindOfClass:NSArray.class] || !children.count) return slotObj;
    for (id childObj in children) {
        pid_t childPID = 0;
        AXUIElementGetPid((__bridge AXUIElementRef)childObj, &childPID);
        if (childPID > 0 && childPID != agentPID) return childObj;
    }
    for (id childObj in children) {
        AXUIElementRef child = (__bridge AXUIElementRef)childObj;
        AXUIElementSetMessagingTimeout(child, 0.05);
        NSString *role = MBAXString(child, kAXRoleAttribute);
        NSString *ident = MBAXString(child, kAXIdentifierAttribute);
        if ([role isEqualToString:@"AXMenuBarItem"] || [role isEqualToString:@"AXButton"] || ident.length) return childObj;
        id nested = MBUnwrapAgentSlot(childObj, agentPID, depth + 1);
        if (nested && nested != childObj) return nested;
    }
    return children.firstObject;
}
// Some status items expose the owner application as the child of the
// MenuBarAgent slot. Resolve the actionable button from that application's bar.
static id MBApplicationStatusItem(AXUIElementRef app, pid_t pid, CGRect slot) {
    id bar=MBAXCopyAttribute(app,kAXExtrasMenuBarAttribute);
    NSArray *items=MBAXCopyAttribute((__bridge AXUIElementRef)bar,kAXChildrenAttribute);
    CGPoint center=CGPointMake(CGRectGetMidX(slot),CGRectGetMidY(slot));
    for(id item in items){
        AXUIElementRef child=(__bridge AXUIElementRef)item;
        pid_t owner=0;
        AXUIElementGetPid(child,&owner);
        if(owner!=pid)continue;
        AXUIElementSetMessagingTimeout(child,0.05);
        NSString *role=MBAXString(child,kAXRoleAttribute);
        if(![role isEqual:@"AXMenuBarItem"] && ![role isEqual:@"AXButton"])continue;
        if(items.count==1 || CGRectContainsPoint(MBAXFrame(child),center))return item;
    }
    return nil;
}
static NSArray<NSDictionary *> *MBParseAgentSlots(NSArray *children, pid_t agentPID, NSString *controlCenterOwner) {
    if(![children isKindOfClass:NSArray.class])return nil;
    NSMutableArray *parsed=[NSMutableArray new];
    for(id slotObj in children) {
        AXUIElementRef slot = (__bridge AXUIElementRef)slotObj;
        AXUIElementSetMessagingTimeout(slot, 0.05);
        CGRect slotFrame = MBAXFrame(slot);
        if (CGRectIsNull(slotFrame) || slotFrame.size.width <= 0 || slotFrame.size.height <= 0 || slotFrame.size.height > 64) continue;
        // Keep offscreen slots along the primary bar. Other displays may be above or below it.
        CGPoint center=CGPointMake(CGRectGetMidX(slotFrame),CGRectGetMidY(slotFrame));
        if (fabs(center.y)>64 && !CGRectContainsPoint(MBAgentBarAtPoint(center),center)) continue;
        id leafObj = MBUnwrapAgentSlot(slotObj, agentPID, 0);
        AXUIElementRef leaf = (__bridge AXUIElementRef)leafObj;
        pid_t leafPID = 0;
        AXUIElementGetPid(leaf, &leafPID);
        if (leafPID <= 0) leafPID = agentPID;
        AXUIElementSetMessagingTimeout(leaf, 0.05);
        NSString *role = MBAXString(leaf, kAXRoleAttribute) ?: @"";
        BOOL appSlot=[role isEqual:@"AXApplication"];
        if(appSlot){
            if(leafPID==agentPID)continue;
            leafObj=MBApplicationStatusItem(leaf,leafPID,slotFrame);
            if(!leafObj)continue;
            leaf=(__bridge AXUIElementRef)leafObj;
        }
        NSString *ident = MBAXString(leaf, kAXIdentifierAttribute) ?: @"";
        NSString *desc = MBAXString(leaf, kAXDescriptionAttribute) ?: @"";
        NSString *title = MBAXString(leaf, kAXTitleAttribute) ?: @"";
        CGRect frame = MBAXFrame(leaf);
        // A stale wide button may still cover the slot center while extending
        // into the next item. Allow a point for AX rounding at the edges.
        if(!CGRectContainsPoint(frame,center) ||
           !CGRectContainsRect(CGRectInset(slotFrame,-1,-1),frame))
            frame=slotFrame;
        BOOL hosted=leafPID==agentPID;
        if(hosted && !ident.length && !desc.length && !title.length && ![role isEqual:@"AXMenuBarItem"] && ![role isEqual:@"AXButton"])continue;
        NSRunningApplication *app=hosted ? nil : [NSRunningApplication runningApplicationWithProcessIdentifier:leafPID];
        NSString *bundle=hosted ? @"com.apple.MenuBarAgent" : (app.bundleIdentifier ?: @"");
        [parsed addObject:@{
            @"pid":@(leafPID), @"bundle":bundle, @"owner":hosted ? controlCenterOwner : (app.localizedName ?: bundle),
            @"identifier":ident, @"title":title, @"desc":desc, @"element":leafObj,
            @"x":@(frame.origin.x), @"y":@(frame.origin.y), @"width":@(frame.size.width), @"height":@(frame.size.height),
            @"bounds":[NSValue valueWithRect:slotFrame]
        }];
    }
    return parsed;
}
static NSArray<NSDictionary *> *MBScanAgentSlots(void) {
    if (!AXIsProcessTrusted()) return nil;
    NSRunningApplication *agent = [NSRunningApplication runningApplicationsWithBundleIdentifier:@"com.apple.MenuBarAgent"].firstObject;
    if (!agent) return nil;
    pid_t agentPID = agent.processIdentifier;
    AXUIElementRef agentEl = AXUIElementCreateApplication(agentPID);
    if (!agentEl) return nil;
    AXUIElementSetMessagingTimeout(agentEl, 0.25);
    NSRunningApplication *ccApp = [NSRunningApplication runningApplicationsWithBundleIdentifier:@"com.apple.controlcenter"].firstObject;
    NSString *controlCenterOwner = ccApp.localizedName ?: @"Control Center";
    NSArray *windows = MBAXCopyAttribute(agentEl, kAXWindowsAttribute);
    NSArray<NSDictionary *> *bestSlots = nil;
    if ([windows isKindOfClass:NSArray.class]) {
        for (id winObj in windows) {
            AXUIElementRef win = (__bridge AXUIElementRef)winObj;
            AXUIElementSetMessagingTimeout(win, 0.15);
            NSArray *slots=MBParseAgentSlots(MBAXCopyAttribute(win,kAXChildrenAttribute),agentPID,controlCenterOwner);
            if(!bestSlots || slots.count>bestSlots.count)bestSlots=slots;
        }
    }
    if(!bestSlots.count){
        id bar=MBAXCopyAttribute(agentEl,kAXExtrasMenuBarAttribute);
        if(bar)bestSlots=MBParseAgentSlots(MBAXCopyAttribute((__bridge AXUIElementRef)bar,kAXChildrenAttribute),agentPID,controlCenterOwner) ?: bestSlots;
    }
    CFRelease(agentEl);
    return bestSlots;
}
#endif
// Include the slot's padding and the overflow button, which are clickable too.
static BOOL MBAgentPointIsBlank(CGPoint point, NSArray *slots) {
    if(!slots.count)return NO;
    for(NSDictionary *slot in slots){
        if(CGRectContainsPoint(MBAgentRect(slot),point) ||
           (slot[@"bounds"] && CGRectContainsPoint([slot[@"bounds"] rectValue],point)))return NO;
    }
    return YES;
}
#ifndef MB_CUSTOM_ASSESSMENT
static void MBActivateAssessment(NSArray<NSNumber *> *allowedSystemItems, NSArray<NSString *> *allowedBundles, void (^completion)(id assertion, NSError *error)) {
    static BOOL loaded = NO;
    static Class cfgClass = Nil;
    static Class assertClass = Nil;
    static SEL initSel = NULL;
    static SEL activateSel = NULL;
    static SEL invalidateSel = NULL;
    static dispatch_once_t once;
    dispatch_once(&once, ^{
        void *handle = dlopen("/System/Library/PrivateFrameworks/MenuBarClientCore.framework/MenuBarClientCore", RTLD_LAZY);
        if (!handle) return;
        cfgClass = NSClassFromString(@"MBAssessmentModeConfiguration");
        assertClass = NSClassFromString(@"MBAssessmentModeAssertion");
        initSel = NSSelectorFromString(@"initWithAllowedSystemItems:allowedBundleIdentifiers:");
        activateSel = NSSelectorFromString(@"activateWithConfiguration:completionHandler:");
        invalidateSel = NSSelectorFromString(@"invalidate");
        loaded = cfgClass && assertClass
            && [cfgClass instancesRespondToSelector:initSel]
            && [assertClass instancesRespondToSelector:activateSel]
            && [assertClass instancesRespondToSelector:invalidateSel];
    });
    if (!loaded) {
        completion(nil, [NSError errorWithDomain:@"RockshinOps.MenuBar" code:1 userInfo:@{NSLocalizedDescriptionKey: @"MenuBarClientCore unavailable"}]);
        return;
    }
    id (*initFn)(id, SEL, NSArray *, NSArray *) = (id (*)(id, SEL, NSArray *, NSArray *))objc_msgSend;
    id cfg = initFn([cfgClass alloc], initSel, allowedSystemItems, allowedBundles);
    id assertion = [assertClass new];
    void (*activateFn)(id, SEL, id, void (^)(NSError *)) = (void (*)(id, SEL, id, void (^)(NSError *)))objc_msgSend;
    activateFn(assertion, activateSel, cfg, ^(NSError *error) {
        if (error) {
            void (*invFn)(id, SEL) = (void (*)(id, SEL))objc_msgSend;
            invFn(assertion, invalidateSel);
            completion(nil, error);
        } else {
            completion(assertion, nil);
        }
    });
}
static void MBInvalidateAssessment(id assertion) {
    if (!assertion) return;
    SEL invalidateSel = NSSelectorFromString(@"invalidate");
    if ([assertion respondsToSelector:invalidateSel]) {
        void (*invFn)(id, SEL) = (void (*)(id, SEL))objc_msgSend;
        invFn(assertion, invalidateSel);
    }
}
#endif

static id MBMain(id (^work)(void)) {
    if (NSThread.isMainThread) return work();
    __block id value;
    dispatch_sync(dispatch_get_main_queue(), ^{ value = work(); });
    return value;
}
// A capture includes the full menu bar height. Trim it once for the panel and layout editor.
static NSBitmapImageRep *MBTrimCapture(NSBitmapImageRep *rep) {
    CGImageRef image=rep.CGImage;
    if(!image)return rep;
    size_t width=CGImageGetWidth(image), height=CGImageGetHeight(image);
    CGContextRef ctx=CGBitmapContextCreate(NULL,width,height,8,0,NULL,(CGBitmapInfo)kCGImageAlphaOnly);
    if(!ctx)return rep;
    CGContextDrawImage(ctx,CGRectMake(0,0,width,height),image);
    const uint8_t *alpha=CGBitmapContextGetData(ctx);
    size_t stride=CGBitmapContextGetBytesPerRow(ctx);
    size_t left=width,top=height,right=0,bottom=0;
    for(size_t y=0;y<height;y++)for(size_t x=0;x<width;x++) {
        if(!alpha[y*stride+x])continue;
        left=MIN(left,x);right=MAX(right,x+1);
        top=MIN(top,y);bottom=MAX(bottom,y+1);
    }
    CGContextRelease(ctx);
    if(right<=left || bottom<=top)return rep;
    // Fit wide glyphs such as Wi-Fi in the same square as app icons.
    // Longer status text keeps its natural aspect ratio.
    size_t span=right-left;
    if(span<=height && span>bottom-top) {
        size_t margin=(span-(bottom-top))/2;
        size_t start=top>margin ? top-margin : 0;
        top=MIN(start,height-span);
        bottom=top+span;
    }
    if(!left && !top && right==width && bottom==height)return rep;
    CGImageRef cropped=CGImageCreateWithImageInRect(image,CGRectMake(left,top,right-left,bottom-top));
    if(!cropped)return rep;
    NSBitmapImageRep *result=[[NSBitmapImageRep alloc] initWithCGImage:cropped];
    CGImageRelease(cropped);
    return result ?: rep;
}
static NSImage *MBCapturedIcon(CGImageRef image) {
    if(!image)return nil;
    NSBitmapImageRep *rep=MBTrimCapture([[NSBitmapImageRep alloc] initWithCGImage:image]);
    if(!rep)return nil;
    rep.size=NSMakeSize(MBPanelIconSize*rep.pixelsWide/rep.pixelsHigh,MBPanelIconSize);
    NSImage *icon=[[NSImage alloc] initWithSize:rep.size];
    [icon addRepresentation:rep];
    return icon;
}
static NSString *MBPNG(NSImage *image) {
    if (!image) return @"";
    NSBitmapImageRep *rep = nil;
    for (NSImageRep *r in image.representations) {
        if ([r isKindOfClass:NSBitmapImageRep.class]) { rep = (NSBitmapImageRep *)r; break; }
    }
    if (!rep) rep = [NSBitmapImageRep imageRepWithData:image.TIFFRepresentation];
    NSData *data = [rep representationUsingType:NSBitmapImageFileTypePNG properties:@{}];
    return data ? [@"data:image/png;base64," stringByAppendingString:[data base64EncodedStringWithOptions:0]] : @"";
}
static CGRect MBRect(NSDictionary *window) {
    CGRect r = CGRectZero;
    CGRectMakeWithDictionaryRepresentation((__bridge CFDictionaryRef)window[(__bridge NSString *)kCGWindowBounds], &r);
    return r;
}
static NSArray *MBWindows(void) {
    return CFBridgingRelease(CGWindowListCopyWindowInfo(kCGWindowListOptionAll, kCGNullWindowID)) ?: @[];
}
static NSArray *MBOnscreenWindows(void) {
    return CFBridgingRelease(CGWindowListCopyWindowInfo(kCGWindowListOptionOnScreenOnly,kCGNullWindowID)) ?: @[];
}
static BOOL MBIceRunning(void) {
    return [NSRunningApplication runningApplicationsWithBundleIdentifier:@"com.jordanbaird.Ice"].count > 0;
}
static NSNumber *MBJSONBool(BOOL value) { return value ? @YES : @NO; }
static BOOL MBItemMovable(NSString *bundle, NSString *rawName) {
    if([bundle isEqualToString:@"com.apple.controlcenter"]) {
        if([rawName isEqualToString:@"Clock"] || [rawName isEqualToString:@"BentoBox"]
            || [rawName hasPrefix:@"BentoBox-"] || [rawName isEqualToString:@"Control Center"]) return NO;
    }
    if([bundle isEqualToString:@"com.apple.systemuiserver"] && [rawName isEqualToString:@"Siri"]) return NO;
    return YES;
}
static NSString *MBText(NSDictionary *strings, NSString *key) { return strings[key] ?: key; }
static NSString *MBMoveRestriction(NSDictionary *item, NSString *section, NSDictionary *strings) {
    if(!item)return MBText(strings,@"此图标已不在当前菜单栏中，请重新选择。");
    if(![item[@"movable"] boolValue])return MBText(strings,@"此系统图标位置固定，无法移动。");
    if([item[@"toggle"] boolValue] && ![section isEqual:@"visible"])
        return MBText(strings,@"展开按钮只能在可见区内移动。");
    return nil;
}
static NSUInteger MBTrailingFixedIndex(NSArray *items) {
    NSUInteger index=items.count;
    while(index>0 && ![items[index-1][@"movable"] boolValue])index--;
    return index;
}
static NSDictionary *MBMove(NSDictionary *payload);
static BOOL MBAgentHitMatches(CGPoint point, pid_t pid, CGRect frame);
static void MBRestoreCursor(CGPoint previous, CGPoint target) {
    CGEventRef cursor=CGEventCreate(NULL);
    if(!cursor)return;
    CGPoint now=CGEventGetLocation(cursor);
    if(hypot(now.x-target.x,now.y-target.y)<2)CGWarpMouseCursorPosition(previous);
    CFRelease(cursor);
}
static NSString *MBVerifyMove(NSArray *items, NSDictionary *payload, BOOL append, NSDictionary *strings);
static CGRect MBWindowFrame(CGWindowID wid, pid_t owner);
static BOOL MBWaitForFrameChange(CGWindowID wid, CGRect initial);
static NSImage *MBControlImage(void) {
    static NSImage *image;
    static dispatch_once_t once;
    dispatch_once(&once, ^{
        image=[NSImage imageWithSize:NSMakeSize(20,18) flipped:NO drawingHandler:^BOOL(NSRect rect){
            [NSColor.blackColor setFill];[NSColor.blackColor setStroke];
            NSBezierPath *path=[NSBezierPath bezierPath];
            path.lineWidth=1;path.lineJoinStyle=NSLineJoinStyleRound;
            [path moveToPoint:NSMakePoint(2.5,9)];[path lineToPoint:NSMakePoint(9.5,3)];
            [path lineToPoint:NSMakePoint(9.5,6)];[path lineToPoint:NSMakePoint(17.5,6)];
            [path lineToPoint:NSMakePoint(17.5,12)];[path lineToPoint:NSMakePoint(9.5,12)];
            [path lineToPoint:NSMakePoint(9.5,15)];[path closePath];[path fill];[path stroke];
            return YES;
        }];
        image.template=YES;
    });
    return image;
}
static NSString *MBControlPNG(void) {
    static NSString *png;
    static dispatch_once_t once;
    dispatch_once(&once, ^{
        NSImage *arrow=MBControlImage();
        NSSize pixels=NSMakeSize(arrow.size.width*2,arrow.size.height*2);
        png=MBPNG([NSImage imageWithSize:pixels flipped:NO drawingHandler:^BOOL(NSRect rect){
            [arrow drawInRect:rect];
            return YES;
        }]);
    });
    return png;
}
static NSSet *MBVisibleWindowIDs(pid_t pid) {
    NSMutableSet *ids=[NSMutableSet new];
    for(NSDictionary *w in MBOnscreenWindows())if([w[(__bridge NSString *)kCGWindowOwnerPID] intValue]==pid) [ids addObject:w[(__bridge NSString *)kCGWindowNumber]];
    return ids;
}
static void MBSaveStatusItemPosition(NSStatusItem *item) {
    if(!item)return;
    NSString *key=[@"NSStatusItem Preferred Position " stringByAppendingString:item.autosaveName];
    id position=[NSUserDefaults.standardUserDefaults objectForKey:key];
    // AppKit can clear its own key after removal; keep the snapshot under our own key.
    if(position)[NSUserDefaults.standardUserDefaults setObject:position forKey:[@"RockshinOps.SavedPosition." stringByAppendingString:item.autosaveName]];
}
static NSStatusItem *MBCreateStatusItem(NSString *name, CGFloat length, NSNumber *initialPosition) {
    NSUserDefaults *defaults=NSUserDefaults.standardUserDefaults;
    NSString *key=[@"NSStatusItem Preferred Position " stringByAppendingString:name];
    NSString *savedKey=[@"RockshinOps.SavedPosition." stringByAppendingString:name];
    id saved=[defaults objectForKey:savedKey];
    if(saved)[defaults setObject:saved forKey:key];
    else if(initialPosition && ![defaults objectForKey:key])[defaults setObject:initialPosition forKey:key];
    NSStatusItem *item=[NSStatusBar.systemStatusBar statusItemWithLength:length];
    item.autosaveName=name;
    if(saved)[defaults removeObjectForKey:savedKey];
    return item;
}

@interface MBPanel : NSPanel
@property NSUInteger visibilityRevision;
@property BOOL dismissing;
@property(readonly) BOOL presented;
@property(copy) void (^onDismiss)(void);
- (void)present;
- (void)dismiss;
@end
@implementation MBPanel
- (BOOL)canBecomeKeyWindow { return YES; }
- (BOOL)presented { return self.visible && !self.dismissing; }
- (void)present {
    self.visibilityRevision++;
    self.dismissing=NO;
    if(!self.visible)self.alphaValue=0;
    [self makeKeyAndOrderFront:nil];
    [NSAnimationContext runAnimationGroup:^(NSAnimationContext *context){
        context.duration=NSWorkspace.sharedWorkspace.accessibilityDisplayShouldReduceMotion?0:0.12;
        self.animator.alphaValue=1;
    } completionHandler:nil];
}
- (void)dismiss {
    if(!self.presented)return;
    self.dismissing=YES;
    if(self.onDismiss)self.onDismiss();
    NSUInteger revision=++self.visibilityRevision;
    [NSAnimationContext runAnimationGroup:^(NSAnimationContext *context){
        context.duration=NSWorkspace.sharedWorkspace.accessibilityDisplayShouldReduceMotion?0:0.1;
        self.animator.alphaValue=0;
    } completionHandler:^{if(self.visibilityRevision==revision){[self orderOut:nil];self.alphaValue=1;}}];
}
- (void)cancelOperation:(id)sender { [self dismiss]; }
@end

@interface MBItemButton : NSButton
@property pid_t itemPID;
@property BOOL hovered;
@property BOOL searchRow;
@property BOOL selectedRow;
@property BOOL darkTheme;
@property NSString *itemTitle;
@property NSString *itemSubtitle;
@property NSString *sectionTag;
@property(copy) void (^onHover)(MBItemButton *button, BOOL entered);
@property NSTrackingArea *hoverArea;
@end
@implementation MBItemButton
- (void)updateTrackingAreas {
    [super updateTrackingAreas];
    if(!self.hoverArea) {
        self.hoverArea=[[NSTrackingArea alloc] initWithRect:NSZeroRect options:NSTrackingMouseEnteredAndExited|NSTrackingActiveAlways|NSTrackingInVisibleRect owner:self userInfo:nil];
        [self addTrackingArea:self.hoverArea];
    }
    if(self.hovered && self.window) {
        NSPoint pt=[self convertPoint:[self.window convertPointFromScreen:NSEvent.mouseLocation] fromView:nil];
        if(!NSPointInRect(pt,self.visibleRect)) {
            if(self.onHover)self.onHover(self,NO);
            else { self.hovered=NO;self.needsDisplay=YES; }
        }
    }
}
- (void)mouseEntered:(NSEvent *)event {
    if(self.onHover)self.onHover(self,YES);
    else { self.hovered=YES;self.needsDisplay=YES; }
}
- (void)mouseExited:(NSEvent *)event {
    if(self.onHover)self.onHover(self,NO);
    else { self.hovered=NO;self.needsDisplay=YES; }
}
- (void)drawRect:(NSRect)dirty {
    if(self.searchRow) {
        NSRect b=self.bounds;
        if(self.selectedRow) {
            [[NSColor.controlAccentColor colorWithAlphaComponent:self.darkTheme?0.34:0.15] setFill];
            [[NSBezierPath bezierPathWithRoundedRect:b xRadius:7 yRadius:7] fill];
        } else if(self.hovered) {
            [(self.darkTheme?[NSColor colorWithWhite:1 alpha:0.09]:[NSColor colorWithWhite:0 alpha:0.05]) setFill];
            [[NSBezierPath bezierPathWithRoundedRect:b xRadius:7 yRadius:7] fill];
        }
        NSRect well=NSMakeRect(8,(b.size.height-32)/2,48,32);
        NSBezierPath *wellPath=[NSBezierPath bezierPathWithRoundedRect:well xRadius:6 yRadius:6];
        [(self.darkTheme?[NSColor colorWithWhite:1 alpha:0.07]:[NSColor colorWithWhite:0 alpha:0.045]) setFill];
        [wellPath fill];
        if(self.image) {
            NSImage *img=self.image;
            BOOL isTemplate=img.isTemplate;
            if(isTemplate) {
                NSColor *tint=self.darkTheme?[NSColor colorWithWhite:1 alpha:0.8]:[NSColor colorWithWhite:0.15 alpha:0.75];
                img=[img imageWithSymbolConfiguration:[NSImageSymbolConfiguration configurationWithHierarchicalColor:tint]] ?: img;
            }
            NSSize size=img.size;
            if(size.width>0 && size.height>0) {
                CGFloat maxW=isTemplate?22.0:46.0,maxH=isTemplate?20.0:MBPanelIconSize;
                CGFloat scale=MIN(1.0,MIN(maxW/size.width,maxH/size.height));
                NSSize drawn=NSMakeSize(size.width*scale,size.height*scale);
                [NSGraphicsContext saveGraphicsState];
                [wellPath addClip];
                [img drawInRect:NSMakeRect(NSMidX(well)-drawn.width/2,NSMidY(well)-drawn.height/2,drawn.width,drawn.height) fromRect:NSZeroRect operation:NSCompositingOperationSourceOver fraction:1 respectFlipped:YES hints:nil];
                [NSGraphicsContext restoreGraphicsState];
            }
        }
        CGFloat rightEdge=b.size.width-10;
        if(self.sectionTag.length) {
            NSDictionary *tagAttrs=@{
                NSFontAttributeName:[NSFont systemFontOfSize:11 weight:NSFontWeightMedium],
                NSForegroundColorAttributeName:self.darkTheme?[NSColor colorWithWhite:1 alpha:0.78]:[NSColor colorWithWhite:0.15 alpha:0.62]
            };
            NSSize tagSize=[self.sectionTag sizeWithAttributes:tagAttrs];
            CGFloat pillW=ceil(tagSize.width)+12,pillH=20;
            NSRect pill=NSMakeRect(rightEdge-pillW,(b.size.height-pillH)/2,pillW,pillH);
            [(self.darkTheme?[NSColor colorWithWhite:1 alpha:0.11]:[NSColor colorWithWhite:0 alpha:0.06]) setFill];
            [[NSBezierPath bezierPathWithRoundedRect:pill xRadius:5 yRadius:5] fill];
            [self.sectionTag drawInRect:NSMakeRect(pill.origin.x+6,(b.size.height-tagSize.height)/2,ceil(tagSize.width),ceil(tagSize.height)) withAttributes:tagAttrs];
            rightEdge=pill.origin.x-8;
        }
        CGFloat textX=NSMaxX(well)+10,available=MAX(0,rightEdge-textX);
        if(available>4 && self.itemTitle.length) {
            NSMutableParagraphStyle *trunc=[NSMutableParagraphStyle new];
            trunc.lineBreakMode=NSLineBreakByTruncatingTail;
            NSDictionary *titleAttrs=@{
                NSFontAttributeName:[NSFont systemFontOfSize:13 weight:NSFontWeightMedium],
                NSForegroundColorAttributeName:self.darkTheme?[NSColor colorWithWhite:1 alpha:0.96]:[NSColor colorWithWhite:0.1 alpha:0.96],
                NSParagraphStyleAttributeName:trunc
            };
            NSSize titleSize=[self.itemTitle sizeWithAttributes:titleAttrs];
            BOOL showSub=self.itemSubtitle.length && ![self.itemSubtitle isEqualToString:self.itemTitle] && available>titleSize.width+42;
            CGFloat titleW=showSub?ceil(titleSize.width):available;
            [self.itemTitle drawInRect:NSMakeRect(textX,(b.size.height-titleSize.height)/2,titleW,ceil(titleSize.height)) withAttributes:titleAttrs];
            if(showSub) {
                NSDictionary *subAttrs=@{
                    NSFontAttributeName:[NSFont systemFontOfSize:11.5 weight:NSFontWeightRegular],
                    NSForegroundColorAttributeName:self.darkTheme?[NSColor colorWithWhite:1 alpha:0.56]:[NSColor colorWithWhite:0.15 alpha:0.52],
                    NSParagraphStyleAttributeName:trunc
                };
                NSSize subSize=[self.itemSubtitle sizeWithAttributes:subAttrs];
                CGFloat subX=textX+titleW+6;
                [self.itemSubtitle drawInRect:NSMakeRect(subX,(b.size.height-subSize.height)/2,MAX(0,rightEdge-subX),ceil(subSize.height)) withAttributes:subAttrs];
            }
        }
        return;
    }
    if(self.hovered){[(self.darkTheme?[NSColor colorWithWhite:1 alpha:0.14]:[NSColor colorWithWhite:0 alpha:0.08]) setFill];[[NSBezierPath bezierPathWithRoundedRect:self.bounds xRadius:6 yRadius:6] fill];}
    if(self.image && self.imagePosition==NSImageOnly) {
        NSImage *img=self.image;
        if(img.isTemplate) {
            NSColor *tint=self.darkTheme?[NSColor colorWithWhite:1 alpha:0.9]:[NSColor colorWithWhite:0.08 alpha:0.88];
            img=[img imageWithSymbolConfiguration:[NSImageSymbolConfiguration configurationWithHierarchicalColor:tint]] ?: img;
        }
        // Scale smaller tray images up too, but keep wide readings inside their button.
        NSSize size=img.size;
        if(size.width>0 && size.height>0) {
            CGFloat scale=MIN(self.bounds.size.width/size.width,MBOverflowIconSize/size.height);
            NSSize drawn=NSMakeSize(size.width*scale,size.height*scale);
            [img drawInRect:NSMakeRect((self.bounds.size.width-drawn.width)/2,(self.bounds.size.height-drawn.height)/2,drawn.width,drawn.height) fromRect:NSZeroRect operation:NSCompositingOperationSourceOver fraction:1 respectFlipped:YES hints:nil];
        }
    } else [super drawRect:dirty];
}
@end

@interface MBAppearanceView : NSView
@property NSDictionary *style;
@end
@implementation MBAppearanceView
- (void)drawRect:(NSRect)dirty {
    NSDictionary *s = self.style;
    unsigned rgb = 0;
    [[NSScanner scannerWithString:[s[@"color"] substringFromIndex:1]] scanHexInt:&rgb];
    NSColor *color = [NSColor colorWithSRGBRed:((rgb>>16)&255)/255.0 green:((rgb>>8)&255)/255.0 blue:(rgb&255)/255.0 alpha:0.72];
    NSRect r = NSInsetRect(self.bounds, 2, 1);
    NSArray *rects = [s[@"shape"] isEqual:@"split"] ? @[[NSValue valueWithRect:NSMakeRect(2,1,r.size.width*0.35,r.size.height)], [NSValue valueWithRect:NSMakeRect(r.size.width*0.52,1,r.size.width*0.48,r.size.height)]] : @[[NSValue valueWithRect:r]];
    for (NSValue *v in rects) {
        NSBezierPath *path = [NSBezierPath bezierPathWithRoundedRect:v.rectValue xRadius:[s[@"shape"] isEqual:@"none"]?0:9 yRadius:[s[@"shape"] isEqual:@"none"]?0:9];
        [NSGraphicsContext saveGraphicsState];
        if ([s[@"shadow"] boolValue]) { NSShadow *shadow=[NSShadow new]; shadow.shadowColor=[NSColor colorWithWhite:0 alpha:0.32]; shadow.shadowBlurRadius=5; shadow.shadowOffset=NSMakeSize(0,-2); [shadow set]; }
        if ([s[@"tint"] isEqual:@"solid"]) { [color setFill]; [path fill]; }
        else if ([s[@"tint"] isEqual:@"gradient"]) { [[[NSGradient alloc] initWithStartingColor:color endingColor:[color colorWithAlphaComponent:0.1]] drawInBezierPath:path angle:0]; }
        else if (![s[@"shape"] isEqual:@"none"] || [s[@"shadow"] boolValue]) { [[NSColor.windowBackgroundColor colorWithAlphaComponent:0.7] setFill]; [path fill]; }
        if ([s[@"border"] boolValue]) { [[NSColor.labelColor colorWithAlphaComponent:0.3] setStroke]; path.lineWidth=1; [path stroke]; }
        [NSGraphicsContext restoreGraphicsState];
    }
}
@end

@interface MBManager : NSObject <NSSearchFieldDelegate>
@property NSDictionary *settings;
@property NSDictionary *strings;
@property NSStatusItem *control;
@property NSStatusItem *divider;
@property NSStatusItem *always;
@property BOOL expanded;
@property BOOL showingAll;
@property(nonatomic) BOOL menusHidden;
@property NSMenu *savedMenu;
@property NSRunningApplication *previousApp;
@property MBPanel *panel;
@property NSSearchField *search;
@property NSMutableDictionary<NSArray *,NSImage *> *images;
@property NSMutableDictionary<NSArray *,NSString *> *imageURLs;
@property BOOL fallbackDark;
@property BOOL moving;
@property BOOL activating;
@property NSDictionary *temporaryItem;
@property BOOL returningTemporary;
@property NSSet *temporaryWindows;
@property CGRect temporaryFrame;
@property NSTimer *revealTimer;
@property CFAbsoluteTime revealDeadline;
@property BOOL capturing;
@property BOOL refreshPending;
@property NSUInteger captureGeneration;
@property NSMutableDictionary<NSNumber *,NSArray *> *captureAttempts;
@property NSArray<NSDictionary *> *panelItems;
@property NSString *panelNotice;
@property NSArray<MBItemButton *> *panelButtons;
@property(weak) MBItemButton *hoveredButton;
@property NSArray<NSPanel *> *overlays;
@property id globalMonitor;
@property id localMonitor;
@property id localMotionMonitor;
@property NSTimer *rehideTimer;
@property NSTimer *hoverTimer;
@property NSString *lastError;
@property NSString *assertionError;
@property BOOL itemListUnavailable;
@property BOOL searchMode;
@property NSInteger selectedIndex;
@property id assessmentAssertion;
@property NSUInteger assertionGeneration;
@property BOOL observingWorkspace;
@property NSTimer *workspaceDebounceTimer;
@property NSMutableDictionary<NSString *,NSString *> *sections27;
@property NSMutableArray<NSString *> *order27;
@property NSMutableDictionary<NSString *,NSMutableDictionary *> *agentCache;
@property NSMutableSet<NSArray *> *liveCapturedKeys;
- (NSDictionary *)state;
- (NSString *)apply:(NSDictionary *)payload;
- (void)stop;
- (void)showPanel:(BOOL)search;
- (void)collapse;
- (NSArray *)items;
- (void)refreshIcons;
- (void)renderPanel;
- (void)positionPanel:(NSSize)size;
- (void)captureItems:(NSArray *)items missingOnly:(BOOL)missingOnly;
- (void)localize:(NSDictionary *)strings;
- (void)refreshAppearance;
- (NSString *)restoreTemporaryItem;
- (dispatch_group_t)syncAssessmentAssertion;
- (void)clearAssessmentAssertion;
- (void)saveAgentLayout;
@end

static const NSTimeInterval MBMoveTimeout=0.25;
static NSString *MBOrderVisible27(MBManager *manager, NSDictionary *request, NSDictionary *neighbor, NSDictionary *original);

@implementation MBManager
- (instancetype)init {
    if ((self=[super init])) {
        _images=[NSMutableDictionary new]; _imageURLs=[NSMutableDictionary new]; _captureAttempts=[NSMutableDictionary new]; _strings=@{}; _lastError=@"";
        _agentCache=[NSMutableDictionary new]; _liveCapturedKeys=[NSMutableSet new];
        NSUserDefaults *defaults=NSUserDefaults.standardUserDefaults;
        NSDictionary *savedSections=[defaults dictionaryForKey:@"RockshinOps.MenuBar.Sections27"];
        _sections27=savedSections ? savedSections.mutableCopy : [NSMutableDictionary new];
        for(NSString *key in savedSections)if([key hasPrefix:@"pid:"])[_sections27 removeObjectForKey:key];
        NSArray *savedOrder=[defaults arrayForKey:@"RockshinOps.MenuBar.Order27"];
        _order27=savedOrder ? savedOrder.mutableCopy : [NSMutableArray new];
        // Seed first-run positions; AppKit owns subsequent user ordering.
        if(![defaults objectForKey:@"NSStatusItem Preferred Position rockshinops.storage"])
            [defaults setInteger:1 forKey:@"NSStatusItem Preferred Position rockshinops.storage"];
        [NSNotificationCenter.defaultCenter addObserver:self selector:@selector(screenChanged:) name:NSApplicationDidChangeScreenParametersNotification object:nil];
        [NSWorkspace.sharedWorkspace.notificationCenter addObserver:self selector:@selector(screenChanged:) name:NSWorkspaceActiveSpaceDidChangeNotification object:nil];
        [NSDistributedNotificationCenter.defaultCenter addObserver:self selector:@selector(screenChanged:) name:@"AppleInterfaceThemeChangedNotification" object:nil];
    }
    return self;
}
- (void)dealloc {
    [self.workspaceDebounceTimer invalidate];
    if(self.observingWorkspace){
        @try { [NSWorkspace.sharedWorkspace removeObserver:self forKeyPath:@"runningApplications"]; } @catch (NSException *ignored) {}
        self.observingWorkspace=NO;
    }
    if(self.assessmentAssertion){MBInvalidateAssessment(self.assessmentAssertion);self.assessmentAssertion=nil;}
}
- (void)saveAgentLayout {
    NSUserDefaults *defaults=NSUserDefaults.standardUserDefaults;
    [defaults setObject:self.sections27.copy forKey:@"RockshinOps.MenuBar.Sections27"];
    [defaults setObject:self.order27.copy forKey:@"RockshinOps.MenuBar.Order27"];
}
- (void)clearAssessmentAssertion {
    self.assertionGeneration++;
    if(self.assessmentAssertion){
        MBInvalidateAssessment(self.assessmentAssertion);
        self.assessmentAssertion=nil;
    }
}
- (void)syncOwnItems {
    BOOL alwaysEnabled=[self.settings[@"alwaysHidden"] boolValue];
    for(NSStatusItem *item in MBOwnItems()) {
        if(![item.button.accessibilityIdentifier isEqual:item.autosaveName])
            item.button.accessibilityIdentifier=item.autosaveName;
        NSString *key=[@"own:" stringByAppendingString:item.autosaveName];
        NSString *section=self.sections27[key] ?: @"visible";
        BOOL temporary=!self.returningTemporary && [self.temporaryItem[@"groupKey"] isEqualToString:key];
        BOOL hidden=self.control && !self.showingAll && !temporary &&
            (([section isEqualToString:@"hidden"] && !self.expanded) ||
             ([section isEqualToString:@"alwaysHidden"] && (alwaysEnabled || !self.expanded)));
        if(item.visible==hidden)item.visible=!hidden;
    }
}
- (void)clearTemporary {
    [self.revealTimer invalidate];self.revealTimer=nil;
    self.temporaryItem=nil;self.temporaryWindows=nil;self.temporaryFrame=CGRectZero;
    if(self.returningTemporary)self.control.button.toolTip=MBText(self.strings,@"展开或收起隐藏图标");
    self.returningTemporary=NO;
}
- (dispatch_group_t)syncAssessmentAssertion {
    dispatch_group_t pending=[self replaceAssessment];
    if(!pending && !self.assertionError && self.returningTemporary)[self clearTemporary];
    return pending;
}
- (dispatch_group_t)replaceAssessment {
    if(!MBUsesMenuBarAgent())return nil;
    [self syncOwnItems];
    self.assertionError=nil;
    BOOL alwaysEnabled=[self.settings[@"alwaysHidden"] boolValue];
    NSUInteger generation=++self.assertionGeneration;
    if(!self.control || self.showingAll){
        if(self.assessmentAssertion){MBInvalidateAssessment(self.assessmentAssertion);self.assessmentAssertion=nil;}
        return nil;
    }
    BOOL hideHidden=!self.expanded;
    BOOL hideAlways=alwaysEnabled && !self.showingAll;
    NSString *ownBundle=NSBundle.mainBundle.bundleIdentifier ?: @"";
    NSString *tempGroup=self.returningTemporary ? nil : self.temporaryItem[@"groupKey"];
    NSMutableSet<NSString *> *concealedBundles=[NSMutableSet new];
    NSMutableSet<NSNumber *> *concealedSystem=[NSMutableSet new];
    [self.sections27 enumerateKeysAndObjectsUsingBlock:^(NSString *groupKey, NSString *section, BOOL *stop) {
        if(tempGroup && [tempGroup isEqualToString:groupKey])return;
        BOOL conceal=(hideHidden && [section isEqualToString:@"hidden"])
            || (hideAlways && [section isEqualToString:@"alwaysHidden"])
            || (!alwaysEnabled && hideHidden && [section isEqualToString:@"alwaysHidden"]);
        if(!conceal)return;
        if([groupKey hasPrefix:@"app:"]){
            NSString *bundle=[groupKey substringFromIndex:4];
            if(bundle.length && ![bundle isEqualToString:ownBundle])[concealedBundles addObject:bundle];
        } else if([groupKey hasPrefix:@"sys:"]){
            NSInteger sysID=[[groupKey substringFromIndex:4] integerValue];
            if(sysID>=0 && sysID<=8 && sysID!=2 && sysID!=8)[concealedSystem addObject:@(sysID)];
        }
    }];
    if(!concealedBundles.count && !concealedSystem.count){
        if(self.assessmentAssertion){MBInvalidateAssessment(self.assessmentAssertion);self.assessmentAssertion=nil;}
        return nil;
    }
    // On macOS 27 the bundle allowlist can hide a second copy's own status items.
    NSURL *preferred=ownBundle.length ? [NSWorkspace.sharedWorkspace URLForApplicationWithBundleIdentifier:ownBundle] : nil;
    if(preferred && ![preferred.URLByResolvingSymlinksInPath.path isEqualToString:NSBundle.mainBundle.bundleURL.URLByResolvingSymlinksInPath.path]){
        if(self.assessmentAssertion){MBInvalidateAssessment(self.assessmentAssertion);self.assessmentAssertion=nil;}
        self.assertionError=MBText(self.strings,@"macOS 默认打开的是另一份 RockshinOps。为保留菜单栏按钮，当前副本已暂停隐藏图标。");
        return nil;
    }
    NSMutableSet<NSString *> *allowedBundles=[NSMutableSet new];
    if(ownBundle.length)[allowedBundles addObject:ownBundle];
    [allowedBundles addObject:@"com.apple.campo"];
    [allowedBundles addObject:@"com.apple.Spotlight"];
    for(NSRunningApplication *app in NSWorkspace.sharedWorkspace.runningApplications){
        NSString *bundle=app.bundleIdentifier;
        if([bundle isEqualToString:@"com.apple.TextInputMenuAgent"] && [concealedSystem containsObject:@4])continue;
        if(bundle.length && ![concealedBundles containsObject:bundle])[allowedBundles addObject:bundle];
    }
    for(NSDictionary *entry in self.agentCache.allValues){
        NSString *bundle=entry[@"bundle"];
        if([bundle isEqualToString:@"com.apple.TextInputMenuAgent"] && [concealedSystem containsObject:@4])continue;
        if(bundle.length && ![bundle isEqualToString:@"com.apple.MenuBarAgent"] && ![concealedBundles containsObject:bundle])[allowedBundles addObject:bundle];
    }
    NSMutableArray<NSNumber *> *allowedSystem=[NSMutableArray new];
    for(NSInteger i=0;i<=8;i++){
        if(![concealedSystem containsObject:@(i)])[allowedSystem addObject:@(i)];
    }
    __weak MBManager *weak=self;
    dispatch_group_t pending=dispatch_group_create();
    dispatch_group_enter(pending);
    MBActivateAssessment(allowedSystem, allowedBundles.allObjects, ^(id newAssertion, NSError *error) {
        void (^finish)(void)=^{
            MBManager *strong=weak;
            if(!strong || strong.assertionGeneration!=generation){
                if(newAssertion)MBInvalidateAssessment(newAssertion);
            }else if(error || !newAssertion){
                // The previous filter remains valid until its replacement succeeds.
                strong.assertionError=MBText(strong.strings,@"当前 macOS 版本拒绝了菜单栏隐藏请求，暂无法自动隐藏图标。");
            } else {
                strong.assertionError=nil;
                id old=strong.assessmentAssertion;
                strong.assessmentAssertion=newAssertion;
                if(strong.returningTemporary)[strong clearTemporary];
                if(old)MBInvalidateAssessment(old);
            }
            dispatch_group_leave(pending);
        };
        if(NSThread.isMainThread)finish();
        else dispatch_async(dispatch_get_main_queue(),finish);
    });
    return pending;
}
// All layout edits and temporary reveals use the same commit boundary.
// The callback runs on the main queue, so only the request worker may wait.
- (NSString *)confirmAssessment:(dispatch_group_t)pending generation:(NSUInteger)generation {
    if(!generation)return nil;
    if(pending && !NSThread.isMainThread)
        dispatch_group_wait(pending,dispatch_time(DISPATCH_TIME_NOW,(int64_t)(MBMoveTimeout*NSEC_PER_SEC)));
    return MBMain(^id{
        if(self.assertionGeneration!=generation)return MBText(self.strings,@"目标位置已变化，请重新选择。");
        if(pending && dispatch_group_wait(pending,DISPATCH_TIME_NOW)){
            self.assertionGeneration++;
            self.assertionError=MBText(self.strings,@"当前菜单栏未能确认图标的新位置，请刷新后查看。");
        }
        return self.assertionError;
    });
}
- (void)observeValueForKeyPath:(NSString *)keyPath ofObject:(id)object change:(NSDictionary *)change context:(void *)context {
    if([keyPath isEqualToString:@"runningApplications"]){
        dispatch_async(dispatch_get_main_queue(),^{
            if(!self.control || !self.assessmentAssertion)return;
            [self.workspaceDebounceTimer invalidate];
            self.workspaceDebounceTimer=[NSTimer scheduledTimerWithTimeInterval:0.35 target:self selector:@selector(workspaceAppsSettled:) userInfo:nil repeats:NO];
        });
        return;
    }
    [super observeValueForKeyPath:keyPath ofObject:object change:change context:context];
}
- (void)workspaceAppsSettled:(NSTimer *)timer {
    self.workspaceDebounceTimer=nil;
    if(self.control && self.assessmentAssertion)[self syncAssessmentAssertion];
}
- (void)screenChanged:(NSNotification *)note { [self.captureAttempts removeAllObjects]; self.panelItems=nil; [self collapse]; [self refreshAppearance]; }
- (CGFloat)hiddenLength {
    CGFloat width=0; for (NSScreen *screen in NSScreen.screens) width+=screen.frame.size.width;
    return width*2;
}
- (void)updateLengths {
    if(MBUsesMenuBarAgent()){
        self.control.button.image=MBControlImage();
        self.control.button.accessibilityIdentifier=@"RockshinOps.MenuBar.Toggle";
        self.control.button.accessibilityLabel=MBText(self.strings,@"展开或收起隐藏图标");
        self.control.button.toolTip=MBText(self.strings,@"展开或收起隐藏图标");
        [self syncAssessmentAssertion];
        return;
    }
    CGFloat hidden=self.expanded?20:[self hiddenLength],always=self.showingAll?20:[self hiddenLength];
    if(self.divider.length!=hidden)self.divider.length=hidden;
    if(self.always.length!=always)self.always.length=always;
    self.control.button.image=MBControlImage();
    self.control.button.accessibilityLabel=MBText(self.strings,@"展开或收起隐藏图标");
    self.control.button.toolTip=MBText(self.strings,@"展开或收起隐藏图标");
    NSString *style=self.settings[@"divider"];
    NSImage *mark=[style isEqual:@"none"]?nil:[NSImage imageWithSystemSymbolName:[style isEqual:@"dot"]?@"circle.fill":@"line.diagonal" accessibilityDescription:MBText(self.strings,@"分区边界")];
    self.divider.button.image=mark; self.always.button.image=mark;
}
- (void)setMenusHidden:(BOOL)hidden {
    if (hidden==_menusHidden) return;
    _menusHidden=hidden;
    if (hidden) {
        self.previousApp=NSWorkspace.sharedWorkspace.frontmostApplication;
        self.savedMenu=NSApp.mainMenu;
        NSApp.mainMenu=[NSMenu new];
        [NSApp activateIgnoringOtherApps:YES];
    } else {
        NSApp.mainMenu=self.savedMenu; self.savedMenu=nil;
        if (NSWorkspace.sharedWorkspace.frontmostApplication.processIdentifier==getpid() && self.previousApp.processIdentifier!=getpid()) [self.previousApp activateWithOptions:0];
        self.previousApp=nil;
    }
}
- (void)armRehide {
    [self.rehideTimer invalidate];self.rehideTimer=nil;
    double seconds=[self.settings[@"rehideDelay"] doubleValue];
    if (seconds>0) self.rehideTimer=[NSTimer scheduledTimerWithTimeInterval:seconds target:self selector:@selector(rehide:) userInfo:nil repeats:NO];
}
- (void)rehide:(NSTimer *)timer {
    // Never retract an item while its app's menu is tracking or a mouse drag is active.
    BOOL tracking=[NSRunLoop.currentRunLoop.currentMode isEqual:NSEventTrackingRunLoopMode];
    for (NSDictionary *w in MBOnscreenWindows()) if ([w[(__bridge NSString *)kCGWindowNumber] integerValue]!=self.panel.windowNumber && [w[(__bridge NSString *)kCGWindowLayer] integerValue]==NSPopUpMenuWindowLevel) tracking=YES;
    if (tracking || NSEvent.pressedMouseButtons) { [self armRehide]; return; }
    [self collapse];
}
- (void)syncLocalMotionMonitor {
    BOOL need=self.control && (self.panel.presented || [self.settings[@"showOnHover"] boolValue]);
    if(need && !self.localMotionMonitor) {
        __weak MBManager *weak=self;
        self.localMotionMonitor=[NSEvent addLocalMonitorForEventsMatchingMask:NSEventMaskMouseMoved|NSEventMaskScrollWheel handler:^NSEvent *(NSEvent *e){[weak event:e];return e;}];
    } else if(!need && self.localMotionMonitor) {
        [NSEvent removeMonitor:self.localMotionMonitor];
        self.localMotionMonitor=nil;
    }
}
- (void)endExpansion {
    self.expanded=NO; self.showingAll=NO;
    [self updateHoveredButton:nil];
    [self.panel dismiss]; [self syncLocalMotionMonitor]; [self.rehideTimer invalidate]; [self.hoverTimer invalidate];self.hoverTimer=nil;
    [self setMenusHidden:NO];
}
- (void)collapse {
    [self endExpansion];
    [self updateLengths];
}
- (void)restoreExpansionShowingAll:(BOOL)all {
    self.expanded=YES;
    self.showingAll=all;
    if([self.settings[@"hideAppMenus"] boolValue])[self setMenusHidden:YES];
    [self armRehide];
}
- (void)collapseAfterFailedRestore {
    // The collapsed filter is still active. Do not submit another replacement.
    [self endExpansion];
    [self syncOwnItems];
}
- (void)expand {
    self.expanded=YES; [self updateLengths];
    if ([self.settings[@"hideAppMenus"] boolValue]) [self setMenusHidden:YES];
    [self armRehide];
    if (MBUsesMenuBarAgent()) {
        __weak MBManager *weak=self;
        dispatch_after(dispatch_time(DISPATCH_TIME_NOW,(int64_t)(0.45*NSEC_PER_SEC)),dispatch_get_main_queue(),^{
            if(weak.control && weak.expanded)[weak captureImages:YES];
        });
    }
}
- (void)clicked:(id)sender {
    if (sender && NSApp.currentEvent.type==NSEventTypeRightMouseUp) { [self contextMenu]; return; }
    [self.hoverTimer invalidate];self.hoverTimer=nil;
    if (self.expanded || self.panel.presented) [self collapse];
    else if ([self.settings[@"usePanel"] boolValue]) [self showPanel:NO];
    else [self expand];
}
- (void)contextMenu {
    NSMenu *menu=[NSMenu new];
    NSArray *rows=@[
        @[@"打开 RockshinOps",@"open"], @[@"菜单栏设置…",@"menuBarSettings"], @[@"应用设置…",@"settings"], @[],
        @[@"打开展开栏",@"panel"], @[@"展开或收起隐藏图标",@"toggle"], @[@"搜索菜单栏图标",@"search"],
        @[@"显示全部分区",@"all"], @[@"刷新图标",@"refresh"], @[], @[@"退出 RockshinOps",@"quit"]
    ];
    for (NSArray *row in rows) {
        if (!row.count) { [menu addItem:NSMenuItem.separatorItem]; continue; }
        NSMenuItem *item=[[NSMenuItem alloc] initWithTitle:MBText(self.strings,row[0]) action:@selector(contextAction:) keyEquivalent:@""];
        item.representedObject=row[1]; item.target=self; [menu addItem:item];
    }
    [menu popUpMenuPositioningItem:nil atLocation:NSEvent.mouseLocation inView:nil];
}
- (void)contextAction:(NSMenuItem *)sender {
    NSString *action=sender.representedObject;
    if ([action isEqual:@"panel"]) [self showPanel:NO];
    else if ([action isEqual:@"toggle"]) { if(self.expanded || self.panel.presented) [self collapse]; else [self expand]; }
    else if ([action isEqual:@"search"]) [self showPanel:YES];
    else if ([action isEqual:@"all"]) { self.showingAll=YES; [self expand]; }
    else if ([action isEqual:@"refresh"]) {
        self.lastError=@"";
        if (!MBUsesMenuBarAgent() && !CGPreflightScreenCaptureAccess()) {
            self.lastError=MBText(self.strings,@"展开栏需要屏幕录制权限以显示真实菜单栏图标。");
            NSAlert *alert=[NSAlert new]; alert.messageText=self.lastError; [alert runModal];
        } else [self refreshIcons];
    }
    else rockshin_menubar_action((char *)action.UTF8String);
}
- (BOOL)inMenuBar:(NSPoint)p {
    for (NSScreen *s in NSScreen.screens) if (NSPointInRect(p,NSMakeRect(s.frame.origin.x,NSMaxY(s.frame)-NSStatusBar.systemStatusBar.thickness,s.frame.size.width,NSStatusBar.systemStatusBar.thickness))) return YES;
    return NO;
}
- (void)updatePanelHoverAtScreenPoint:(NSPoint)point {
    if(!NSPointInRect(point,self.panel.frame)){[self updateHoveredButton:nil];return;}
    NSPoint windowPoint=[self.panel convertPointFromScreen:point];
    for(MBItemButton *button in self.panelButtons) {
        NSPoint local=[button convertPoint:windowPoint fromView:nil];
        if(NSPointInRect(local,button.visibleRect)) {
            [self updateHoveredButton:button];
            return;
        }
    }
    [self updateHoveredButton:nil];
}
- (void)event:(NSEvent *)event {
    if(self.hoverTimer && (event.type==NSEventTypeLeftMouseDown || event.type==NSEventTypeLeftMouseDragged)){
        [self.hoverTimer invalidate];self.hoverTimer=nil;
    }
    if(self.moving || self.activating)return;
    BOOL motion=event.type==NSEventTypeMouseMoved || event.type==NSEventTypeScrollWheel;
    BOOL hover=event.type==NSEventTypeMouseMoved && [self.settings[@"showOnHover"] boolValue];
    if(motion && !hover && !self.panel.presented)return;
    NSPoint p=NSEvent.mouseLocation;
    BOOL atBar=!motion && [self inMenuBar:p];
    if (event.type==NSEventTypeLeftMouseDragged && !self.showingAll && atBar && (event.modifierFlags & NSEventModifierFlagCommand) && [self.settings[@"showAllOnDrag"] boolValue]) {
        self.showingAll=YES; [self expand];
    }
    if (event.type==NSEventTypeLeftMouseUp && self.showingAll) { [self armRehide]; }
    if (event.type==NSEventTypeRightMouseUp && atBar && [self.settings[@"secondaryMenu"] boolValue]) {
        // Only empty status-bar space; never steal another app's context menu.
        CGPoint point=CGPointMake(p.x,NSMaxY(NSScreen.screens.firstObject.frame)-p.y);
        if(MBUsesMenuBarAgent() && !MBAgentPointIsBlank(point,MBScanAgentSlots()))return;
        for(NSDictionary *w in MBWindows()){
            if([w[(__bridge NSString *)kCGWindowLayer] integerValue]==NSStatusWindowLevel && CGRectContainsPoint(MBRect(w),point))return;
        }
        [self contextMenu];
    }
    if(motion && self.panel.presented)[self updatePanelHoverAtScreenPoint:p];
    if(hover) {
        BOOL overControl=self.control.button.window && NSPointInRect(p,self.control.button.window.frame);
        if(overControl && !self.expanded && !self.panel.presented && !self.hoverTimer) self.hoverTimer=[NSTimer scheduledTimerWithTimeInterval:MAX(0.01,[self.settings[@"hoverDelay"] doubleValue]) target:self selector:@selector(hover:) userInfo:nil repeats:NO];
        if(!overControl) { [self.hoverTimer invalidate]; self.hoverTimer=nil; }
    }
    if(event.type==NSEventTypeLeftMouseDown && self.panel.presented && !NSPointInRect(p,self.panel.frame) && !atBar) [self collapse];
}
- (void)hover:(NSTimer *)timer {
    self.hoverTimer=nil;
    if(self.moving || self.activating || self.expanded || self.panel.presented || NSEvent.pressedMouseButtons ||
       !NSPointInRect(NSEvent.mouseLocation,self.control.button.window.frame))return;
    if([self.settings[@"usePanel"] boolValue])[self showPanel:NO];else [self expand];
}
- (BOOL)removesTemporarySection:(NSDictionary *)settings {
    return self.temporaryItem && (![settings[@"enabled"] boolValue] ||
        (![settings[@"alwaysHidden"] boolValue] && [self.temporaryItem[@"section"] isEqual:@"alwaysHidden"]));
}
- (NSString *)apply:(NSDictionary *)payload {
    NSDictionary *settings=payload[@"settings"];
    BOOL changesLayout=![settings[@"enabled"] boolValue] || [settings[@"alwaysHidden"] boolValue]!=[self.settings[@"alwaysHidden"] boolValue];
    if((changesLayout && (self.activating || self.moving)) || [self removesTemporarySection:settings])
        return MBText(self.strings,@"正在调整菜单栏图标，请稍后重试。");
    if ([settings[@"enabled"] boolValue] && MBIceRunning()) return MBText(payload[@"strings"],@"请先退出 Ice，避免两个菜单栏管理器同时运行。");
    NSDictionary *previous=self.settings;
    self.settings=settings; self.strings=payload[@"strings"] ?: @{};
    if (![settings[@"enabled"] boolValue]) { [self stop]; return nil; }
    NSEventMask buttons=NSEventMaskLeftMouseDown|NSEventMaskLeftMouseUp|NSEventMaskLeftMouseDragged|NSEventMaskRightMouseUp;
    __weak MBManager *weak=self;
    BOOL agentMode=MBUsesMenuBarAgent();
    BOOL freshEnable=!self.control;
    if(!self.control) {
        self.control=MBCreateStatusItem(@"RockshinOps.MenuBar.Toggle",26,@0);
        self.control.button.target=self; self.control.button.action=@selector(clicked:);
        self.control.button.focusRingType=NSFocusRingTypeNone;
        ((NSButtonCell *)self.control.button.cell).highlightsBy=NSNoCellMask;
        [self.control.button sendActionOn:NSEventMaskLeftMouseUp|NSEventMaskRightMouseUp];
        if(!agentMode) {
            self.divider=MBCreateStatusItem(@"RockshinOps.MenuBar.Hidden",20,@2);
            self.divider.button.toolTip=MBText(self.strings,@"按住 Command 拖动图标到分区边界左侧以隐藏");
        }
        self.localMonitor=[NSEvent addLocalMonitorForEventsMatchingMask:buttons handler:^NSEvent *(NSEvent *e){[weak event:e];return e;}];
    }
    BOOL hover=[settings[@"showOnHover"] boolValue];
    if(!self.globalMonitor || hover!=[previous[@"showOnHover"] boolValue]) {
        if(self.globalMonitor)[NSEvent removeMonitor:self.globalMonitor];
        NSEventMask global=hover ? buttons|NSEventMaskMouseMoved : buttons;
        self.globalMonitor=[NSEvent addGlobalMonitorForEventsMatchingMask:global handler:^(NSEvent *e){[weak event:e];}];
    }
    [self syncLocalMotionMonitor];
    if(!agentMode) {
        if([settings[@"alwaysHidden"] boolValue] && !self.always)self.always=MBCreateStatusItem(@"RockshinOps.MenuBar.AlwaysHidden",20,nil);
        if(![settings[@"alwaysHidden"] boolValue] && self.always) { MBSaveStatusItemPosition(self.always);[NSStatusBar.systemStatusBar removeStatusItem:self.always];self.always=nil; }
    } else {
        if(!self.observingWorkspace){
            [NSWorkspace.sharedWorkspace addObserver:self forKeyPath:@"runningApplications" options:0 context:NULL];
            self.observingWorkspace=YES;
        }
        if(freshEnable)[self items];
    }
    if((self.expanded || self.panel.presented) && ![previous[@"rehideDelay"] isEqual:settings[@"rehideDelay"]])[self armRehide];
    if(!hover){[self.hoverTimer invalidate];self.hoverTimer=nil;}
    if(self.expanded && [previous[@"hideAppMenus"] boolValue]!=[settings[@"hideAppMenus"] boolValue])
        [self setMenusHidden:[settings[@"hideAppMenus"] boolValue]];
    [self updateLengths]; [self refreshAppearance];
    return nil;
}
- (void)stop {
    self.captureGeneration++;self.capturing=NO;self.refreshPending=NO;
    self.panelItems=nil;
    [self clearTemporary];
    [self.workspaceDebounceTimer invalidate];self.workspaceDebounceTimer=nil;
    if(self.observingWorkspace){
        @try { [NSWorkspace.sharedWorkspace removeObserver:self forKeyPath:@"runningApplications"]; } @catch (NSException *ignored) {}
        self.observingWorkspace=NO;
    }
    self.assertionError=nil;
    // Snapshot every position before removing any item shifts its neighbors.
    MBSaveStatusItemPosition(self.control);MBSaveStatusItemPosition(self.divider);MBSaveStatusItemPosition(self.always);
    if(self.control)[NSStatusBar.systemStatusBar removeStatusItem:self.control];
    if(self.divider)[NSStatusBar.systemStatusBar removeStatusItem:self.divider];
    if(self.always)[NSStatusBar.systemStatusBar removeStatusItem:self.always];
    self.control=nil;self.divider=nil;self.always=nil;
    [self clearAssessmentAssertion];
    [self collapse];
    if(self.globalMonitor) [NSEvent removeMonitor:self.globalMonitor]; if(self.localMonitor) [NSEvent removeMonitor:self.localMonitor];
    if(self.localMotionMonitor) [NSEvent removeMonitor:self.localMotionMonitor];
    self.globalMonitor=nil; self.localMonitor=nil; self.localMotionMonitor=nil;
    for(NSPanel *p in self.overlays) [p orderOut:nil];self.overlays=@[];
}
// A removed status item can retain a WindowServer window at the same position
// and with the same owner and title as its replacement. Only registered items act.
- (NSArray *)registeredWindows {
    NSArray *windows=MBWindows();
    typedef int32_t (*MainConnection)(void);
    typedef CGError (*MenuBarWindowList)(int32_t,int32_t,int32_t,CGWindowID *,int32_t *);
    static MainConnection connection;
    static MenuBarWindowList list;
    static dispatch_once_t once;
    dispatch_once(&once,^{
        connection=(MainConnection)dlsym(RTLD_DEFAULT,"CGSMainConnectionID");
        list=(MenuBarWindowList)dlsym(RTLD_DEFAULT,"CGSGetProcessMenuBarWindowList");
    });
    int32_t capacity=(int32_t)MAX(1,windows.count),count=0;
    NSMutableData *buffer=[NSMutableData dataWithLength:(NSUInteger)capacity*sizeof(CGWindowID)];
    CGWindowID *ids=buffer.mutableBytes;
    if(!connection || !list || list(connection(),0,capacity,ids,&count)!=kCGErrorSuccess || count<0 || count>capacity)return nil;
    NSMutableSet *registered=[NSMutableSet setWithCapacity:count];
    for(int32_t i=0;i<count;i++)[registered addObject:@(ids[i])];
    NSMutableArray *items=[NSMutableArray arrayWithCapacity:count];
    for(NSDictionary *w in windows)if([registered containsObject:w[(__bridge NSString *)kCGWindowNumber]])[items addObject:w];
    return items;
}
- (NSArray *)statusWindows {
    NSArray *windows=[self registeredWindows];
    self.itemListUnavailable=windows==nil;
    return windows ?: @[];
}
- (NSArray *)items { return MBUsesMenuBarAgent() ? [self agentItems] : [self itemsFromWindows:[self statusWindows]]; }
- (void)ensureFallbackIconForEntry:(NSDictionary *)entry app:(NSRunningApplication *)app dark:(BOOL)dark {
    NSArray *identity=@[entry[@"id"],entry[@"pid"]];
    BOOL liveCaptured=[self.liveCapturedKeys containsObject:identity];
    if([self.imageURLs[identity] length] && (liveCaptured || self.fallbackDark==dark))return;
    NSImage *icon=MBFallbackIconForEntry(app,[entry[@"sysID"] integerValue],entry[@"name"],dark);
    if(!icon)return;
    NSString *url=MBPNG(icon);
    if(!url.length)return;
    self.images[identity]=icon;
    self.imageURLs[identity]=url;
}
- (NSArray *)agentItems {
    [self syncOwnItems];
    // Saved hidden groups still belong to our own filter when AX cannot enumerate live slots.
    NSArray<NSDictionary *> *rawSlots=AXIsProcessTrusted() ? MBScanAgentSlots() : @[];
    if(!rawSlots){self.itemListUnavailable=YES;return @[];}
    NSArray<NSDictionary *> *slots=MBFilterAndTagAgentSlots(rawSlots);
    self.itemListUnavailable=NO;
    NSString *ownBundle=NSBundle.mainBundle.bundleIdentifier ?: @"";
    NSString *toggleLabel=MBText(self.strings,@"展开或收起隐藏图标");
    NSWindow *controlWin=self.control.button.window;
    CGFloat controlX=controlWin ? controlWin.frame.origin.x : -10000.0;
    NSRunningApplication *ccApp=[NSRunningApplication runningApplicationsWithBundleIdentifier:@"com.apple.controlcenter"].firstObject;
    NSString *controlCenterOwner=ccApp.localizedName ?: MBText(self.strings,@"控制中心");
    NSMutableDictionary<NSString *,NSRunningApplication *> *runningByBundle=[NSMutableDictionary new];
    for(NSRunningApplication *app in NSWorkspace.sharedWorkspace.runningApplications){
        if(app.bundleIdentifier.length)runningByBundle[app.bundleIdentifier]=app;
    }
    NSMutableSet<NSString *> *seenKeys=[NSMutableSet new];
    NSMutableSet *liveGroups=[NSMutableSet new];
    // Keep a surviving sibling's identity even when AX changes the enumeration order.
    NSMutableDictionary *priorKeys=[NSMutableDictionary new];
    for(NSDictionary *entry in self.agentCache.allValues){
        if(entry[@"element"] && [entry[@"sysID"] integerValue]<0)
            priorKeys[@[entry[@"groupKey"],entry[@"pid"],entry[@"element"]]]=entry[@"itemKey"];
    }
    // Include the control for ordering only. syncOwnItems manages visibility of metrics.
    NSArray<NSStatusItem *> *metrics=MBOwnItems();
    NSArray<NSStatusItem *> *ownItems=self.control ? [metrics arrayByAddingObject:self.control] : metrics;
    for(NSStatusItem *item in ownItems) {
        BOOL toggle=item==self.control;
        NSString *key=[@"own:" stringByAppendingString:item.autosaveName];
        NSStatusBarButton *button=item.button;
        NSDictionary *slot=MBOwnSlot(item,slots);
        NSRect frame=slot ? MBAgentRect(slot) : button.window.frame;
        if(toggle && NSIsEmptyRect(frame))continue;
        [seenKeys addObject:key];
        NSMutableDictionary *entry=self.agentCache[key] ?: [NSMutableDictionary new];
        entry[@"id"]=@(MBHashID(key));
        entry[@"pid"]=@(getpid());
        entry[@"bundle"]=ownBundle;
        entry[@"groupKey"]=key;
        entry[@"itemKey"]=key;
        entry[@"sysID"]=@(-1);
        entry[@"toggle"]=@(toggle);
        entry[@"name"]=toggle ? toggleLabel : (button.toolTip.length ? button.toolTip : item.autosaveName);
        entry[@"owner"]=@"RockshinOps";
        entry[@"x"]=@(frame.origin.x);
        entry[@"y"]=slot[@"y"] ?: @0;
        entry[@"width"]=@(frame.size.width);
        entry[@"height"]=@(frame.size.height);
        entry[@"movable"]=@YES;
        entry[@"live"]=@(slot!=nil);
        entry[@"overflowed"]=@([slot[@"overflowed"] boolValue]);
        entry[@"bounds"]=slot[@"bounds"];
        entry[@"ownID"]=item.autosaveName;
        [entry removeObjectForKey:@"element"];
        self.agentCache[key]=entry;
        NSArray *identity=@[entry[@"id"],entry[@"pid"]];
        if(toggle)self.imageURLs[identity]=MBControlPNG();
        else if(button.image && self.images[identity]!=button.image) {
            NSString *url=MBPNG(button.image);
            if(url.length) {
                self.images[identity]=button.image;
                self.imageURLs[identity]=url;
            }
        }
    }
    for(NSDictionary *slot in slots){
        pid_t pid=[slot[@"pid"] intValue];
        NSString *bundle=slot[@"bundle"] ?: @"";
        NSString *owner=slot[@"owner"] ?: @"";
        NSString *ident=slot[@"identifier"] ?: @"";
        NSString *desc=slot[@"desc"] ?: @"";
        NSString *title=slot[@"title"] ?: @"";
        BOOL isOwn=pid==getpid() || (ownBundle.length && [bundle isEqualToString:ownBundle]);
        BOOL otherCopy=!isOwn && ([bundle isEqualToString:@"dev.rockshinops.desktop"] ||
                                  [bundle isEqualToString:@"dev.rockshinops.desktop.dev"]);
        if(otherCopy)continue;
        if(isOwn && metrics.count)continue;
        BOOL isOwnToggle=isOwn && ([ident isEqualToString:@"RockshinOps.MenuBar.Toggle"]
            || (toggleLabel.length && ([desc containsString:toggleLabel] || [title containsString:toggleLabel]))
            || (controlWin && fabs([slot[@"x"] doubleValue]-controlX)<=2.0));
        if(isOwnToggle)continue;
        NSInteger sysID=MBSystemItemID(bundle,ident);
        NSString *groupKey=sysID>=0 ? [NSString stringWithFormat:@"sys:%ld",(long)sysID]
            : (bundle.length ? [@"app:" stringByAppendingString:bundle] : [NSString stringWithFormat:@"pid:%d",pid]);
        [liveGroups addObject:groupKey];
        NSString *itemKey=groupKey;
        if(sysID<0){
            BOOL named=ident.length && ![ident hasPrefix:@"Item-"];
            NSString *base=named ? [NSString stringWithFormat:@"%@::%@",groupKey,ident] : groupKey;
            NSString *previous=slot[@"element"] ? priorKeys[@[groupKey,@(pid),slot[@"element"]]] : nil;
            itemKey=previous ?: (named ? base : [base stringByAppendingString:@"::0"]);
            NSUInteger suffix=1;
            while([seenKeys containsObject:itemKey] ||
                  (self.agentCache[itemKey][@"element"] && slot[@"element"] &&
                   ![self.agentCache[itemKey][@"element"] isEqual:slot[@"element"]])){
                itemKey=[NSString stringWithFormat:@"%@::%lu",base,(unsigned long)suffix++];
            }
        }
        [seenKeys addObject:itemKey];
        BOOL movable=!isOwn && sysID!=2 && sysID!=8 && !(MBSystemHost(bundle) && sysID<0);
        NSString *name=@"";
        if(sysID==8) name=controlCenterOwner;
        else if(desc.length && ![desc hasPrefix:@"Item-"]) name=desc;
        else if(title.length && ![title hasPrefix:@"Item-"]) name=title;
        else if(sysID>=0) name=MBText(self.strings,MBSystemItemNameKey(sysID));
        else name=owner.length ? owner : bundle;
        if(!owner.length) owner=sysID>=0 ? controlCenterOwner : name;
        NSMutableDictionary *entry=self.agentCache[itemKey] ?: [NSMutableDictionary new];
        entry[@"id"]=@(MBHashID(itemKey));
        entry[@"pid"]=@(pid);
        entry[@"bundle"]=bundle;
        entry[@"groupKey"]=groupKey;
        entry[@"itemKey"]=itemKey;
        entry[@"sysID"]=@(sysID);
        entry[@"name"]=name;
        entry[@"owner"]=owner;
        entry[@"x"]=slot[@"x"] ?: @0;
        entry[@"y"]=slot[@"y"] ?: @0;
        entry[@"width"]=slot[@"width"] ?: @24;
        entry[@"height"]=slot[@"height"] ?: @24;
        entry[@"movable"]=@(movable);
        entry[@"live"]=@YES;
        entry[@"overflowed"]=@([slot[@"overflowed"] boolValue]);
        entry[@"bounds"]=slot[@"bounds"];
        [entry removeObjectForKey:@"placeholder"];
        if(slot[@"element"])entry[@"element"]=slot[@"element"];
        else [entry removeObjectForKey:@"element"];
        self.agentCache[itemKey]=entry;
    }
    NSMutableArray<NSString *> *prune=[NSMutableArray new];
    for(NSString *itemKey in self.agentCache.allKeys){
        if([seenKeys containsObject:itemKey])continue;
        NSMutableDictionary *entry=self.agentCache[itemKey];
        entry[@"live"]=@NO;
        [entry removeObjectForKey:@"element"];
        NSString *groupKey=entry[@"groupKey"];
        if([groupKey hasPrefix:@"own:"] || [liveGroups containsObject:groupKey]){[prune addObject:itemKey];continue;}
        NSString *saved=self.sections27[groupKey] ?: @"visible";
        BOOL concealed=![saved isEqualToString:@"visible"];
        NSString *bundle=entry[@"bundle"] ?: @"";
        NSInteger sysID=[entry[@"sysID"] integerValue];
        if(concealed && sysID>=0){
            if([entry[@"placeholder"] boolValue])entry[@"name"]=MBText(self.strings,MBSystemItemNameKey(sysID));
            continue;
        } else if(concealed && bundle.length && runningByBundle[bundle]){
            NSRunningApplication *app=runningByBundle[bundle];
            entry[@"pid"]=@(app.processIdentifier);
            if(app.localizedName.length)entry[@"owner"]=app.localizedName;
            continue;
        }
        [prune addObject:itemKey];
    }
    for(NSString *key in prune){
        NSDictionary *entry=self.agentCache[key];
        NSArray *identity=@[entry[@"id"],entry[@"pid"]];
        [self.liveCapturedKeys removeObject:identity];
        [self.images removeObjectForKey:identity];
        [self.imageURLs removeObjectForKey:identity];
        [self.agentCache removeObjectForKey:key];
    }
    // Reconstruct concealed items from saved layout on restart so the Layout editor & Panel show them immediately.
    NSMutableSet<NSString *> *cachedGroups=[NSMutableSet new];
    for(NSDictionary *entry in self.agentCache.allValues)[cachedGroups addObject:entry[@"groupKey"]];
    [self.sections27 enumerateKeysAndObjectsUsingBlock:^(NSString *groupKey, NSString *section, BOOL *stop) {
        if([section isEqualToString:@"visible"] || [cachedGroups containsObject:groupKey])return;
        if([groupKey hasPrefix:@"app:"]){
            NSString *bundle=[groupKey substringFromIndex:4];
            if(!bundle.length || [bundle isEqualToString:ownBundle])return;
            NSRunningApplication *app=runningByBundle[bundle];
            if(!app)return;
            NSString *prefix=[groupKey stringByAppendingString:@"::"];
            NSString *itemKey=nil;
            for(NSString *saved in self.order27){
                if([saved hasPrefix:prefix]){itemKey=saved;break;}
            }
            if(!itemKey)itemKey=[prefix stringByAppendingString:@"0"];
            NSString *owner=app.localizedName ?: bundle;
            self.agentCache[itemKey]=[@{
                @"id":@(MBHashID(itemKey)),@"pid":@(app.processIdentifier),@"bundle":bundle,
                @"groupKey":groupKey,@"itemKey":itemKey,@"sysID":@(-1),
                @"name":owner,@"owner":owner,@"x":@0,@"y":@0,@"width":@0,@"height":@0,@"placeholder":@YES,
                @"movable":@YES,@"live":@NO
            } mutableCopy];
        } else if([groupKey hasPrefix:@"sys:"]){
            NSInteger sysID=[[groupKey substringFromIndex:4] integerValue];
            if(sysID<0 || sysID>8 || sysID==2 || sysID==8)return;
            NSString *name=MBText(self.strings,MBSystemItemNameKey(sysID));
            self.agentCache[groupKey]=[@{
                @"id":@(MBHashID(groupKey)),@"pid":@0,@"bundle":@"com.apple.MenuBarAgent",
                @"groupKey":groupKey,@"itemKey":groupKey,@"sysID":@(sysID),
                @"name":name,@"owner":controlCenterOwner,@"x":@0,@"y":@0,@"width":@0,@"height":@0,@"placeholder":@YES,
                @"movable":@YES,@"live":@NO
            } mutableCopy];
        }
    }];
    BOOL alwaysEnabled=[self.settings[@"alwaysHidden"] boolValue];
    NSMutableDictionary<NSString *,NSNumber *> *orderRank=[NSMutableDictionary new];
    for(NSUInteger i=0;i<self.order27.count;i++)orderRank[self.order27[i]]=@(i);
    NSArray<NSDictionary *> *sortedEntries=[self.agentCache.allValues sortedArrayUsingComparator:^NSComparisonResult(NSDictionary *a,NSDictionary *b){
        BOOL ma=[a[@"movable"] boolValue], mb=[b[@"movable"] boolValue];
        if(ma!=mb)return ma ? NSOrderedAscending : NSOrderedDescending;
        // Saved panel positions have no authority over the physical menu bar.
        NSNumber *ra=self.sections27[a[@"groupKey"]] ? orderRank[a[@"itemKey"]] : nil;
        NSNumber *rb=self.sections27[b[@"groupKey"]] ? orderRank[b[@"itemKey"]] : nil;
        if(ra && rb && ![ra isEqual:rb])return [ra compare:rb];
        if(ra && !rb)return NSOrderedAscending;
        if(!ra && rb)return NSOrderedDescending;
        NSComparisonResult xc=[a[@"x"] compare:b[@"x"]];
        if(xc!=NSOrderedSame)return xc;
        return [a[@"itemKey"] compare:b[@"itemKey"]];
    }];
    BOOL dark=[self panelIsDark];
    NSMutableArray *items=[NSMutableArray arrayWithCapacity:sortedEntries.count];
    for(NSDictionary *entry in sortedEntries){
        BOOL movable=[entry[@"movable"] boolValue];
        BOOL toggle=[entry[@"toggle"] boolValue];
        NSString *saved=movable && !toggle ? (self.sections27[entry[@"groupKey"]] ?: @"visible") : @"visible";
        NSString *section=(!alwaysEnabled && [saved isEqualToString:@"alwaysHidden"]) ? @"hidden" : saved;
        NSString *bundle=entry[@"bundle"] ?: @"";
        NSRunningApplication *app=bundle.length ? runningByBundle[bundle] : nil;
        if(!entry[@"ownID"])[self ensureFallbackIconForEntry:entry app:app dark:dark];
        NSArray *identity=@[entry[@"id"],entry[@"pid"]];
        [items addObject:@{
            @"id":entry[@"id"],@"pid":entry[@"pid"],@"name":entry[@"name"],@"owner":entry[@"owner"],
            @"section":section,@"image":self.imageURLs[identity] ?: @"",@"own":MBJSONBool(entry[@"ownID"]!=nil),@"toggle":MBJSONBool(toggle),
            @"x":entry[@"x"],@"width":entry[@"width"],@"movable":MBJSONBool(movable)
        }];
    }
    self.fallbackDark=dark;
    return items;
}
- (NSArray *)itemsFromWindows:(NSArray *)windows {
    NSMutableArray *items=[NSMutableArray new];
    // Read boundaries and items from one WindowServer transaction. AppKit frames can lead it by a turn.
    CGFloat hiddenEdge=-CGFLOAT_MAX,alwaysEdge=-CGFLOAT_MAX;
    for(NSDictionary *w in windows) {
        NSInteger wid=[w[(__bridge NSString *)kCGWindowNumber] integerValue];
        if(wid==self.divider.button.window.windowNumber)hiddenEdge=CGRectGetMaxX(MBRect(w));
        if(self.always && wid==self.always.button.window.windowNumber)alwaysEdge=CGRectGetMaxX(MBRect(w));
    }
    NSInteger toggleWindow=self.control.button.window.windowNumber;
    NSSet *boundaries=[NSSet setWithArray:@[@(self.divider.button.window.windowNumber),@(self.always.button.window.windowNumber)]];
    CGFloat screenWidth=0;for(NSScreen *s in NSScreen.screens) screenWidth=MAX(screenWidth,s.frame.size.width);
    NSArray<NSDictionary *> *axExtras=nil;
    for(NSDictionary *w in windows) {
        CGRect r=MBRect(w); NSNumber *wid=w[(__bridge NSString *)kCGWindowNumber];
        if([w[(__bridge NSString *)kCGWindowLayer] integerValue]!=NSStatusWindowLevel || r.size.width<=0 || r.size.width>screenWidth/2 || r.size.height>64 || [boundaries containsObject:wid]) continue;
        CGFloat cocoaY=NSMaxY(NSScreen.screens.firstObject.frame)-CGRectGetMidY(r);
        BOOL atMenuBar=NO;
        for(NSScreen *display in NSScreen.screens)if(fabs(cocoaY-(NSMaxY(display.frame)-r.size.height/2))<4)atMenuBar=YES;
        if(!atMenuBar)continue;
        pid_t pid=[w[(__bridge NSString *)kCGWindowOwnerPID] intValue];
        NSRunningApplication *app=[NSRunningApplication runningApplicationWithProcessIdentifier:pid];
        NSString *rawName=w[(__bridge NSString *)kCGWindowName];
        // WindowServer gives secondary-display replicas an explicitly empty title.
        // A missing title is permission-redacted; keep it, and keep offscreen real items.
        if([rawName isEqualToString:@""])continue;
        if(wid.integerValue==toggleWindow && pid==getpid()){
            [items addObject:@{@"id":wid,@"pid":@(pid),@"name":MBText(self.strings,@"展开或收起隐藏图标"),
                @"owner":@"RockshinOps",@"section":@"visible",@"image":MBControlPNG(),
                @"x":@(r.origin.x),@"width":@(r.size.width),@"movable":@YES,@"own":@YES,@"toggle":@YES}];
            continue;
        }
        NSString *name=rawName;
        if([name hasPrefix:@"RockshinOps.MenuBar."])continue;
        NSString *owner=w[(__bridge NSString *)kCGWindowOwnerName] ?: app.localizedName ?: @"";
        NSString *bundle=app.bundleIdentifier ?: @"";
        if(MBIsMacOS26() && [bundle isEqualToString:@"com.apple.controlcenter"] && (!rawName.length || [rawName hasPrefix:@"Item-"])){
            if(!axExtras)axExtras=MBAXExtrasList();
            for(NSDictionary *ax in axExtras){
                if(fabs([ax[@"x"] doubleValue]-r.origin.x)<=3.0 && fabs([ax[@"y"] doubleValue]-r.origin.y)<=8.0){
                    if([ax[@"owner"] length])owner=ax[@"owner"];
                    if([ax[@"title"] length])name=ax[@"title"];
                    else name=owner;
                    break;
                }
            }
        }
        BOOL controlCenterBento=[bundle isEqualToString:@"com.apple.controlcenter"] && ([rawName isEqualToString:@"BentoBox"] || [rawName hasPrefix:@"BentoBox-"]);
        if(!name.length || [name hasPrefix:@"Item-"] || (controlCenterBento && owner.length)) name=owner;
        NSString *section=@"visible";
        // Boundaries only classify the display containing our controls; other displays stay visible.
        NSScreen *screen=self.divider.button.window.screen;
        BOOL sameDisplay=screen && fabs(cocoaY-(NSMaxY(screen.frame)-r.size.height/2))<4 && CGRectGetMidX(r)<=NSMaxX(screen.frame);
        if(self.control && sameDisplay && CGRectGetMidX(r)<hiddenEdge) section=@"hidden";
        if(self.always && sameDisplay && CGRectGetMidX(r)<alwaysEdge) section=@"alwaysHidden";
        BOOL movable=MBItemMovable(bundle, rawName);
        [items addObject:@{@"id":wid,@"pid":@(pid),@"name":name,@"owner":owner,@"section":section,@"image":self.imageURLs[@[wid,@(pid)]] ?: @"",@"x":@(r.origin.x),@"width":@(r.size.width),@"movable":MBJSONBool(movable)}];
    }
    // WindowServer can omit status windows while switching sections or Spaces.
    // Keep the last successful preview for this manager's lifetime.
    [items sortUsingComparator:^NSComparisonResult(NSDictionary *a,NSDictionary *b){return [a[@"x"] compare:b[@"x"]];}];
    return items;
}
- (void)localize:(NSDictionary *)strings {
    self.strings=strings;
    if(!self.control)return;
    [self updateLengths];
    self.divider.button.toolTip=MBText(strings,@"按住 Command 拖动图标到分区边界左侧以隐藏");
    if(self.panel.presented){
        self.panel.title=MBText(strings,self.searchMode?@"搜索菜单栏图标":@"打开展开栏");
        self.search.placeholderString=MBText(strings,@"搜索菜单栏图标");
        NSArray *items=[self items];
        if(!self.itemListUnavailable)self.panelItems=items;
        [self renderPanel];
    } else self.panelItems=nil;
}
- (NSArray *)itemsForPanel:(NSArray *)items {
    if(self.searchMode)return items;
    return [items filteredArrayUsingPredicate:[NSPredicate predicateWithFormat:@"section == 'hidden'"]];
}
- (CGFloat)panelButtonWidth:(NSDictionary *)item {
    CGFloat width=[item[@"width"] doubleValue];
    // MenuBarAgent only reports a physical slot while a hidden item is revealed.
    // Keep the panel sized to the cached artwork throughout that transition.
    if(MBUsesMenuBarAgent() && ![item[@"own"] boolValue])
        width=self.images[@[item[@"id"],item[@"pid"]]].size.width;
    return MAX(32,MIN(160,width+8));
}
- (void)reconcilePanel:(NSArray *)items {
    if(!self.panel.presented || self.itemListUnavailable || self.panelNotice)return;
    // Visible status text can change every sample without affecting the hidden strip.
    NSArray *previous=[self itemsForPanel:self.panelItems], *current=[self itemsForPanel:items];
    BOOL changed=previous==nil || previous.count!=current.count;
    for(NSUInteger i=0;!changed && i<current.count;i++){
        if(!self.searchMode && [self panelButtonWidth:previous[i]]!=[self panelButtonWidth:current[i]]){changed=YES;break;}
        for(NSString *key in @[@"id",@"pid",@"name",@"owner",@"section"]){
            if(![previous[i][key] isEqual:current[i][key]]){changed=YES;break;}
        }
    }
    if(!changed){
        // Refresh artwork without rebuilding the buttons or losing hover.
        for(MBItemButton *button in self.panelButtons){
            NSImage *image=self.images[@[@(button.tag),@(button.itemPID)]];
            if(image && image!=button.image)button.image=image;
        }
    }
    self.panelItems=items;
    if(changed){
        // A newer layout supersedes an outstanding window read from panel opening.
        self.panel.visibilityRevision++;
        MBItemButton *selected=self.searchMode && self.selectedIndex>=0 && self.selectedIndex<(NSInteger)self.panelButtons.count
            ? self.panelButtons[self.selectedIndex] : nil;
        [self renderPanel];
        if(selected){
            NSUInteger index=[self.panelButtons indexOfObjectPassingTest:^BOOL(MBItemButton *button,NSUInteger i,BOOL *stop){
                return button.tag==selected.tag && button.itemPID==selected.itemPID;
            }];
            [self selectPanelRow:index==NSNotFound ? -1 : (NSInteger)index];
        }
    }
}
- (void)refreshIcons {
    self.lastError=@"";
    [self stateRefreshingIcons:YES];
}
- (void)captureImages:(BOOL)missingOnly {
    [self captureItems:[self items] missingOnly:missingOnly];
}
- (BOOL)canCaptureAgentEntry:(NSDictionary *)entry {
    if(entry[@"ownID"] || ![entry[@"live"] boolValue] || [entry[@"overflowed"] boolValue])return NO;
    // A temporary reveal is for clicking. Keep its existing icon even on a forced refresh.
    NSString *section=self.sections27[entry[@"groupKey"]];
    return !section || [section isEqual:@"visible"] || ![self.imageURLs[@[entry[@"id"],entry[@"pid"]]] length];
}
- (void)captureAgentItems:(NSArray *)items missingOnly:(BOOL)missingOnly {
    if(self.capturing){ if(!missingOnly)self.refreshPending=YES; return; }
    if(self.moving || self.activating)return;
    if(!CGPreflightScreenCaptureAccess())return;
    NSMutableArray<NSDictionary *> *barWindows=[NSMutableArray new];
    for(NSDictionary *w in MBWindows()){
        NSInteger layer=[w[(__bridge NSString *)kCGWindowLayer] integerValue];
        NSString *name=w[(__bridge NSString *)kCGWindowName] ?: @"";
        NSString *owner=w[(__bridge NSString *)kCGWindowOwnerName] ?: @"";
        if(layer==24 && ([owner isEqualToString:@"MenuBarAgent"] || [name isEqualToString:@"Menubar"])){
            NSDictionary *info=@{
                @"wid":w[(__bridge NSString *)kCGWindowNumber],
                @"bounds":[NSValue valueWithRect:MBRect(w)]
            };
            if([owner isEqualToString:@"MenuBarAgent"])[barWindows insertObject:info atIndex:0];
            else [barWindows addObject:info];
        }
    }
    if(!barWindows.count)return;
    NSMutableArray<NSDictionary *> *jobs=[NSMutableArray new];
    for(NSDictionary *item in items){
        NSNumber *wid=item[@"id"], *pid=item[@"pid"];
        for(NSDictionary *entry in self.agentCache.allValues){
            if(![entry[@"id"] isEqual:wid] || ![entry[@"pid"] isEqual:pid])continue;
            if(![self canCaptureAgentEntry:entry])break;
            CGFloat w=[entry[@"width"] doubleValue], h=[entry[@"height"] doubleValue], y=[entry[@"y"] doubleValue];
            if(w<=0 || h<=0)break;
            if(missingOnly && [self.liveCapturedKeys containsObject:@[wid,pid]])break;
            CGRect slotRect=CGRectMake([entry[@"x"] doubleValue],y,w,h);
            NSDictionary *matchedBar=nil;
            CGPoint center=CGPointMake(CGRectGetMidX(slotRect),CGRectGetMidY(slotRect));
            for(NSDictionary *bar in barWindows){
                CGRect b=[bar[@"bounds"] rectValue];
                if(CGRectContainsPoint(b,center)){matchedBar=bar;break;}
            }
            if(!matchedBar && barWindows.count==1 && CGRectIsEmpty([barWindows.firstObject[@"bounds"] rectValue]))
                matchedBar=barWindows.firstObject;
            if(!matchedBar)break;
            CGRect rect=MBAgentCaptureRect(slotRect, [matchedBar[@"bounds"] rectValue]);
            if(!CGRectIsEmpty(rect))[jobs addObject:@{@"entry":entry.copy,@"barWID":matchedBar[@"wid"],@"rect":[NSValue valueWithRect:rect]}];
            break;
        }
    }
    if(!jobs.count)return;
    typedef CGImageRef (*CaptureWindows)(CGRect,CFArrayRef,CGWindowImageOption);
    CaptureWindows capture=(CaptureWindows)dlsym(RTLD_DEFAULT,"CGWindowListCreateImageFromArray");
    if(!capture){self.lastError=MBText(self.strings,@"当前系统不支持菜单栏窗口捕获。");return;}
    self.capturing=YES;
    NSUInteger generation=++self.captureGeneration;
    __block NSInteger remaining=(NSInteger)jobs.count;
    __weak MBManager *weak=self;
    double timeout=MAX(1.0,[self.settings[@"captureTimeoutSeconds"] doubleValue]);
    dispatch_after(dispatch_time(DISPATCH_TIME_NOW,(int64_t)(timeout*NSEC_PER_SEC)),dispatch_get_main_queue(),^{
        MBManager *strong=weak;if(!strong || strong.captureGeneration!=generation)return;
        strong.lastError=MBText(strong.strings,@"部分菜单栏图标捕获超时，可点击刷新重试。");
        [strong finishCapture];
    });
    for(NSDictionary *job in jobs){
        NSDictionary *entry=job[@"entry"];
        CGWindowID barWID=[job[@"barWID"] unsignedIntValue];
        CGRect rect=[job[@"rect"] rectValue];
        NSNumber *wid=entry[@"id"], *pid=entry[@"pid"];
        NSString *itemKey=entry[@"itemKey"];
        dispatch_async(dispatch_get_global_queue(QOS_CLASS_USER_INITIATED,0),^{ @autoreleasepool {
            const void *value=(const void *)(uintptr_t)barWID;
            CFArrayRef ids=CFArrayCreate(NULL,&value,1,NULL);
            CGImageRef img=capture(rect,ids,kCGWindowImageBestResolution);
            CFRelease(ids);
            NSImage *result=nil;
            if(img){
                if(CGImageGetWidth(img)>0 && CGImageGetHeight(img)>0){
                    BOOL fixedSystemItem=MBSystemHost(entry[@"bundle"]) && [entry[@"sysID"] integerValue]<0;
                    CGImageRef cleaned=MBStripMenuBarBackground(img,fixedSystemItem);
                    result=MBCapturedIcon(cleaned ?: img);
                    if(cleaned)CGImageRelease(cleaned);
                }
                CGImageRelease(img);
            }
            NSString *url=MBPNG(result);
            dispatch_async(dispatch_get_main_queue(),^{
                MBManager *strong=weak;if(!strong || strong.captureGeneration!=generation)return;
                NSDictionary *current=strong.agentCache[itemKey];
                NSArray *identity=@[wid,pid];
                BOOL valid=[strong canCaptureAgentEntry:current] && [current[@"pid"] isEqual:pid] &&
                    CGRectEqualToRect(MBAgentRect(current),MBAgentRect(entry));
                if(valid && !url.length)strong.lastError=[MBText(strong.strings,@"无法捕获菜单栏图标：") stringByAppendingString:entry[@"name"]];
                if(valid && url.length)[strong.liveCapturedKeys addObject:identity];
                if(valid && url.length && ![strong.imageURLs[identity] isEqual:url]){
                    strong.images[identity]=result;
                    strong.imageURLs[identity]=url;
                    for(MBItemButton *button in strong.panelButtons)if(button.tag==wid.integerValue && button.itemPID==pid.intValue){button.image=result;if(!strong.searchMode)button.title=@"";button.needsDisplay=YES;}
                    rockshin_menubar_image(wid.unsignedIntValue,pid.intValue,url.UTF8String);
                }
                if(--remaining==0)[strong finishCapture];
            });
        }});
    }
}
- (void)captureItems:(NSArray *)items missingOnly:(BOOL)missingOnly {
    if(MBUsesMenuBarAgent()){[self captureAgentItems:items missingOnly:missingOnly];return;}
    if(self.capturing) { if(!missingOnly)self.refreshPending=YES;return; }
    if(self.moving || self.activating)return;
    if(!CGPreflightScreenCaptureAccess()){[self.captureAttempts removeAllObjects];return;}
    NSMutableDictionary *requested=[NSMutableDictionary new];
    for(NSDictionary *item in items) {
        if([item[@"toggle"] boolValue])continue;
        NSNumber *wid=item[@"id"];
        // Retry unavailable windows when their placement changes, or on explicit refresh.
        // A successful image remains usable while its window is offscreen.
        NSArray *placement=@[item[@"pid"],item[@"x"],item[@"width"],item[@"section"],@(self.expanded),@(self.showingAll)];
        if(missingOnly && ([self.imageURLs[@[wid,item[@"pid"]]] length] || [self.captureAttempts[wid] isEqual:placement]))continue;
        requested[wid]=item;
        self.captureAttempts[wid]=placement;
    }
    if(!requested.count)return;
    // ScreenCaptureKit enumerates offscreen status windows but can stall capturing them.
    // The window-array API retains their backing surfaces (also used by Ice). New SDKs
    // mark it obsolete, so resolve the runtime symbol and fail explicitly if absent.
    typedef CGImageRef (*CaptureWindows)(CGRect,CFArrayRef,CGWindowImageOption);
    CaptureWindows capture=(CaptureWindows)dlsym(RTLD_DEFAULT,"CGWindowListCreateImageFromArray");
    if(!capture){self.lastError=MBText(self.strings,@"当前系统不支持菜单栏窗口捕获。");return;}
    self.capturing=YES;
    NSUInteger generation=++self.captureGeneration;
    __weak MBManager *weak=self;
    dispatch_after(dispatch_time(DISPATCH_TIME_NOW,[self.settings[@"captureTimeoutSeconds"] doubleValue]*NSEC_PER_SEC),dispatch_get_main_queue(),^{
        MBManager *self=weak;
        if(self && self.captureGeneration==generation) {
            self.lastError=MBText(self.strings,@"部分菜单栏图标捕获超时，可点击刷新重试。");
            [self finishCapture];
        }
    });
    __block NSUInteger remaining=requested.count;
    for(NSNumber *wid in requested) {
        NSDictionary *item=requested[wid];
        dispatch_async(dispatch_get_global_queue(QOS_CLASS_USER_INITIATED,0),^{ @autoreleasepool {
            const void *window=(void *)(uintptr_t)wid.unsignedIntValue;
            CFArrayRef windows=CFArrayCreate(NULL,&window,1,NULL);
            CGImageRef image=capture(CGRectNull,windows,kCGWindowImageBoundsIgnoreFraming|kCGWindowImageBestResolution);
            CFRelease(windows);
            NSImage *result=MBCapturedIcon(image);
            if(image)CGImageRelease(image);
            NSString *url=MBPNG(result);
            dispatch_async(dispatch_get_main_queue(),^{
                MBManager *self=weak;if(!self || self.captureGeneration!=generation)return;
                if(url.length) {
                    NSArray *identity=@[wid,item[@"pid"]];
                    self.images[identity]=result;self.imageURLs[identity]=url;
                    for(MBItemButton *button in self.panelButtons)if(button.tag==wid.integerValue && button.itemPID==[item[@"pid"] intValue]){button.image=result;if(!self.searchMode)button.title=@"";button.needsDisplay=YES;}
                    rockshin_menubar_image(wid.unsignedIntValue,[item[@"pid"] intValue],url.UTF8String);
                } else self.lastError=[MBText(self.strings,@"无法捕获菜单栏图标：") stringByAppendingString:item[@"name"]];
                if(--remaining==0)[self finishCapture];
            });
        }});
    }
}
- (void)finishCapture {
    self.captureGeneration++; // Ignore late completions from a timed-out batch.
    self.capturing=NO;
    if(self.refreshPending){self.refreshPending=NO;[self captureImages:NO];}
}
- (void)capturePanelItems {
    if(self.capturing || !self.panel.presented)return;
    [self captureItems:[self itemsForPanel:self.panelItems] missingOnly:NO];
}
- (BOOL)panelIsDark {
    NSAppearance *effective=([self.control.button respondsToSelector:@selector(effectiveAppearance)] ? self.control.button.effectiveAppearance : nil) ?: NSApp.effectiveAppearance;
    return [[effective bestMatchFromAppearancesWithNames:@[NSAppearanceNameAqua,NSAppearanceNameDarkAqua]] isEqualToString:NSAppearanceNameDarkAqua];
}
- (void)updateHoveredButton:(MBItemButton *)button {
    if(self.hoveredButton==button)return;
    MBItemButton *old=self.hoveredButton;
    self.hoveredButton=button;
    if(old){old.hovered=NO;old.needsDisplay=YES;}
    if(button){button.hovered=YES;button.needsDisplay=YES;}
}
- (void)selectPanelRow:(NSInteger)index {
    if(!self.panelButtons.count){self.selectedIndex=-1;return;}
    NSInteger clamped=MAX(-1,MIN(index,(NSInteger)self.panelButtons.count-1));
    self.selectedIndex=clamped;
    for(NSInteger i=0;i<(NSInteger)self.panelButtons.count;i++){
        MBItemButton *button=self.panelButtons[i];
        BOOL active=self.searchMode && i==clamped;
        if(button.selectedRow!=active){button.selectedRow=active;button.needsDisplay=YES;}
    }
    if(self.searchMode && clamped>=0)[self.panelButtons[clamped] scrollRectToVisible:self.panelButtons[clamped].bounds];
}
- (void)showPanel:(BOOL)search {
    if(!self.control) {self.lastError=MBText(self.strings,@"请先启用菜单栏管理");return;}
    BOOL reuse=self.panelItems && self.searchMode==search && !self.panelNotice;
    if(search && self.search.stringValue.length){self.search.stringValue=@"";reuse=NO;}
    if(search)self.selectedIndex=0;
    self.searchMode=search;
    self.panelNotice=nil;
    if(!MBUsesMenuBarAgent() && !CGPreflightScreenCaptureAccess()){
        self.panelNotice=MBText(self.strings,@"展开栏需要屏幕录制权限以显示真实菜单栏图标。");
        self.lastError=self.panelNotice;
        self.panelItems=nil;
        reuse=NO;
    }
    if(!self.panel) {
        self.panel=[[MBPanel alloc] initWithContentRect:NSMakeRect(0,0,600,70) styleMask:NSWindowStyleMaskBorderless|NSWindowStyleMaskNonactivatingPanel backing:NSBackingStoreBuffered defer:NO];
        self.panel.level=NSPopUpMenuWindowLevel;self.panel.collectionBehavior=NSWindowCollectionBehaviorCanJoinAllSpaces|NSWindowCollectionBehaviorFullScreenAuxiliary;
        self.panel.backgroundColor=NSColor.clearColor;self.panel.opaque=NO;self.panel.hasShadow=YES;
        self.panel.hidesOnDeactivate=NO;
        __weak MBManager *weakPanel=self;
        self.panel.onDismiss=^{ [weakPanel syncLocalMotionMonitor]; };
    }
    if(!reuse && !self.panelNotice){
        NSArray *items=[self items];
        if(!self.itemListUnavailable)self.panelItems=items;
    }
    BOOL dark=[self panelIsDark];
    if(reuse && self.panelButtons.count && self.panelButtons.firstObject.darkTheme!=dark)reuse=NO;
    self.panel.appearance=[NSAppearance appearanceNamed:dark?NSAppearanceNameDarkAqua:NSAppearanceNameAqua];
    self.panel.title=MBText(self.strings,search?@"搜索菜单栏图标":@"打开展开栏");
    if(reuse){[self updateHoveredButton:nil];[self positionPanel:self.panel.frame.size];if(search)[self selectPanelRow:0];}
    else [self renderPanel];
    [self.panel present];
    [self syncLocalMotionMonitor];
    if(search) [self.panel makeFirstResponder:self.search];
    [self armRehide];
    if(self.panelNotice)return;
    if(!reuse && !self.itemListUnavailable){[self capturePanelItems];return;}
    // A warm open can paint immediately. A failed cold read gets one fresh snapshot.
    NSUInteger revision=self.panel.visibilityRevision;
    if(MBUsesMenuBarAgent()){
        dispatch_async(dispatch_get_main_queue(),^{
            if(!self.panel.presented || revision!=self.panel.visibilityRevision)return;
            NSArray *fresh=[self agentItems];
            if(self.itemListUnavailable)return;
            [self reconcilePanel:fresh];
            [self capturePanelItems];
        });
        return;
    }
    dispatch_async(dispatch_get_global_queue(QOS_CLASS_USER_INITIATED,0),^{
        NSArray *windows=[self registeredWindows];
        dispatch_async(dispatch_get_main_queue(),^{
            if(!self.panel.presented || revision!=self.panel.visibilityRevision)return;
            self.itemListUnavailable=windows==nil;
            if(!windows)return;
            [self reconcilePanel:[self itemsFromWindows:windows]];
            [self capturePanelItems];
        });
    });
}
- (void)renderPanel {
    BOOL dark=[self panelIsDark];
    self.panel.appearance=[NSAppearance appearanceNamed:dark?NSAppearanceNameDarkAqua:NSAppearanceNameAqua];
    NSString *query=self.searchMode ? (self.search.stringValue ?: @"") : @"";
    NSScreen *screen=self.control.button.window.screen ?: NSScreen.mainScreen;
    NSMutableArray *items=[NSMutableArray new];CGFloat naturalWidth=16;
    for(NSDictionary *item in [self itemsForPanel:self.panelItems]) {
        if([item[@"toggle"] boolValue])continue;
        if(query.length && [item[@"name"] rangeOfString:query options:NSCaseInsensitiveSearch].location==NSNotFound && [item[@"owner"] rangeOfString:query options:NSCaseInsensitiveSearch].location==NSNotFound)continue;
        [items addObject:item];naturalWidth+=[self panelButtonWidth:item]+2;
    }
    NSString *emptyKey=!self.panelItems?@"无法读取系统菜单栏图标列表，请稍后刷新。":(query.length?@"没有匹配图标":@"此分区没有图标");
    NSString *emptyText=self.panelNotice ?: MBText(self.strings,emptyKey);
    if(!items.count)naturalWidth=ceil([emptyText sizeWithAttributes:@{NSFontAttributeName:[NSFont systemFontOfSize:12]}].width)+28;
    CGFloat headerHeight=self.searchMode?48:0;
    CGFloat preferredWidth=self.searchMode ? 360 : MAX(160,naturalWidth);
    CGFloat width=MIN(preferredWidth,screen.visibleFrame.size.width-24);
    CGFloat documentHeight=self.searchMode?MAX(56,items.count*44+14):52;
    CGFloat height=self.searchMode?MIN(documentHeight+headerHeight,MIN(460,screen.visibleFrame.size.height-24)):52;
    CGFloat documentWidth=self.searchMode?width:MAX(width,naturalWidth);
    [self updateHoveredButton:nil];
    NSVisualEffectView *content=[self.panel.contentView isKindOfClass:NSVisualEffectView.class]?(NSVisualEffectView *)self.panel.contentView:[NSVisualEffectView new];
    for(NSView *view in content.subviews.copy)if(view!=self.search)[view removeFromSuperview];
    content.material=dark?NSVisualEffectMaterialHUDWindow:NSVisualEffectMaterialMenu;
    content.blendingMode=NSVisualEffectBlendingModeBehindWindow;content.state=NSVisualEffectStateActive;
    content.wantsLayer=YES;content.layer.cornerRadius=12;content.layer.masksToBounds=YES;
    if(!content.maskImage) {
        // Layer clipping alone does not clip the compositor's behind-window material.
        NSImage *mask=[NSImage imageWithSize:NSMakeSize(25,25) flipped:NO drawingHandler:^BOOL(NSRect rect){
            [NSColor.blackColor setFill];[[NSBezierPath bezierPathWithRoundedRect:rect xRadius:12 yRadius:12] fill];return YES;
        }];
        mask.capInsets=NSEdgeInsetsMake(12,12,12,12);content.maskImage=mask;
    }
    content.layer.borderWidth=1;content.layer.borderColor=(dark?[NSColor colorWithWhite:1 alpha:0.14]:[NSColor colorWithWhite:0 alpha:0.12]).CGColor;
    content.frame=NSMakeRect(0,0,width,height);
    NSView *backdrop=[[NSView alloc] initWithFrame:content.bounds];
    backdrop.wantsLayer=YES;
    backdrop.layer.backgroundColor=(dark?[NSColor colorWithSRGBRed:28/255.0 green:31/255.0 blue:38/255.0 alpha:0.90]:[NSColor colorWithSRGBRed:248/255.0 green:249/255.0 blue:251/255.0 alpha:0.94]).CGColor;
    [content addSubview:backdrop positioned:NSWindowBelow relativeTo:nil];
    NSScrollView *scroll=[[NSScrollView alloc] initWithFrame:NSMakeRect(0,0,width,height-headerHeight)];
    scroll.drawsBackground=NO;scroll.contentView.drawsBackground=NO;scroll.borderType=NSNoBorder;
    scroll.hasVerticalScroller=self.searchMode;scroll.hasHorizontalScroller=!self.searchMode;
    scroll.scrollerStyle=NSScrollerStyleOverlay;scroll.autohidesScrollers=YES;
    NSView *document=[[NSView alloc] initWithFrame:NSMakeRect(0,0,documentWidth,documentHeight)];
    NSMutableArray *buttons=[NSMutableArray new];CGFloat x=8;
    NSInteger selected=MAX(-1,MIN(self.selectedIndex,(NSInteger)items.count-1));
    self.selectedIndex=selected;
    __weak MBManager *weakSelf=self;
    for(NSDictionary *item in items) {
        MBItemButton *button=[MBItemButton new];button.target=self;button.action=@selector(itemClicked:);button.tag=[item[@"id"] integerValue];button.itemPID=[item[@"pid"] intValue];
        button.onHover=^(MBItemButton *target, BOOL entered) {
            MBManager *strong=weakSelf;
            if(!strong)return;
            if(entered)[strong updateHoveredButton:target];
            else if(strong.hoveredButton==target)[strong updateHoveredButton:nil];
        };
        // Both the tracking area and motion hit test use visibleRect, which can span the entire scroll view without clipping.
        button.clipsToBounds=YES;
        button.focusRingType=NSFocusRingTypeNone;
        button.bordered=NO;button.bezelStyle=NSBezelStyleRegularSquare;button.font=[NSFont systemFontOfSize:13];button.imageScaling=NSImageScaleProportionallyDown;
        button.darkTheme=dark;
        button.searchRow=self.searchMode;
        button.selectedRow=self.searchMode && (NSInteger)buttons.count==selected;
        button.itemTitle=item[@"name"] ?: @"";
        button.itemSubtitle=item[@"owner"] ?: @"";
        NSString *sec=item[@"section"];
        button.sectionTag=self.searchMode?MBText(self.strings,[sec isEqual:@"alwaysHidden"]?@"始终隐藏":([sec isEqual:@"hidden"]?@"隐藏":@"可见")):@"";
        NSString *label=[button.itemSubtitle isEqualToString:button.itemTitle]||!button.itemSubtitle.length?button.itemTitle:[NSString stringWithFormat:@"%@ · %@",button.itemSubtitle,button.itemTitle];
        button.toolTip=label;button.accessibilityLabel=label;
        button.image=self.images[@[item[@"id"],item[@"pid"]]] ?: [NSImage imageWithSystemSymbolName:@"app.dashed" accessibilityDescription:item[@"name"]];
        button.title=@"";
        button.imagePosition=NSImageOnly;
        CGFloat bw=self.searchMode?width-16:[self panelButtonWidth:item];
        button.frame=NSMakeRect(self.searchMode?8:x,self.searchMode?documentHeight-7-(buttons.count+1)*44+2:6,bw,self.searchMode?42:40);
        x+=bw+2;[buttons addObject:button];[document addSubview:button];
    }
    self.panelButtons=buttons;
    if(!buttons.count){
        NSTextField *empty=[NSTextField labelWithString:emptyText];
        empty.textColor=dark?[NSColor colorWithWhite:1 alpha:0.65]:[NSColor colorWithWhite:0.15 alpha:0.62];
        empty.font=[NSFont systemFontOfSize:12.5];
        empty.frame=NSMakeRect(16,18,width-32,18);
        [document addSubview:empty];
    }
    scroll.documentView=document;[content addSubview:scroll];
    [document scrollPoint:NSMakePoint(0,self.searchMode?MAX(0,documentHeight-scroll.frame.size.height):0)];
    if(self.searchMode){
        NSView *divider=[[NSView alloc] initWithFrame:NSMakeRect(0,height-headerHeight,width,1)];
        divider.wantsLayer=YES;
        divider.layer.backgroundColor=(dark?[NSColor colorWithWhite:1 alpha:0.10]:[NSColor colorWithWhite:0 alpha:0.08]).CGColor;
        [content addSubview:divider];
        if(!self.search){self.search=[NSSearchField new];self.search.delegate=self;self.search.controlSize=NSControlSizeLarge;}
        self.search.font=[NSFont systemFontOfSize:13];
        self.search.textColor=dark?[NSColor colorWithWhite:1 alpha:0.96]:[NSColor colorWithWhite:0.1 alpha:0.96];
        self.search.placeholderAttributedString=[[NSAttributedString alloc] initWithString:MBText(self.strings,@"搜索菜单栏图标") attributes:@{
            NSFontAttributeName:[NSFont systemFontOfSize:13],
            NSForegroundColorAttributeName:dark?[NSColor colorWithWhite:1 alpha:0.48]:[NSColor colorWithWhite:0.15 alpha:0.46]
        }];
        self.search.frame=NSMakeRect(12,height-38,width-24,28);
        if(self.search.superview!=content)[content addSubview:self.search];
    } else {[self.search removeFromSuperview];self.search=nil;}
    [self positionPanel:NSMakeSize(width,height)];
    if(self.panel.contentView!=content)self.panel.contentView=content;
    if(self.panel.presented)[self updatePanelHoverAtScreenPoint:NSEvent.mouseLocation];
    [self.panel invalidateShadow];
}
- (void)positionPanel:(NSSize)size {
    NSScreen *screen=self.control.button.window.screen ?: NSScreen.mainScreen;
    NSRect anchor=self.control.button.window.frame;
    if(MBUsesMenuBarAgent() && (NSIsEmptyRect(anchor) || !self.control.button.window.screen || anchor.origin.y<NSMaxY(screen.frame)-80)){
        CGFloat barHeight=MAX(NSStatusBar.systemStatusBar.thickness,screen.safeAreaInsets.top);
        CGFloat anchorX=NSEvent.mouseLocation.x;
        for(NSDictionary *entry in self.agentCache.allValues){
            if([entry[@"toggle"] boolValue] && [entry[@"live"] boolValue] && [entry[@"width"] doubleValue]>0){
                anchorX=[entry[@"x"] doubleValue]+[entry[@"width"] doubleValue]/2;
                break;
            }
        }
        anchor=NSMakeRect(anchorX-13,NSMaxY(screen.frame)-barHeight,26,barHeight);
    }
    CGFloat x=MAX(NSMinX(screen.visibleFrame)+12,MIN(NSMidX(anchor)-size.width/2,NSMaxX(screen.visibleFrame)-size.width-12));
    [self.panel setFrame:NSMakeRect(x,NSMinY(anchor)-size.height-5,size.width,size.height) display:NO];
}
- (void)controlTextDidChange:(NSNotification *)note { self.selectedIndex=0;[self renderPanel];[self armRehide]; }
- (BOOL)control:(NSControl *)control textView:(NSTextView *)textView doCommandBySelector:(SEL)commandSelector {
    if(commandSelector==@selector(moveDown:)) {
        if(self.panelButtons.count)[self selectPanelRow:(self.selectedIndex+1)%(NSInteger)self.panelButtons.count];
        [self armRehide];return YES;
    }
    if(commandSelector==@selector(moveUp:)) {
        if(self.panelButtons.count)[self selectPanelRow:self.selectedIndex<=0 ? (NSInteger)self.panelButtons.count-1 : self.selectedIndex-1];
        [self armRehide];return YES;
    }
    if(commandSelector==@selector(insertNewline:)) {
        if(self.selectedIndex>=0 && self.selectedIndex<(NSInteger)self.panelButtons.count)[self itemClicked:self.panelButtons[self.selectedIndex]];
        return YES;
    }
    if(commandSelector==@selector(cancelOperation:)) {
        [self.panel dismiss];return YES;
    }
    return NO;
}
// Only a restart placeholder may acquire a different key. Never guess between siblings.
- (NSDictionary *)liveAgentEntry:(NSDictionary *)original {
    NSDictionary *match=nil;
    if([original[@"placeholder"] boolValue]){
        for(NSDictionary *entry in self.agentCache.allValues){
            if(![entry[@"live"] boolValue] || ![entry[@"groupKey"] isEqual:original[@"groupKey"]])continue;
            if(match)return nil;
            match=entry;
        }
    }else match=self.agentCache[original[@"itemKey"]];
    if(![match[@"live"] boolValue] || ([original[@"pid"] intValue] && ![original[@"pid"] isEqual:match[@"pid"]]))return nil;
    return match;
}
- (void)trackTemporaryButton:(NSDictionary *)entry {
    if(!self.temporaryItem || !entry)return;
    self.temporaryFrame=MBAgentRect(entry);
    NSMutableDictionary *item=self.temporaryItem.mutableCopy;
    item[@"pid"]=entry[@"pid"];
    item[@"itemKey"]=entry[@"itemKey"];
    item[@"id"]=entry[@"id"];
    [item removeObjectForKey:@"placeholder"];
    self.temporaryItem=item;
}
- (pid_t)temporaryWindowOwner {
    pid_t pid=[self.temporaryItem[@"pid"] intValue];
    if(![self.temporaryItem[@"groupKey"] hasPrefix:@"sys:"])return pid;
    // MenuBarAgent hosts the button, but Control Center owns its popover.
    NSRunningApplication *agent=[NSRunningApplication runningApplicationsWithBundleIdentifier:@"com.apple.MenuBarAgent"].firstObject;
    if(pid && pid!=agent.processIdentifier)return pid;
    NSRunningApplication *cc=[NSRunningApplication runningApplicationsWithBundleIdentifier:@"com.apple.controlcenter"].firstObject;
    return cc ? cc.processIdentifier : pid;
}
- (BOOL)temporaryInterfaceVisible {
    if(MBUsesMenuBarAgent() && self.temporaryItem && CGRectIsEmpty(self.temporaryFrame)){
        [self agentItems];
        [self trackTemporaryButton:[self liveAgentEntry:self.temporaryItem]];
    }
    pid_t pid=[self temporaryWindowOwner];
    if(!pid)return NO;
    BOOL active=NSWorkspace.sharedWorkspace.frontmostApplication.processIdentifier==pid;
    for(NSDictionary *w in MBOnscreenWindows()) {
        NSInteger layer=[w[(__bridge NSString *)kCGWindowLayer] integerValue];
        if([w[(__bridge NSString *)kCGWindowOwnerPID] intValue]!=pid
            || layer==NSStatusWindowLevel || [self.temporaryWindows containsObject:w[(__bridge NSString *)kCGWindowNumber]])continue;
        if(layer==NSPopUpMenuWindowLevel)return YES;
        if(![self.temporaryItem[@"pid"] intValue] && layer>NSNormalWindowLevel)return YES;
        // A normal document opened by the app should not pin its icon indefinitely.
        CGRect frame=MBRect(w), anchor=self.temporaryFrame;
        if((active || MBUsesMenuBarAgent()) && !CGRectIsEmpty(anchor) && layer>NSNormalWindowLevel && CGRectGetMaxX(frame)>=CGRectGetMinX(anchor)
            && CGRectGetMinX(frame)<=CGRectGetMaxX(anchor)
            && fabs(CGRectGetMinY(frame)-CGRectGetMaxY(anchor))<=anchor.size.height)return YES;
    }
    return NO;
}
- (NSString *)prepareLayoutChange:(NSDictionary *)settings {
    // Called on the request worker. Only the native gesture runs off the main queue.
    __block BOOL restore=NO;
    NSString *error=MBMain(^id{
        if(!self.temporaryItem || (settings && ![self removesTemporarySection:settings]))return nil;
        if(self.activating || self.moving)return MBText(self.strings,@"正在调整菜单栏图标，请稍后重试。");
        if(NSEvent.pressedMouseButtons)return MBText(self.strings,@"移动菜单栏图标前请松开鼠标。");
        if([self temporaryInterfaceVisible])return MBText(self.strings,@"请先关闭当前图标菜单，再操作其他图标。");
        self.activating=YES;
        restore=YES;
        return nil;
    });
    if(!restore)return error;
    @try {return [self restoreTemporaryItem];}
    @finally {MBMain(^id{self.activating=NO;return nil;});}
}
- (NSString *)restoreTemporaryItem {
    if(MBUsesMenuBarAgent()){
        __block dispatch_group_t pending;
        __block NSUInteger generation=0;
        MBMain(^id{
            if(!self.temporaryItem)return nil;
            [self.revealTimer invalidate];self.revealTimer=nil;
            self.returningTemporary=YES;
            pending=[self syncAssessmentAssertion];
            generation=self.assertionGeneration;
            return nil;
        });
        return [self confirmAssessment:pending generation:generation];
    }
    __block NSString *lookupError=nil;
    NSDictionary *payload=MBMain(^id{
        if(!self.temporaryItem)return nil;
        NSArray *items=[self items];
        BOOL exists=NO,beforeExists=NO;
        for(NSDictionary *item in items) {
            if([item[@"id"] isEqual:self.temporaryItem[@"id"]] && [item[@"pid"] isEqual:self.temporaryItem[@"pid"]])exists=YES;
            if([item[@"id"] isEqual:self.temporaryItem[@"before"]] && [item[@"pid"] isEqual:self.temporaryItem[@"beforePID"]] && [item[@"section"] isEqual:self.temporaryItem[@"section"]])beforeExists=YES;
        }
        if(self.itemListUnavailable){
            lookupError=MBText(self.strings,@"无法读取系统菜单栏图标列表，请稍后刷新。");
            return nil;
        }
        [self.revealTimer invalidate];self.revealTimer=nil;
        NSMutableDictionary *result=self.temporaryItem.mutableCopy;
        if(!beforeExists){result[@"before"]=@0;result[@"beforePID"]=@0;}
        if(!exists || !MBVerifyMove(items,result,!beforeExists,self.strings)){
            self.temporaryItem=nil;self.temporaryWindows=nil;return nil;
        }
        return result;
    });
    if(!payload)return lookupError;
    NSDictionary *result=MBMove(payload);
    return MBMain(^id{
        // A failed return is surfaced and leaves the item visible for manual recovery.
        self.temporaryItem=nil;self.temporaryWindows=nil;
        return [result[@"error"] length]?result[@"error"]:nil;
    });
}
- (void)checkTemporaryItem:(NSTimer *)timer {
    if(self.activating || self.moving || CFAbsoluteTimeGetCurrent()<self.revealDeadline || NSEvent.pressedMouseButtons || [self temporaryInterfaceVisible])return;
    self.activating=YES;
    dispatch_async(dispatch_get_global_queue(QOS_CLASS_USER_INITIATED,0),^{
        NSString *error=[self restoreTemporaryItem];
        MBMain(^id{
            self.activating=NO;
            // Background returns must not interrupt another app or a newly opened menu.
            self.lastError=error ?: @"";
            self.control.button.toolTip=error ?: MBText(self.strings,@"展开或收起隐藏图标");
            return nil;
        });
    });
}
- (NSString *)showAgentItem:(NSNumber *)wid pid:(NSNumber *)pid click:(BOOL)openMenu {
    __block NSString *error=nil;
    __block NSDictionary *entry=nil;
    __block BOOL needsReveal=NO;
    __block BOOL wasExpanded=NO, wasShowingAll=NO;
    __block dispatch_group_t pending;
    __block NSUInteger generation=0;
    MBMain(^id{
        if(!self.control)error=MBText(self.strings,@"请先启用菜单栏管理");
        else if(openMenu && !AXIsProcessTrusted())error=MBText(self.strings,@"需要辅助功能权限以操作菜单栏图标。");
        else if(self.activating || self.moving)error=MBText(self.strings,@"正在调整菜单栏图标，请稍后重试。");
        else if(self.temporaryItem && [self temporaryInterfaceVisible])error=MBText(self.strings,@"请先关闭当前图标菜单，再操作其他图标。");
        if(!error)self.activating=YES;
        return nil;
    });
    if(error)return error;
    @try {
        NSString *restoreError=[self restoreTemporaryItem];
        if(restoreError.length)return restoreError;
        MBMain(^id{
            [self.panel dismiss];
            [self items];
            if(self.itemListUnavailable){error=MBText(self.strings,@"无法读取系统菜单栏图标列表，请稍后刷新。");return nil;}
            for(NSDictionary *cached in self.agentCache.allValues){
                if([cached[@"id"] isEqual:wid] && [cached[@"pid"] isEqual:pid]){entry=cached.copy;break;}
            }
            if(!entry){error=MBText(self.strings,@"此图标已不在当前菜单栏中，请重新选择。");return nil;}
            NSString *groupKey=entry[@"groupKey"];
            NSString *saved=self.sections27[groupKey] ?: @"visible";
            if(!openMenu && ![saved isEqual:@"visible"] && self.expanded){
                wasExpanded=YES;wasShowingAll=self.showingAll;
                [self endExpansion];
            }
            needsReveal=([saved isEqualToString:@"hidden"] && !self.expanded) ||
                ([saved isEqualToString:@"alwaysHidden"] && (!self.expanded || [self.settings[@"alwaysHidden"] boolValue]));
            if(needsReveal){
                self.temporaryFrame=CGRectZero;
                self.temporaryItem=@{@"id":wid,@"pid":pid,@"groupKey":groupKey,@"section":saved,
                    @"itemKey":entry[@"itemKey"],@"placeholder":entry[@"placeholder"] ?: @NO};
                self.temporaryWindows=MBVisibleWindowIDs([self temporaryWindowOwner]);
                pending=[self syncAssessmentAssertion];
                generation=self.assertionGeneration;
            }
            return nil;
        });
        if(error)return error;
        NSString *(^failReveal)(NSString *)=^NSString *(NSString *failure){
            if(!needsReveal)return failure;
            if(wasExpanded)MBMain(^id{[self restoreExpansionShowingAll:wasShowingAll];return nil;});
            NSString *restoreError=[self restoreTemporaryItem];
            if(!restoreError)return failure;
            if(wasExpanded)MBMain(^id{[self collapseAfterFailedRestore];return nil;});
            return [NSString stringWithFormat:@"%@ · %@",failure,restoreError];
        };
        if(needsReveal){
            error=[self confirmAssessment:pending generation:generation];
            if(error){
                MBMain(^id{
                    [self clearTemporary];
                    if(wasExpanded)[self restoreExpansionShowingAll:wasShowingAll];
                    [self syncOwnItems];
                    return nil;
                });
                return error;
            }
            if(AXIsProcessTrusted()){
                error=MBOrderVisible27(self,nil,nil,entry);
                if(error)return failReveal(error);
            }
        }
        if(!openMenu)return nil;
        NSString *ownID=entry[@"ownID"];
        if(ownID.length) {
            __block NSStatusItem *own=nil;
            MBMain(^id{
                for(NSStatusItem *candidate in MBOwnItems())
                    if([candidate.autosaveName isEqualToString:ownID]){own=candidate;break;}
                if(own){
                    if(needsReveal){
                        [self agentItems];
                        [self trackTemporaryButton:[self liveAgentEntry:entry]];
                        if(CGRectIsEmpty(self.temporaryFrame)){
                            NSRect frame=own.button.window.frame;
                            frame.origin.y=NSMaxY(NSScreen.screens.firstObject.frame)-NSMaxY(frame);
                            self.temporaryFrame=frame;
                        }
                    }
                    [own.button performClick:nil];
                }
                return nil;
            });
            if(!own)return failReveal(MBText(self.strings,@"此图标已不在当前菜单栏中，请重新选择。"));
            return nil;
        }
        // Wait briefly for MenuBarAgent to materialize a temporarily revealed item before pressing it.
        CFAbsoluteTime deadline=CFAbsoluteTimeGetCurrent()+(needsReveal ? 0.35 : 0.0);
        NSDictionary *live=nil;
        for(;;){
            live=MBMain(^id{
                [self agentItems];
                if(self.itemListUnavailable)return nil;
                NSDictionary *fresh=[self liveAgentEntry:entry];
                if([fresh[@"overflowed"] boolValue])return nil;
                [self trackTemporaryButton:fresh];
                return fresh.copy;
            });
            if(live || NSThread.isMainThread || CFAbsoluteTimeGetCurrent()>=deadline)break;
            [NSThread sleepForTimeInterval:0.04];
        }
        if(!live)return failReveal(MBText(self.strings,@"此图标已不在当前菜单栏中，请重新选择。"));
        id element=live[@"element"];
        if(element && AXUIElementPerformAction((__bridge AXUIElementRef)element,kAXPressAction)==kAXErrorSuccess){
            return nil;
        }
        CGRect frame=MBAgentRect(live);
        CGPoint point=CGPointMake(CGRectGetMidX(frame),CGRectGetMidY(frame));
        if(!CGRectIsEmpty(frame) && CGRectContainsPoint(MBAgentBarAtPoint(point),point) && !NSEvent.pressedMouseButtons &&
           CGPreflightPostEventAccess() && MBAgentHitMatches(point,[live[@"pid"] intValue],frame)){
            CGEventRef down=CGEventCreateMouseEvent(NULL,kCGEventLeftMouseDown,point,kCGMouseButtonLeft);
            CGEventRef up=CGEventCreateMouseEvent(NULL,kCGEventLeftMouseUp,point,kCGMouseButtonLeft);
            CGEventRef cursor=CGEventCreate(NULL);
            BOOL sent=cursor && down && up;
            if(sent){
                CGPoint previous=CGEventGetLocation(cursor);
                CGEventSetIntegerValueField(down,kCGMouseEventClickState,1);
                CGEventSetIntegerValueField(up,kCGMouseEventClickState,1);
                CGEventPost(kCGHIDEventTap,down);
                CGEventPost(kCGHIDEventTap,up);
                MBRestoreCursor(previous,point);
            }
            if(cursor)CFRelease(cursor);
            if(down)CFRelease(down);
            if(up)CFRelease(up);
            if(sent)return nil;
        }
        return failReveal(MBText(self.strings,@"无法打开此图标，请展开分区后从系统菜单栏点击。"));
    } @finally {
        MBMain(^id{
            self.activating=NO;
            if(self.temporaryItem && !self.returningTemporary && !self.revealTimer){
                self.revealDeadline=CFAbsoluteTimeGetCurrent()+[self.settings[@"temporaryRevealSeconds"] doubleValue];
                self.revealTimer=[NSTimer timerWithTimeInterval:[self.settings[@"revealCheckInterval"] doubleValue] target:self selector:@selector(checkTemporaryItem:) userInfo:nil repeats:YES];
                [NSRunLoop.mainRunLoop addTimer:self.revealTimer forMode:NSDefaultRunLoopMode];
            }
            return nil;
        });
    }
}
- (NSString *)showItem:(NSNumber *)wid pid:(NSNumber *)pid click:(BOOL)openMenu {
    if(MBUsesMenuBarAgent())return [self showAgentItem:wid pid:pid click:openMenu];
    __block NSDictionary *selected=nil,*returnTo=nil;
    __block NSString *error=nil;
    __block CGWindowID boundary=0;
    __block CGRect boundaryFrame=CGRectNull;
    BOOL shown=NO;
    MBMain(^id{
        if(!self.control)error=MBText(self.strings,@"请先启用菜单栏管理");
        else if(!AXIsProcessTrusted())error=MBText(self.strings,@"需要辅助功能权限以操作菜单栏图标。");
        else if(self.activating || self.moving)error=MBText(self.strings,@"正在调整菜单栏图标，请稍后重试。");
        else if(self.temporaryItem && [self temporaryInterfaceVisible])error=MBText(self.strings,@"请先关闭当前图标菜单，再操作其他图标。");
        if(!error)self.activating=YES;
        return nil;
    });
    if(error)return error;
    @try {
        error=[self restoreTemporaryItem];
        if(error)return error;
        MBMain(^id{
            NSArray *items=[self items];
            for(NSUInteger i=0;i<items.count;i++)if([items[i][@"id"] isEqual:wid] && [items[i][@"pid"] isEqual:pid]) {
                selected=items[i];
                if(![selected[@"section"] isEqual:@"visible"]) {
                    NSDictionary *neighbor=i+1<items.count && [items[i+1][@"section"] isEqual:selected[@"section"]]?items[i+1]:nil;
                    returnTo=@{@"id":wid,@"pid":selected[@"pid"],@"section":selected[@"section"],@"before":neighbor[@"id"] ?: @0,@"beforePID":neighbor[@"pid"] ?: @0,@"temporary":@YES};
                }
                break;
            }
            if(!selected){
                if(self.itemListUnavailable)error=MBText(self.strings,@"无法读取系统菜单栏图标列表，请稍后刷新。");
                else if(!openMenu && self.panel.presented){self.panelItems=items;[self renderPanel];}
                else error=MBText(self.strings,@"此图标已不在当前菜单栏中，请重新选择。");
                return nil;
            }
            [self.panel orderOut:nil];
            if(self.expanded || self.showingAll){boundary=(CGWindowID)self.divider.button.window.windowNumber;boundaryFrame=MBWindowFrame(boundary,getpid());}
            [self collapse];
            return nil;
        });
        if(!selected)return error;
        if(boundary)MBWaitForFrameChange(boundary,boundaryFrame);
        if(returnTo) {
            // Only the selected item crosses the divider; all other hidden items stay hidden.
            NSDictionary *result=MBMove(@{@"id":wid,@"pid":selected[@"pid"],@"section":@"visible",@"before":@0,@"temporary":@YES});
            MBMain(^id{self.temporaryItem=returnTo;return nil;});
            if([result[@"error"] length])return result[@"error"];
        }
        __block CGRect frame=CGRectNull;
        __block BOOL visible=NO;
        MBMain(^id{
            for(NSDictionary *w in [self statusWindows]) {
                if([w[(__bridge NSString *)kCGWindowNumber] isEqual:wid] && [w[(__bridge NSString *)kCGWindowOwnerPID] isEqual:pid]) {
                    frame=MBRect(w);break;
                }
            }
            if(CGRectIsNull(frame)){
                error=MBText(self.strings,self.itemListUnavailable?@"无法读取系统菜单栏图标列表，请稍后刷新。":@"此图标已不在当前菜单栏中，请重新选择。");
                return nil;
            }
            CGFloat top=NSMaxY(NSScreen.screens.firstObject.frame);
            NSPoint center=NSMakePoint(CGRectGetMidX(frame),top-CGRectGetMidY(frame));
            for(NSScreen *screen in NSScreen.screens)if(NSPointInRect(center,screen.frame))visible=YES;
            self.temporaryWindows=MBVisibleWindowIDs([selected[@"pid"] intValue]);
            self.temporaryFrame=frame;
            return nil;
        });
        if(error)return error;
        if(CGRectIsEmpty(frame) || !visible)return MBText(self.strings,@"无法打开此图标，请展开分区后从系统菜单栏点击。");
        if(!openMenu){shown=YES;return nil;}
        CGEventSourceRef source=CGEventSourceCreate(kCGEventSourceStateHIDSystemState);
        CGPoint point=CGPointMake(CGRectGetMidX(frame),CGRectGetMidY(frame));
        CGEventRef cursor=CGEventCreate(NULL);CGPoint previous=CGEventGetLocation(cursor);CFRelease(cursor);
        for(int i=0;i<2;i++){
            CGEventRef event=CGEventCreateMouseEvent(source,i==0?kCGEventLeftMouseDown:kCGEventLeftMouseUp,point,kCGMouseButtonLeft);
            CGEventSetIntegerValueField(event,kCGMouseEventClickState,1);CGEventPost(kCGHIDEventTap,event);CFRelease(event);
            [NSThread sleepForTimeInterval:0.08];
        }
        CGWarpMouseCursorPosition(previous);CFRelease(source);
        shown=YES;
        return nil;
    } @finally {
        if(!shown && returnTo) {
            NSString *restoreError=[self restoreTemporaryItem];
            if(restoreError.length)MBMain(^id{self.lastError=restoreError;return nil;});
        }
        MBMain(^id{
            self.activating=NO;
            if(self.temporaryItem && !self.revealTimer) {
                self.revealDeadline=CFAbsoluteTimeGetCurrent()+[self.settings[@"temporaryRevealSeconds"] doubleValue];
                self.revealTimer=[NSTimer timerWithTimeInterval:[self.settings[@"revealCheckInterval"] doubleValue] target:self selector:@selector(checkTemporaryItem:) userInfo:nil repeats:YES];
                // A return inspects windows and may move an icon. Wait for menu tracking to finish.
                [NSRunLoop.mainRunLoop addTimer:self.revealTimer forMode:NSDefaultRunLoopMode];
            }
            return nil;
        });
    }
}
- (void)itemClicked:(MBItemButton *)sender {
    NSNumber *wid=@(sender.tag),*pid=@(sender.itemPID);
    BOOL openMenu=self.searchMode;
    dispatch_async(dispatch_get_global_queue(QOS_CLASS_USER_INITIATED,0),^{
        NSString *error=[self showItem:wid pid:pid click:openMenu];
        dispatch_async(dispatch_get_main_queue(),^{self.lastError=error ?: @"";if(error.length){NSAlert *alert=[NSAlert new];alert.messageText=error;[alert runModal];}});
    });
}
- (void)refreshAppearance {
    for(NSPanel *p in self.overlays)[p orderOut:nil];self.overlays=@[];
    if(!self.control)return;
    BOOL dark=[[NSApp.effectiveAppearance bestMatchFromAppearancesWithNames:@[NSAppearanceNameAqua,NSAppearanceNameDarkAqua]] isEqualToString:NSAppearanceNameDarkAqua];
    NSDictionary *style=self.settings[[self.settings[@"dynamic"] boolValue] && dark?@"dark":@"light"];
    if([style[@"tint"] isEqual:@"none"] && [style[@"shape"] isEqual:@"none"] && ![style[@"border"] boolValue] && ![style[@"shadow"] boolValue])return;
    NSMutableArray *panels=[NSMutableArray new];
    for(NSScreen *s in NSScreen.screens){
        if(NSMaxY(s.visibleFrame)>=NSMaxY(s.frame))continue;
        CGFloat height=MAX(NSStatusBar.systemStatusBar.thickness,s.safeAreaInsets.top);
        NSPanel *panel=[[NSPanel alloc] initWithContentRect:NSMakeRect(s.frame.origin.x,NSMaxY(s.frame)-height,s.frame.size.width,height) styleMask:NSWindowStyleMaskBorderless|NSWindowStyleMaskNonactivatingPanel backing:NSBackingStoreBuffered defer:NO];
        panel.level=NSStatusWindowLevel-1;panel.collectionBehavior=NSWindowCollectionBehaviorCanJoinAllSpaces;panel.ignoresMouseEvents=YES;panel.backgroundColor=NSColor.clearColor;panel.opaque=NO;panel.hasShadow=NO;
        MBAppearanceView *view=[[MBAppearanceView alloc] initWithFrame:NSMakeRect(0,0,s.frame.size.width,height)];view.style=style;panel.contentView=view;[panel orderFrontRegardless];[panels addObject:panel];
    }
    self.overlays=panels;
}
- (NSDictionary *)state { return [self stateRefreshingIcons:NO]; }
- (NSDictionary *)stateRefreshingIcons:(BOOL)refresh {
    if(refresh && self.returningTemporary && !self.activating && !self.moving)
        [self syncAssessmentAssertion];
    NSArray *items=[self items];
    [self reconcilePanel:items];
    if(refresh)[self captureItems:items missingOnly:NO];
    else if(MBUsesMenuBarAgent() && CGPreflightScreenCaptureAccess())[self captureItems:items missingOnly:YES];
    else for(NSDictionary *item in items)if(![item[@"image"] length]){[self captureItems:items missingOnly:YES];break;}
    NSString *errorText=self.itemListUnavailable?MBText(self.strings,@"无法读取系统菜单栏图标列表，请稍后刷新。"):(self.lastError.length ? self.lastError : (self.assertionError ?: @""));
    return @{@"capturing":MBJSONBool(self.capturing),@"supported":@YES,@"accessibility":MBJSONBool(AXIsProcessTrusted()),@"screenRecording":MBJSONBool(CGPreflightScreenCaptureAccess()),@"expanded":MBJSONBool(self.expanded),@"panelVisible":MBJSONBool(self.panel.presented),@"iceRunning":MBJSONBool(MBIceRunning()),@"barDark":MBJSONBool([self panelIsDark]),@"agentLayout":MBJSONBool(MBUsesMenuBarAgent()),@"items":items,@"error":errorText};
}
@end

static MBManager *manager;
static NSDictionary *MBRequest(NSDictionary *request) {
    if(!manager)manager=[MBManager new];
    NSString *action=request[@"action"];id payload=request[@"payload"];
    if([action isEqual:@"localize"]){[manager localize:payload];return @{};}
    if(![action isEqual:@"state"])manager.lastError=@"";
    if([action isEqual:@"apply"]){
        NSString *error=[manager apply:payload];
        return @{@"error":error ?: @"",@"iceRunning":MBJSONBool(error.length && MBIceRunning())};
    }
    if([action isEqual:@"stop"]){[manager stop];return @{};}
    else if([action isEqual:@"own-items"]){if(MBUsesMenuBarAgent())[manager syncOwnItems];return @{};}
    else if([action isEqual:@"permission"]){
        if([payload isEqual:@"accessibility"]){
            AXIsProcessTrustedWithOptions((__bridge CFDictionaryRef)@{(__bridge NSString *)kAXTrustedCheckOptionPrompt:@YES});
            // macOS can retain an enabled entry for an older ad-hoc signature without prompting again.
            NSURL *url=[NSURL URLWithString:@"x-apple.systempreferences:com.apple.preference.security?Privacy_Accessibility"];
            if(![NSWorkspace.sharedWorkspace openURL:url])manager.lastError=MBText(manager.strings,@"无法打开辅助功能设置，请在系统设置的隐私与安全性中打开。");
        }
        else if([payload isEqual:@"screenRecording"]){CGRequestScreenCaptureAccess();}
    }
    else if([action isEqual:@"refresh"])return [manager stateRefreshingIcons:YES];
    else if(![action isEqual:@"state"] && !manager.control)manager.lastError=MBText(manager.strings,@"请先启用菜单栏管理");
    else if([action isEqual:@"toggle"])[manager clicked:nil];
    else if([action isEqual:@"expand"])[manager expand];
    else if([action isEqual:@"collapse"])[manager collapse];
    else if([action isEqual:@"all"]){manager.showingAll=YES;[manager expand];}
    else if([action isEqual:@"panel"])[manager showPanel:NO];
    else if([action isEqual:@"search"])[manager showPanel:YES];
    else if([action isEqual:@"menus"])[manager setMenusHidden:!manager.menusHidden];
    return [manager state];
}
// Run gesture timing off the AppKit thread. Re-resolve the window immediately before sending events.
static CGRect MBWindowFrame(CGWindowID wid, pid_t owner) {
    // IncludingWindow omits offscreen status windows; explicit IDs retain hidden sections.
    const void *value=(const void *)(uintptr_t)wid;
    CFArrayRef ids=CFArrayCreate(NULL,&value,1,NULL);
    NSArray *windows=CFBridgingRelease(CGWindowListCreateDescriptionFromArray(ids));
    CFRelease(ids);
    for(NSDictionary *window in windows)if([window[(__bridge NSString *)kCGWindowNumber] unsignedIntValue]==wid && (!owner || [window[(__bridge NSString *)kCGWindowOwnerPID] intValue]==owner))return MBRect(window);
    return CGRectNull;
}
static BOOL MBWaitForFrameChange(CGWindowID wid, CGRect initial) {
    CFAbsoluteTime deadline=CFAbsoluteTimeGetCurrent()+MBMoveTimeout;
    do {
        CGRect frame=MBWindowFrame(wid,0);
        if(!CGRectIsNull(frame) && !CGRectEqualToRect(frame,initial))return YES;
        [NSThread sleepForTimeInterval:0.004];
    } while(CFAbsoluteTimeGetCurrent()<deadline);
    return NO;
}
static CGEventRef MBMoveEvent(CGEventSourceRef source, CGEventType type, CGPoint point, CGWindowID window, pid_t pid) {
    CGEventRef event=CGEventCreateMouseEvent(source,type,point,kCGMouseButtonLeft);
    if(!event)return NULL;
    CGEventSetFlags(event,type==kCGEventLeftMouseDown?kCGEventFlagMaskCommand:0);
    CGEventSetIntegerValueField(event,kCGEventTargetUnixProcessID,pid);
    CGEventSetIntegerValueField(event,kCGMouseEventWindowUnderMousePointer,window);
    CGEventSetIntegerValueField(event,kCGMouseEventWindowUnderMousePointerThatCanHandleThisEvent,window);
    CGEventSetIntegerValueField(event,(CGEventField)0x33,window);
    return event;
}
static NSString *MBVerifyMove(NSArray *items, NSDictionary *payload, BOOL append, NSDictionary *strings) {
    NSDictionary *moved=nil, *before=nil;
    NSMutableArray *section=[NSMutableArray new];
    for(NSDictionary *item in items) {
        if([item[@"id"] isEqual:payload[@"id"]] && [item[@"pid"] isEqual:payload[@"pid"]])moved=item;
        if([item[@"section"] isEqual:payload[@"section"]])[section addObject:item];
        if([item[@"id"] isEqual:payload[@"before"]] && [item[@"pid"] isEqual:payload[@"beforePID"]])before=item;
    }
    NSString *unconfirmed=MBText(strings,@"当前菜单栏未能确认图标的新位置，请刷新后查看。");
    if(!moved)return unconfirmed;
    if(![moved[@"section"] isEqual:payload[@"section"]])
        return MBText(strings,@"macOS 未将图标移入目标分区，请在菜单栏中按住 Command 拖动。");
    if([payload[@"before"] unsignedIntValue] && (!before || [section indexOfObjectIdenticalTo:before]!=[section indexOfObjectIdenticalTo:moved]+1))
        return unconfirmed;
    if(append) {
        NSUInteger fixedStart=MBTrailingFixedIndex(section);
        if(fixedStart==0 || section[fixedStart-1]!=moved)return unconfirmed;
    }
    return nil;
}
// WindowServer can report the new frame before the icon and its neighbors
// reappear in the registered list. Observe the same gesture until it settles.
static NSString *MBConfirmMove(NSDictionary *payload, BOOL append) {
    CFAbsoluteTime deadline=CFAbsoluteTimeGetCurrent()+MBMoveTimeout;
    for(;;) {
        NSArray *windows=[manager registeredWindows];
        NSString *error=MBMain(^id{
            if(!windows)return MBText(manager.strings,@"无法读取系统菜单栏图标列表，请稍后刷新。");
            return MBVerifyMove([manager itemsFromWindows:windows],payload,append,manager.strings);
        });
        if(!error || NSThread.isMainThread || CFAbsoluteTimeGetCurrent()>=deadline)return error;
        [NSThread sleepForTimeInterval:1.0/60];
    }
}
static BOOL MBAgentHitMatches(CGPoint point, pid_t pid, CGRect frame) {
    AXUIElementRef system=AXUIElementCreateSystemWide(),hit=NULL;
    AXUIElementSetMessagingTimeout(system,0.1);
    AXError error=AXUIElementCopyElementAtPosition(system,point.x,point.y,&hit);
    CFRelease(system);
    if(error!=kAXErrorSuccess || !hit)return NO;
    pid_t owner=0;
    AXUIElementGetPid(hit,&owner);
    CGRect actual=MBAXFrame(hit);
    NSString *role=MBAXString(hit,kAXRoleAttribute);
    BOOL bar=[role isEqual:@"AXMenuBar"];
    id hitElement=CFBridgingRelease(hit);
    if(owner!=pid || !CGRectContainsPoint(frame,point))return NO;
    if(bar){
        if(!CGRectContainsPoint(actual,point))return NO;
    }else{
        if(![role isEqual:@"AXMenuBarItem"] && ![role isEqual:@"AXButton"])return NO;
        if(CGRectContainsPoint(actual,point) && fabs(CGRectGetMidX(actual)-CGRectGetMidX(frame))<1 &&
           fabs(actual.size.width-frame.size.width)<1)return YES;
    }
    // A bar hit or a stale button frame needs a second observation of the same slot.
    for(NSDictionary *slot in MBFilterAndTagAgentSlots(MBScanAgentSlots())){
        if([slot[@"pid"] intValue]==pid && ![slot[@"overflowed"] boolValue] &&
           CGRectEqualToRect(MBAgentRect(slot),frame) &&
           (bar || ([slot[@"element"] isEqual:hitElement] && CGRectEqualToRect([slot[@"bounds"] rectValue],frame))))return YES;
    }
    return NO;
}
#ifndef MB_CUSTOM_AGENT_DRAG
// MenuBarAgent hosts the whole bar in one window. Its AX slots, unlike the
// synthetic IDs in the editor, are valid targets for a real Command drag.
static BOOL MBDragAgentItem(CGRect frame, pid_t pid, CGPoint to) {
    CGPoint from=CGPointMake(CGRectGetMidX(frame),CGRectGetMidY(frame));
    CGRect bar=MBAgentBarAtPoint(from);
    if(!CGRectContainsPoint(bar,from) || !CGRectContainsPoint(bar,to) || fabs(from.y-to.y)>12)return NO;
    if(!CGPreflightPostEventAccess() || !MBAgentHitMatches(from,pid,frame) || NSEvent.pressedMouseButtons)return NO;
    CGEventRef cursor=CGEventCreate(NULL);
    if(!cursor)return NO;
    CGPoint previous=CGEventGetLocation(cursor);
    CFRelease(cursor);
    // Allocate the entire sequence before posting so a down always has an up.
    enum { steps=8 };
    CGEventRef events[steps+2]={0};
    BOOL complete=YES;
    for(int i=0;i<=steps+1;i++){
        CGFloat t=MIN(i,steps)/(CGFloat)steps;
        CGPoint p=CGPointMake(from.x+(to.x-from.x)*t,from.y+(to.y-from.y)*t);
        CGEventType type=i==0?kCGEventLeftMouseDown:(i>steps?kCGEventLeftMouseUp:kCGEventLeftMouseDragged);
        events[i]=CGEventCreateMouseEvent(NULL,type,p,kCGMouseButtonLeft);
        if(!events[i]){complete=NO;break;}
        CGEventSetFlags(events[i],kCGEventFlagMaskCommand);
    }
    if(complete){
        for(int i=0;i<=steps+1;i++){
            CGEventPost(kCGHIDEventTap,events[i]);
            [NSThread sleepForTimeInterval:1.0/60];
        }
        MBRestoreCursor(previous,to);
    }
    for(int i=0;i<=steps+1;i++)if(events[i])CFRelease(events[i]);
    return complete;
}
#endif
static NSDictionary *MBAgentEntry(NSDictionary *item) {
    for(NSDictionary *entry in manager.agentCache.allValues)
        if([entry[@"id"] isEqual:item[@"id"]] && [entry[@"pid"] isEqual:item[@"pid"]])return entry;
    return nil;
}
// The panel is sorted by saved keys. A temporary placement must instead use
// physical positions, even while its own section is still recorded as hidden.
static NSDictionary *MBLeftmostPeer(MBManager *manager, NSDictionary *source) {
    NSDictionary *first=nil;
    for(NSDictionary *entry in manager.agentCache.allValues){
        if(entry==source || ![entry[@"live"] boolValue] || ![entry[@"movable"] boolValue] ||
           [entry[@"overflowed"] boolValue] || CGRectIsEmpty(MBAgentRect(entry)))continue;
        if(!first || [entry[@"x"] doubleValue]<[first[@"x"] doubleValue])first=entry;
    }
    return first;
}
static NSString *MBOrderVisible27(MBManager *manager, NSDictionary *request, NSDictionary *neighbor, NSDictionary *original) {
    BOOL temporary=request==nil;
    BOOL checkStability=!NSThread.isMainThread;
    NSMutableDictionary *payload=request.mutableCopy ?: [NSMutableDictionary new];
    BOOL append=!temporary && ![payload[@"before"] unsignedIntValue], sent=NO;
    __block CGRect lastSource=CGRectNull, lastTarget=CGRectNull;
    CFAbsoluteTime deadline=CFAbsoluteTimeGetCurrent()+MBMoveTimeout;
    for(;;){
        __block CGPoint to;
        __block CGRect sourceFrame;
        __block BOOL drag=NO,waiting=NO;
        NSString *error=MBMain(^id{
            NSArray *items=[manager agentItems];
            if(manager.itemListUnavailable)return MBText(manager.strings,@"无法读取系统菜单栏图标列表，请稍后刷新。");
            NSDictionary *source=[manager liveAgentEntry:sent ? payload : original];
            NSDictionary *target=temporary ? MBLeftmostPeer(manager,source) : MBAgentEntry(neighbor);
            if(!source || (!temporary && ![target[@"live"] boolValue])){
                lastSource=CGRectNull;
                waiting=YES;
                return MBText(manager.strings,@"目标位置已变化，请重新选择。");
            }
            if([source[@"overflowed"] boolValue] || [target[@"overflowed"] boolValue]){
                lastSource=CGRectNull;
                waiting=YES;
                return MBText(manager.strings,@"图标或目标位置被遮挡。请先把其他图标移到「隐藏」，再试一次。");
            }
            sourceFrame=MBAgentRect(source);
            CGRect b=target ? MBAgentRect(target) : CGRectZero;
            // MenuBarAgent can publish a button before its neighbors finish shifting.
            // Require stable endpoints on consecutive frames, never repeat the gesture.
            if(checkStability &&
               (!CGRectEqualToRect(lastSource,sourceFrame) || !CGRectEqualToRect(lastTarget,b))){
                lastSource=sourceFrame;lastTarget=b;waiting=YES;
                return MBText(manager.strings,@"当前菜单栏未能确认图标的新位置，请刷新后查看。");
            }
            payload[@"id"]=source[@"id"];
            payload[@"pid"]=source[@"pid"];
            payload[@"itemKey"]=source[@"itemKey"];
            NSString *positionError=nil;
            if(temporary){
                [manager trackTemporaryButton:source];
                if(target && [target[@"x"] doubleValue]<[source[@"x"] doubleValue])
                    positionError=MBText(manager.strings,@"当前菜单栏未能确认图标的新位置，请刷新后查看。");
            }else positionError=MBVerifyMove(items,payload,append,manager.strings);
            if(sent || !positionError){waiting=sent && positionError;return positionError;}
            if(![source[@"movable"] boolValue] || (!temporary &&
               (manager.sections27[source[@"groupKey"]] || manager.sections27[target[@"groupKey"]])))
                return MBText(manager.strings,@"目标位置已变化，请重新选择。");
            if(NSEvent.pressedMouseButtons)return MBText(manager.strings,@"移动菜单栏图标前请松开鼠标。");
            to=CGPointMake(CGRectGetMinX(b)+(append?0.8:0.2)*b.size.width,CGRectGetMidY(b));
            if(CGRectIsEmpty(sourceFrame) || CGRectIsEmpty(b) || CGRectContainsPoint(sourceFrame,to) ||
               (CGRectIntersectsRect(sourceFrame,b) && CGRectIntersectsRect(MBAgentSlotBounds(source),MBAgentSlotBounds(target))))
                return MBText(manager.strings,@"目标位置已变化，请重新选择。");
            drag=YES;
            return nil;
        });
        if(drag){
            if(!MBDragAgentItem(sourceFrame,[payload[@"pid"] intValue],to))
                return MBText(manager.strings,@"系统未确认移动事件，请检查辅助功能权限后重试。");
            sent=YES;
            lastSource=CGRectNull;
            deadline=CFAbsoluteTimeGetCurrent()+MBMoveTimeout;
        }else{
            if(!waiting || NSThread.isMainThread || CFAbsoluteTimeGetCurrent()>=deadline)return error;
            [NSThread sleepForTimeInterval:1.0/60];
        }
    }
}
static NSDictionary *MBMove27(NSDictionary *payload) {
    CGWindowID wid=[payload[@"id"] unsignedIntValue];
    pid_t pid=[payload[@"pid"] intValue];
    __block NSDictionary *neighbor,*original;
    __block NSString *previousSection;
    __block BOOL wasExpanded=NO, wasShowingAll=NO;
    __block NSMutableArray *order;
    __block dispatch_group_t pending;
    __block NSUInteger generation=0;
    NSDictionary *result=MBMain(^id{
        NSString *error=nil;
        if(!manager.control)error=MBText(manager.strings,@"请先启用菜单栏管理");
        else if(!AXIsProcessTrusted())error=MBText(manager.strings,@"需要辅助功能权限以操作菜单栏图标。");
        else if(MBIceRunning())error=MBText(manager.strings,@"请先退出 Ice，避免两个菜单栏管理器同时运行。");
        else if(manager.activating || manager.moving)error=MBText(manager.strings,@"正在调整菜单栏图标，请稍后重试。");
        else if([payload[@"section"] isEqual:@"alwaysHidden"] && ![manager.settings[@"alwaysHidden"] boolValue])
            error=MBText(manager.strings,@"请先启用始终隐藏分区。");
        if(error){manager.lastError=error;return [manager state];}
        NSArray *items=[manager agentItems];
        if(manager.itemListUnavailable){manager.lastError=MBText(manager.strings,@"无法读取系统菜单栏图标列表，请稍后刷新。");return [manager state];}
        NSDictionary *selected=nil,*before=nil;
        NSString *section=payload[@"section"];
        NSMutableArray *sectionItems=[NSMutableArray new];
        for(NSDictionary *item in items){
            if([item[@"id"] unsignedIntValue]==wid && [item[@"pid"] intValue]==pid)selected=item;
            if(![item[@"section"] isEqual:section])continue;
            if([item[@"id"] isEqual:payload[@"before"]] && [item[@"pid"] isEqual:payload[@"beforePID"]])before=item;
            if([item[@"id"] unsignedIntValue]!=wid)[sectionItems addObject:item];
        }
        error=MBMoveRestriction(selected,section,manager.strings);
        if(error){manager.lastError=error;return [manager state];}
        if([payload[@"before"] unsignedIntValue] && !before)error=MBText(manager.strings,@"目标位置已变化，请重新选择。");
        else if(before && [sectionItems indexOfObjectIdenticalTo:before]>MBTrailingFixedIndex(sectionItems))
            error=MBText(manager.strings,@"无法将图标移动到固定系统图标之后。");
        if(error){manager.lastError=error;return [manager state];}
        NSDictionary *selectedEntry=MBAgentEntry(selected),*beforeEntry=before ? MBAgentEntry(before) : nil;
        if(!selectedEntry){manager.lastError=MBText(manager.strings,@"此图标已不在当前菜单栏中，请重新选择。");return [manager state];}
        NSString *groupKey=selectedEntry[@"groupKey"];
        if(![section isEqual:@"visible"] && [groupKey hasPrefix:@"pid:"]){
            manager.lastError=MBText(manager.strings,@"无法识别图标所属的应用，只能在「可见」区内移动。");
            return [manager state];
        }
        original=selectedEntry.copy;
        previousSection=manager.sections27[groupKey];
        if([section isEqual:@"visible"]){
            NSUInteger fixedStart=MBTrailingFixedIndex(sectionItems);
            neighbor=before;
            if(!neighbor && fixedStart && (!previousSection || [payload[@"atEnd"] boolValue]))neighbor=sectionItems[fixedStart-1];
            if(neighbor && NSEvent.pressedMouseButtons){
                manager.lastError=MBText(manager.strings,@"移动菜单栏图标前请松开鼠标。");
                return [manager state];
            }
            [manager.sections27 removeObjectForKey:groupKey];
        }else{
            NSString *itemKey=original[@"itemKey"];
            manager.sections27[groupKey]=section;
            // Only concealed items use the saved panel order.
            NSMutableArray<NSString *> *keys=[NSMutableArray new];
            for(NSDictionary *item in items){
                NSDictionary *e=MBAgentEntry(item);
                if(![item[@"section"] isEqual:@"visible"] && ![e[@"itemKey"] isEqual:itemKey])[keys addObject:e[@"itemKey"]];
            }
            NSUInteger idx=beforeEntry ? [keys indexOfObject:beforeEntry[@"itemKey"]] : NSNotFound;
            [keys insertObject:itemKey atIndex:idx==NSNotFound ? keys.count : idx];
            order=keys;
        }
        manager.moving=YES;
        [manager.rehideTimer invalidate];
        manager.lastError=@"";
        // Expanded groups can mask a hide or push an endpoint under the system chevron.
        BOOL hiding=![section isEqual:@"visible"] && ![selected[@"section"] isEqual:section];
        BOOL crowded=neighbor && manager.sections27.count &&
            ([original[@"overflowed"] boolValue] || [MBAgentEntry(neighbor)[@"overflowed"] boolValue]);
        BOOL closing=(manager.expanded || manager.showingAll) && (hiding || crowded);
        if(closing){
            wasExpanded=manager.expanded;wasShowingAll=manager.showingAll;
            [manager endExpansion];
        }
        if(original[@"ownID"] && !closing)[manager syncOwnItems];
        else if(closing || ![selected[@"section"] isEqual:section]){
            pending=[manager syncAssessmentAssertion];
            generation=manager.assertionGeneration;
        }
        return nil;
    });
    if(result)return result;

    NSString *error=[manager confirmAssessment:pending generation:generation];
    BOOL accepted=!error;
    if(accepted && neighbor)error=MBOrderVisible27(manager,payload,neighbor,original);
    if(error){
        __block NSUInteger rollback=0;
        MBMain(^id{
            NSString *group=original[@"groupKey"];
            if(previousSection)manager.sections27[group]=previousSection;
            else [manager.sections27 removeObjectForKey:group];
            if(wasExpanded)[manager restoreExpansionShowingAll:wasShowingAll];
            BOOL superseded=generation!=manager.assertionGeneration && !manager.assertionError && manager.control;
            if(generation && (accepted || superseded)){
                pending=[manager syncAssessmentAssertion];
                rollback=manager.assertionGeneration;
            }else [manager syncOwnItems];
            return nil;
        });
        NSString *restoreError=[manager confirmAssessment:pending generation:rollback];
        if(restoreError){
            if(wasExpanded)MBMain(^id{[manager collapseAfterFailedRestore];return nil;});
            error=[NSString stringWithFormat:@"%@ · %@",error,restoreError];
        }
    }
    return MBMain(^id{
        manager.moving=NO;
        if(!error){
            if(order)manager.order27=order;
            [manager saveAgentLayout];
        }
        if(manager.expanded || manager.panel.presented)[manager armRehide];
        manager.lastError=error ?: @"";
        return [manager state];
    });
}
static NSDictionary *MBMove(NSDictionary *payload) {
    if(MBUsesMenuBarAgent())return MBMove27(payload);
    __block NSString *error=nil;
    __block CGPoint target;
    __block CGRect original=CGRectNull;
    __block CGWindowID destination=0;
    __block BOOL append=NO;
    CGWindowID wid=[payload[@"id"] unsignedIntValue];pid_t pid=[payload[@"pid"] intValue];
    MBMain(^id{
        if(!manager.control)error=MBText(manager.strings,@"请先启用菜单栏管理");
        else if(!AXIsProcessTrusted())error=MBText(manager.strings,@"需要辅助功能权限以操作菜单栏图标。");
        else if(MBIceRunning())error=MBText(manager.strings,@"请先退出 Ice，避免两个菜单栏管理器同时运行。");
        else if(![payload[@"temporary"] boolValue] && (manager.activating || manager.temporaryItem))error=MBText(manager.strings,@"正在调整菜单栏图标，请稍后重试。");
        else if(manager.moving || NSEvent.pressedMouseButtons)error=MBText(manager.strings,@"移动菜单栏图标前请松开鼠标。");
        else if([payload[@"section"] isEqual:@"alwaysHidden"] && !manager.always)error=MBText(manager.strings,@"请先启用始终隐藏分区。");
        if(error)return nil;
        NSArray *windows=[manager statusWindows],*items=[manager itemsFromWindows:windows];
        if(manager.itemListUnavailable){error=MBText(manager.strings,@"无法读取系统菜单栏图标列表，请稍后刷新。");return nil;}
        NSDictionary *selected=nil,*before=nil,*last=nil;
        NSString *section=payload[@"section"];
        NSMutableArray *sectionItems=[NSMutableArray new];
        for(NSDictionary *item in items) {
            if([item[@"id"] unsignedIntValue]==wid && [item[@"pid"] intValue]==pid)selected=item;
            if(![item[@"section"] isEqual:section])continue;
            if([item[@"id"] isEqual:payload[@"before"]] && [item[@"pid"] isEqual:payload[@"beforePID"]])before=item;
            if([item[@"id"] unsignedIntValue]!=wid)[sectionItems addObject:item];
        }
        error=MBMoveRestriction(selected,section,manager.strings);
        if(error)return nil;
        if([payload[@"before"] unsignedIntValue] && !before){error=MBText(manager.strings,@"目标位置已变化，请重新选择。");return nil;}
        NSUInteger fixedStart=MBTrailingFixedIndex(sectionItems);
        if(before && [sectionItems indexOfObjectIdenticalTo:before]>fixedStart){error=MBText(manager.strings,@"无法将图标移动到固定系统图标之后。");return nil;}
        if(fixedStart>0)last=sectionItems[fixedStart-1];
        append=!before && last && ([selected[@"section"] isEqual:section] || [payload[@"atEnd"] boolValue]);
        NSDictionary *neighbor=before ?: (append?last:nil);
        destination=neighbor?[neighbor[@"id"] unsignedIntValue]:(CGWindowID)([section isEqual:@"alwaysHidden"]?manager.always.button.window.windowNumber:manager.divider.button.window.windowNumber);
        CGRect destinationFrame=CGRectNull;
        for(NSDictionary *window in windows) {
            CGWindowID number=[window[(__bridge NSString *)kCGWindowNumber] unsignedIntValue];
            if(number==wid)original=MBRect(window);
            if(number==destination)destinationFrame=MBRect(window);
        }
        if(CGRectIsNull(destinationFrame)){error=MBText(manager.strings,@"菜单栏分区边界暂不可用，请稍后重试。");return nil;}
        BOOL right=append || (!neighbor && [section isEqual:@"visible"]);
        target=CGPointMake(right?CGRectGetMaxX(destinationFrame):CGRectGetMinX(destinationFrame),CGRectGetMidY(destinationFrame));
        manager.moving=YES;[manager.rehideTimer invalidate];return nil;
    });
    if(!error) {
        CGEventSourceRef source=CGEventSourceCreate(kCGEventSourceStateHIDSystemState);
        CGEventRef cursor=CGEventCreate(NULL);CGPoint previous=CGEventGetLocation(cursor);CFRelease(cursor);
        CGEventSourceSetLocalEventsSuppressionInterval(source,0);
        CGEventSourceSetLocalEventsFilterDuringSuppressionState(source,kCGEventFilterMaskPermitAllEvents,kCGEventSuppressionStateRemoteMouseDrag);
        CGEventSourceSetLocalEventsFilterDuringSuppressionState(source,kCGEventFilterMaskPermitAllEvents,kCGEventSuppressionStateSuppressionInterval);
        CGEventRef down=MBMoveEvent(source,kCGEventLeftMouseDown,CGPointMake(20000,20000),wid,pid);
        CGEventRef up=MBMoveEvent(source,kCGEventLeftMouseUp,target,destination,pid);
        BOOL received=NO,settled=NO;
        if(down && up) {
            // Do not change the global cursor hide count while routing events to another app.
            @try {
                received=MBDeliverMenuBarEvent(down,pid);
                if(received)MBWaitForFrameChange(wid,original);
                CGRect dragging=MBWindowFrame(wid,pid);
                BOOL released=MBDeliverMenuBarEvent(up,pid);
                received=received && released;
                if(received)settled=MBWaitForFrameChange(wid,dragging);
                if(!received || !settled) {
                    // Always release the drag at its original location after a failed acknowledgement.
                    CGEventRef release=MBMoveEvent(source,kCGEventLeftMouseUp,CGPointMake(CGRectGetMidX(original),CGRectGetMidY(original)),wid,pid);
                    if(release){CGEventPostToPid(pid,release);CGEventPost(kCGSessionEventTap,release);CFRelease(release);}
                }
            } @finally {
                CGWarpMouseCursorPosition(previous);
            }
        }
        if(down)CFRelease(down);if(up)CFRelease(up);if(source)CFRelease(source);
        if(received)error=MBConfirmMove(payload,append);
        MBMain(^id{
            if(!received)error=MBText(manager.strings,@"系统未确认移动事件，请检查辅助功能权限后重试。");
            manager.moving=NO;if(manager.expanded || manager.panel.presented)[manager armRehide];return nil;
        });
    }
    if([payload[@"temporary"] boolValue])return @{@"error":error ?: @""};
    return MBMain(^id{manager.lastError=error ?: @"";return [manager state];});
}
char *rockshin_menubar_request(const char *request) {
    @autoreleasepool {
        NSData *data=[[NSString stringWithUTF8String:request] dataUsingEncoding:NSUTF8StringEncoding];
        NSDictionary *input=[NSJSONSerialization JSONObjectWithData:data options:0 error:nil];
        NSDictionary *result;
        if([input[@"action"] isEqual:@"stop"]) {
            NSString *error=[manager restoreTemporaryItem];
            result=MBMain(^id{NSDictionary *state=MBRequest(input);if(error.length){manager.lastError=error;return [manager state];}return state;});
        }
        else if([input[@"action"] isEqual:@"move"] || [input[@"action"] isEqual:@"apply"]) {
            BOOL move=[input[@"action"] isEqual:@"move"];
            NSString *error=[manager prepareLayoutChange:move?nil:input[@"payload"][@"settings"]];
            if(error.length)result=@{@"error":error};
            else if(move)result=MBMove(input[@"payload"]);
            else result=MBMain(^id{return MBRequest(input);});
        }
        else if([input[@"action"] isEqual:@"activate"]) {
            NSString *error=[manager showItem:input[@"payload"][@"id"] pid:input[@"payload"][@"pid"] click:YES];
            result=MBMain(^id{manager.lastError=error ?: @"";return [manager state];});
        }
        else result=MBMain(^id{return MBRequest(input);});
        NSData *output=[NSJSONSerialization dataWithJSONObject:result options:0 error:nil];
        return strdup([[NSString alloc] initWithData:output encoding:NSUTF8StringEncoding].UTF8String);
    }
}

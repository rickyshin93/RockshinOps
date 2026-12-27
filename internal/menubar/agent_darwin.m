#import "platform_darwin.h"
#import <Carbon/Carbon.h>
#import <objc/message.h>
#import <dlfcn.h>

static const CGFloat MBPanelIconSize = 24.0;

static NSLock *MBElementTableLock(void) {
    static NSLock *lock;
    static dispatch_once_t once;
    dispatch_once(&once, ^{ lock = [NSLock new]; });
    return lock;
}

static NSMutableDictionary<NSNumber *, id> *MBElementByHandle(void) {
    static NSMutableDictionary *dict;
    static dispatch_once_t once;
    dispatch_once(&once, ^{ dict = [NSMutableDictionary new]; });
    return dict;
}

static NSMutableArray<NSDictionary *> *MBPriorElementKeys(void) {
    static NSMutableArray *arr;
    static dispatch_once_t once;
    dispatch_once(&once, ^{ arr = [NSMutableArray new]; });
    return arr;
}

static NSMutableDictionary<NSNumber *, NSNumber *> *MBPinnedElementCounts(void) {
    static NSMutableDictionary *dict;
    static dispatch_once_t once;
    dispatch_once(&once, ^{ dict = [NSMutableDictionary new]; });
    return dict;
}

static NSMutableSet<NSNumber *> *MBRecentElementHandles(void) {
    static NSMutableSet *set;
    static dispatch_once_t once;
    dispatch_once(&once, ^{ set = [NSMutableSet new]; });
    return set;
}

static uint64_t mbNextElementHandle = 1;
static uint64_t mbNextElementKeyID = 1;
static id mbActiveAssessment = nil;
static uint64_t mbFilterGen = 0;
static uint64_t mbActiveGen = 0;
static uint64_t mbOwnGen = 0;

static CGRect MBAgentRectDict(NSDictionary *slot) {
    return CGRectMake([slot[@"x"] doubleValue], [slot[@"y"] doubleValue],
                      [slot[@"width"] doubleValue], [slot[@"height"] doubleValue]);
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

NSImage *MBApplicationIcon(NSRunningApplication *app) {
    if (!app) return nil;
    NSURL *url = app.bundleURL;
    // macOS can put a gray tile behind transparent artwork in NSRunningApplication.icon.
    NSBundle *bundle = url ? [NSBundle bundleWithURL:url] : nil;
    NSString *file = [bundle objectForInfoDictionaryKey:@"CFBundleIconFile"];
    if ([file isKindOfClass:NSString.class] && file.length) {
        NSURL *resource = [bundle URLForResource:file withExtension:file.pathExtension.length ? nil : @"icns"];
        NSImage *original = resource ? [[NSImage alloc] initWithContentsOfURL:resource] : nil;
        if (original.isValid) return original;
    }
    NSImage *icon = app.icon;
    if (icon) return icon;
    if (url.path.length) return [NSWorkspace.sharedWorkspace iconForFile:url.path];
    if (app.bundleIdentifier.length) {
        NSURL *appURL = [NSWorkspace.sharedWorkspace URLForApplicationWithBundleIdentifier:app.bundleIdentifier];
        if (appURL.path.length) return [NSWorkspace.sharedWorkspace iconForFile:appURL.path];
    }
    return nil;
}

// Read the selected keyboard, not the TextInputMenuAgent process hosting its button.
static NSImage *MBInputSourceIcon(void) {
    TISInputSourceRef source = TISCopyCurrentKeyboardInputSource();
    if (!source) return nil;
    NSURL *url = (__bridge NSURL *)TISGetInputSourceProperty(source, kTISPropertyIconImageURL);
    NSString *bundle = (__bridge NSString *)TISGetInputSourceProperty(source, kTISPropertyBundleID);
    CFRelease(source);
    NSImage *image = url.isFileURL ? [[NSImage alloc] initWithContentsOfURL:url.absoluteURL] : nil;
    if (image.isValid) return image;
    if (bundle.length && ![bundle hasPrefix:@"com.apple."]) {
        return MBApplicationIcon([NSRunningApplication runningApplicationsWithBundleIdentifier:bundle].firstObject);
    }
    return nil;
}

// Transparent menu captures and input-source artwork can be unmarked template
// masks. Test premultiplied RGBA before tinting so color and two-tone art survive.
static BOOL MBTintMask(uint8_t *data, size_t w, size_t h, size_t stride, BOOL dark) {
    BOOL black = YES, white = YES;
    for (size_t y = 0; y < h; y++) {
        const uint8_t *p = data + y * stride;
        for (size_t x = 0; x < w; x++, p += 4) {
            if (p[3] < 16) continue;
            int tolerance = p[3] / 10 + 1;
            black &= MAX(p[0], MAX(p[1], p[2])) <= tolerance;
            white &= MIN(p[0], MIN(p[1], p[2])) >= p[3] - tolerance;
            if (!black && !white) return NO;
        }
    }
    for (size_t y = 0; y < h; y++) {
        uint8_t *p = data + y * stride;
        for (size_t x = 0; x < w; x++, p += 4) {
            p[0] = p[1] = p[2] = dark ? p[3] : (20 * p[3] + 127) / 255;
        }
    }
    return YES;
}

static NSImage *MBFallbackIconForEntry(NSRunningApplication *app, NSInteger sysID, NSString *name, BOOL dark) {
    NSImage *source = sysID == 4 ? MBMain(^id { return MBInputSourceIcon(); }) : nil;
    BOOL isTemplate = NO;
    if (!source && sysID >= 0) {
        source = [NSImage imageWithSystemSymbolName:MBSystemItemSymbol(sysID) accessibilityDescription:name];
        isTemplate = source != nil;
    }
    if (!source) source = MBApplicationIcon(app);
    if (!source) return nil;
    const CGFloat side = MBPanelIconSize;
    NSBitmapImageRep *rep = [[NSBitmapImageRep alloc]
        initWithBitmapDataPlanes:NULL pixelsWide:(NSInteger)(side * 2) pixelsHigh:(NSInteger)(side * 2) bitsPerSample:8 samplesPerPixel:4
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
    if (sysID == 4 && !isTemplate) {
        MBTintMask(rep.bitmapData, rep.pixelsWide, rep.pixelsHigh, rep.bytesPerRow, dark);
    }
    NSImage *out = [[NSImage alloc] initWithSize:rep.size];
    [out addRepresentation:rep];
    out.template = NO;
    return out;
}

// Remove the opaque frosted menu bar backdrop from macOS 27 layer-24 MenuBarAgent captures.
CGImageRef MBStripMenuBarBackground(CGImageRef src, BOOL fixedSystemItem, BOOL dark) CF_RETURNS_RETAINED {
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
        CGImageRef result = MBTintMask(buf, w, h, w * 4, dark) ? CGBitmapContextCreateImage(ctx) : NULL;
        CGContextRelease(ctx);
        free(buf);
        return result ?: CGImageRetain(src);
    }

    // R8-P2-06: Combine border row buffers into a single checked allocation so OOM falls back safely.
    double *borderRows = (double *)calloc(w * 6, sizeof(double));
    if (!borderRows) {
        CGContextRelease(ctx);
        free(buf);
        return CGImageRetain(src);
    }
    double *topR = borderRows, *topG = borderRows + w, *topB = borderRows + 2 * w;
    double *botR = borderRows + 3 * w, *botG = borderRows + 4 * w, *botB = borderRows + 5 * w;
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
            if (fixedSystemItem && w <= h && x == 0 && chroma < 10) {
                const uint8_t *right = p + (w - 1) * 4;
                if (abs(p[0] - right[0]) < 10 && abs(p[1] - right[1]) < 10 && abs(p[2] - right[2]) < 10) {
                    firstRow = MIN(firstRow, y);
                    lastRow = y;
                    highlightRows++;
                }
            }
        }
    }
    BOOL isColorful = colorfulCount >= MAX((size_t)6, (w * h) / 400);

    if (isColorful && highlightRows >= h / 4) {
        memset(buf, 0, firstRow * w * 4);
        memset(buf + (lastRow + 1) * w * 4, 0, (h - lastRow - 1) * w * 4);
        for (size_t i = firstRow * w; i < (lastRow + 1) * w; i++) {
            uint8_t *p = buf + i * 4;
            int chroma = MAX(p[0], MAX(p[1], p[2])) - MIN(p[0], MIN(p[1], p[2]));
            double a = chroma < 10 ? 0 : MIN(1.0, chroma / peakChroma);
            for (int k = 0; k < 3; k++) p[k] = (uint8_t)lrint(tint[k] * a);
            p[3] = (uint8_t)lrint(255 * a);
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
                // The captured wallpaper and preview strip may have opposite appearances.
                p[0] = p[1] = p[2] = (uint8_t)lrint((dark ? 255 : 20) * a);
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
                if (!bgMask[topIdx] && MAX(fabs(pt[0] - topR[x]), MAX(fabs(pt[1] - topG[x]), fabs(pt[2] - topB[x]))) <= bgThresh) { bgMask[topIdx] = 1; queue[qTail++] = topIdx; }
                if (!bgMask[botIdx] && MAX(fabs(pb[0] - botR[x]), MAX(fabs(pb[1] - botG[x]), fabs(pb[2] - botB[x]))) <= bgThresh) { bgMask[botIdx] = 1; queue[qTail++] = botIdx; }
            }
            for (size_t y = 1; y + 1 < h; y++) {
                double ty = (double)y * invH, wy = 1.0 - ty;
                size_t lIdx = y * w, rIdx = y * w + (w - 1);
                const uint8_t *pl = &buf[lIdx * 4], *pr = &buf[rIdx * 4];
                double lr = topR[0] * wy + botR[0] * ty, lg = topG[0] * wy + botG[0] * ty, lb = topB[0] * wy + botB[0] * ty;
                double rr = topR[w - 1] * wy + botR[w - 1] * ty, rg = topG[w - 1] * wy + botG[w - 1] * ty, rb = topB[w - 1] * wy + botB[w - 1] * ty;
                if (!bgMask[lIdx] && MAX(fabs(pl[0] - lr), MAX(fabs(pl[1] - lg), fabs(pl[2] - lb))) <= bgThresh) { bgMask[lIdx] = 1; queue[qTail++] = lIdx; }
                if (!bgMask[rIdx] && MAX(fabs(pr[0] - rr), MAX(fabs(pr[1] - rg), fabs(pr[2] - rb))) <= bgThresh) { bgMask[rIdx] = 1; queue[qTail++] = rIdx; }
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
                    double er = topR[nx] * wy + botR[nx] * ty, eg = topG[nx] * wy + botG[nx] * ty, eb = topB[nx] * wy + botB[nx] * ty;
                    const uint8_t *pn = &buf[ni * 4];
                    if (MAX(fabs(pn[0] - er), MAX(fabs(pn[1] - eg), fabs(pn[2] - eb))) <= bgThresh) {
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
                    double er = topR[x] * wy + botR[x] * ty, eg = topG[x] * wy + botG[x] * ty, eb = topB[x] * wy + botB[x] * ty;
                    double d = MAX(fabs(p[0] - er), MAX(fabs(p[1] - eg), fabs(p[2] - eb))) / 255.0;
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
    free(buf);
    free(borderRows);
    return out ?: CGImageRetain(src);
}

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

static id MBApplicationStatusItem(AXUIElementRef app, pid_t pid, CGRect slot) {
    id bar = MBAXCopyAttribute(app, kAXExtrasMenuBarAttribute);
    NSArray *items = MBAXCopyAttribute((__bridge AXUIElementRef)bar, kAXChildrenAttribute);
    CGPoint center = CGPointMake(CGRectGetMidX(slot), CGRectGetMidY(slot));
    for (id item in items) {
        AXUIElementRef child = (__bridge AXUIElementRef)item;
        pid_t owner = 0;
        AXUIElementGetPid(child, &owner);
        if (owner != pid) continue;
        AXUIElementSetMessagingTimeout(child, 0.05);
        NSString *role = MBAXString(child, kAXRoleAttribute);
        if (![role isEqual:@"AXMenuBarItem"] && ![role isEqual:@"AXButton"]) continue;
        if (items.count == 1 || CGRectContainsPoint(MBAXFrame(child), center)) return item;
    }
    return nil;
}

NSArray<NSDictionary *> *MBParseAgentSlots(NSArray *children, pid_t agentPID, NSString *controlCenterOwner) {
    if (![children isKindOfClass:NSArray.class]) return nil;
    NSMutableArray *parsed = [NSMutableArray new];
    for (id slotObj in children) {
        AXUIElementRef slot = (__bridge AXUIElementRef)slotObj;
        AXUIElementSetMessagingTimeout(slot, 0.05);
        CGRect slotFrame = MBAXFrame(slot);
        if (CGRectIsNull(slotFrame) || slotFrame.size.width <= 0 || slotFrame.size.height <= 0 || slotFrame.size.height > 64) continue;
        CGPoint center = CGPointMake(CGRectGetMidX(slotFrame), CGRectGetMidY(slotFrame));
        if (fabs(center.y) > 64 && !CGRectContainsPoint(MBAgentBarAtPoint(center), center)) continue;
        id leafObj = MBUnwrapAgentSlot(slotObj, agentPID, 0);
        AXUIElementRef leaf = (__bridge AXUIElementRef)leafObj;
        pid_t leafPID = 0;
        AXUIElementGetPid(leaf, &leafPID);
        if (leafPID <= 0) leafPID = agentPID;
        AXUIElementSetMessagingTimeout(leaf, 0.05);
        NSString *role = MBAXString(leaf, kAXRoleAttribute) ?: @"";
        if ([role isEqual:@"AXApplication"]) {
            if (leafPID == agentPID) continue;
            leafObj = MBApplicationStatusItem(leaf, leafPID, slotFrame);
            if (!leafObj) continue;
            leaf = (__bridge AXUIElementRef)leafObj;
        }
        NSString *ident = MBAXString(leaf, kAXIdentifierAttribute) ?: @"";
        NSString *desc = MBAXString(leaf, kAXDescriptionAttribute) ?: @"";
        NSString *title = MBAXString(leaf, kAXTitleAttribute) ?: @"";
        CGRect frame = MBAXFrame(leaf);
        if (!CGRectContainsPoint(frame, center) || !CGRectContainsRect(CGRectInset(slotFrame, -1, -1), frame)) {
            frame = slotFrame;
        }
        BOOL hosted = leafPID == agentPID;
        if (hosted && !ident.length && !desc.length && !title.length && ![role isEqual:@"AXMenuBarItem"] && ![role isEqual:@"AXButton"]) continue;
        NSRunningApplication *app = hosted ? nil : [NSRunningApplication runningApplicationWithProcessIdentifier:leafPID];
        NSString *bundle = hosted ? @"com.apple.MenuBarAgent" : (app.bundleIdentifier ?: @"");
        [parsed addObject:@{
            @"pid": @(leafPID), @"bundle": bundle, @"owner": hosted ? controlCenterOwner : (app.localizedName ?: bundle),
            @"identifier": ident, @"title": title, @"desc": desc, @"element": leafObj,
            @"x": @(frame.origin.x), @"y": @(frame.origin.y), @"width": @(frame.size.width), @"height": @(frame.size.height),
            @"bounds": [NSValue valueWithRect:slotFrame],
        }];
    }
    return parsed;
}

NSArray<NSDictionary *> *MBScanAgentSlots(void) {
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
            NSArray *slots = MBParseAgentSlots(MBAXCopyAttribute(win, kAXChildrenAttribute), agentPID, controlCenterOwner);
            if (!bestSlots || slots.count > bestSlots.count) bestSlots = slots;
        }
    }
    if (!bestSlots.count) {
        id bar = MBAXCopyAttribute(agentEl, kAXExtrasMenuBarAttribute);
        if (bar) bestSlots = MBParseAgentSlots(MBAXCopyAttribute((__bridge AXUIElementRef)bar, kAXChildrenAttribute), agentPID, controlCenterOwner) ?: bestSlots;
    }
    CFRelease(agentEl);
    return bestSlots;
}

BOOL MBAgentPointIsBlank(CGPoint point, NSArray *slots) {
    if (!slots.count) return NO;
    for (NSDictionary *slot in slots) {
        if (CGRectContainsPoint(MBAgentRectDict(slot), point) ||
            (slot[@"bounds"] && CGRectContainsPoint([slot[@"bounds"] rectValue], point))) {
            return NO;
        }
    }
    return YES;
}

BOOL MBAgentHitMatches(CGPoint point, pid_t pid, CGRect frame) {
    AXUIElementRef system = AXUIElementCreateSystemWide(), hit = NULL;
    AXUIElementSetMessagingTimeout(system, 0.1);
    AXError error = AXUIElementCopyElementAtPosition(system, point.x, point.y, &hit);
    CFRelease(system);
    if (error != kAXErrorSuccess || !hit) return NO;
    pid_t owner = 0;
    AXUIElementGetPid(hit, &owner);
    CGRect actual = MBAXFrame(hit);
    NSString *role = MBAXString(hit, kAXRoleAttribute);
    BOOL bar = [role isEqual:@"AXMenuBar"];
    id hitElement = CFBridgingRelease(hit);
    if (owner != pid || !CGRectContainsPoint(frame, point)) return NO;
    if (bar) {
        if (!CGRectContainsPoint(actual, point)) return NO;
    } else {
        if (![role isEqual:@"AXMenuBarItem"] && ![role isEqual:@"AXButton"]) return NO;
        if (CGRectContainsPoint(actual, point) && fabs(CGRectGetMidX(actual) - CGRectGetMidX(frame)) < 1 &&
            fabs(actual.size.width - frame.size.width) < 1) {
            return YES;
        }
    }
    for (NSDictionary *slot in MBScanAgentSlots() ?: @[]) {
        if ([slot[@"pid"] intValue] == pid && CGRectEqualToRect(MBAgentRectDict(slot), frame) &&
            (bar || ([slot[@"element"] isEqual:hitElement] && CGRectEqualToRect([slot[@"bounds"] rectValue], frame)))) {
            return YES;
        }
    }
    return NO;
}

static MBAssessmentActivatorFn mbTestActivator = NULL;
static MBAssessmentInvalidatorFn mbTestInvalidator = NULL;

void rockshin_mb_agent_set_test_activator(MBAssessmentActivatorFn activator, MBAssessmentInvalidatorFn invalidator) {
    mbTestActivator = activator;
    mbTestInvalidator = invalidator;
}

static void MBActivateAssessment(NSArray<NSNumber *> *allowedSystemItems, NSArray<NSString *> *allowedBundles, void (^completion)(id assertion, NSError *error)) {
    if (mbTestActivator) {
        NSMutableArray<NSString *> *sysStrs = [NSMutableArray arrayWithCapacity:allowedSystemItems.count];
        for (NSNumber *n in allowedSystemItems) [sysStrs addObject:[n stringValue]];
        mbTestActivator(sysStrs, allowedBundles, ^(id fakeAssertion, NSError *err) {
            if (err) {
                if (fakeAssertion && mbTestInvalidator) mbTestInvalidator(fakeAssertion);
                completion(nil, err);
            } else {
                completion(fakeAssertion, nil);
            }
        });
        return;
    }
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
        loaded = cfgClass && assertClass &&
            [cfgClass instancesRespondToSelector:initSel] &&
            [assertClass instancesRespondToSelector:activateSel] &&
            [assertClass instancesRespondToSelector:invalidateSel];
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
    if (mbTestInvalidator) {
        mbTestInvalidator(assertion);
        return;
    }
    SEL invalidateSel = NSSelectorFromString(@"invalidate");
    if ([assertion respondsToSelector:invalidateSel]) {
        void (*invFn)(id, SEL) = (void (*)(id, SEL))objc_msgSend;
        invFn(assertion, invalidateSel);
    }
}

char *rockshin_mb_agent_scan(void) {
    @autoreleasepool {
        NSArray<NSDictionary *> *rawSlots = AXIsProcessTrusted() ? MBScanAgentSlots() : @[];
        return rawSlots ? MBAgentSnapshotJSON(rawSlots) : NULL;
    }
}

char *MBAgentSnapshotJSON(NSArray<NSDictionary *> *rawSlots) {
    @autoreleasepool {
        NSMutableArray *slotJSON = [NSMutableArray arrayWithCapacity:rawSlots.count];
        NSMutableArray<NSDictionary *> *nextKeys = [NSMutableArray arrayWithCapacity:rawSlots.count];
        NSMutableSet<NSNumber *> *currentHandles = [NSMutableSet setWithCapacity:rawSlots.count];
        NSLock *lock = MBElementTableLock();
        [lock lock];
        NSMutableDictionary<NSNumber *, id> *handles = MBElementByHandle();
        NSMutableDictionary<NSNumber *, NSNumber *> *pinned = MBPinnedElementCounts();
        NSMutableSet<NSNumber *> *prevHandles = MBRecentElementHandles();
        NSArray<NSDictionary *> *priorKeys = MBPriorElementKeys().copy;
        for (NSDictionary *slot in rawSlots) {
            id el = slot[@"element"];
            uint64_t handle = 0;
            NSString *elKey = @"";
            if (el) {
                for (NSDictionary *prev in priorKeys) {
                    if ([prev[@"element"] isEqual:el]) {
                        elKey = prev[@"key"];
                        handle = [prev[@"handle"] unsignedLongLongValue];
                        break;
                    }
                }
                if (handle == 0) {
                    handle = mbNextElementHandle++;
                }
                if (!elKey.length) {
                    elKey = [NSString stringWithFormat:@"el:%llu", mbNextElementKeyID++];
                }
                handles[@(handle)] = el;
                [currentHandles addObject:@(handle)];
                [nextKeys addObject:@{@"element": el, @"key": elKey, @"handle": @(handle)}];
            }
            CGRect r = MBAgentRectDict(slot);
            BOOL hasBounds = slot[@"bounds"] != nil;
            CGRect b = hasBounds ? [slot[@"bounds"] rectValue] : CGRectZero;
            [slotJSON addObject:@{
                @"pid": slot[@"pid"] ?: @0,
                @"bundle": slot[@"bundle"] ?: @"",
                @"owner": slot[@"owner"] ?: @"",
                @"identifier": slot[@"identifier"] ?: @"",
                @"title": slot[@"title"] ?: @"",
                @"desc": slot[@"desc"] ?: @"",
                @"rect": @{@"x": @(r.origin.x), @"y": @(r.origin.y), @"width": @(r.size.width), @"height": @(r.size.height)},
                @"slotBounds": @{@"x": @(b.origin.x), @"y": @(b.origin.y), @"width": @(b.size.width), @"height": @(b.size.height)},
                @"hasSlotBounds": MBJSONBool(hasBounds),
                @"elementHandle": @(handle),
                @"elementKey": elKey,
            }];
        }
        // Keep current-scan handles, previous-scan handles, and any actively pinned handles so
        // concurrent scans never evict an AX handle while PressItem is about to use it.
        NSMutableArray<NSNumber *> *evict = [NSMutableArray new];
        for (NSNumber *hKey in handles) {
            if ([currentHandles containsObject:hKey]) continue;
            if ([prevHandles containsObject:hKey]) continue;
            if ([pinned[hKey] integerValue] > 0) continue;
            [evict addObject:hKey];
        }
        for (NSNumber *hKey in evict) {
            [handles removeObjectForKey:hKey];
        }
        [prevHandles setSet:currentHandles];
        [MBPriorElementKeys() setArray:nextKeys];
        [lock unlock];

        NSDictionary *snap = MBMain(^id {
            MBUIHost *host = [MBUIHost shared];
            BOOL dark = host.panelIsDark;
            TISInputSourceRef source = TISCopyCurrentKeyboardInputSource();
            NSString *sourceID = source ? (__bridge NSString *)TISGetInputSourceProperty(source, kTISPropertyInputSourceID) : nil;
            NSString *sourceName = source ? (__bridge NSString *)TISGetInputSourceProperty(source, kTISPropertyLocalizedName) : nil;
            if (source) CFRelease(source);
            NSMutableArray *ownJSON = [NSMutableArray new];
            NSArray<NSStatusItem *> *metrics = MBOwnItems();
            NSArray<NSStatusItem *> *ownItems = host.control ? [metrics arrayByAddingObject:host.control] : metrics;
            for (NSStatusItem *item in ownItems) {
                BOOL toggle = item == host.control;
                NSStatusBarButton *button = item.button;
                NSRect frame = button.window.frame;
                NSString *imgPNG = @"";
                if (!toggle && button.image) {
                    static NSMapTable<NSImage *, NSString *> *ownPNGCache;
                    static BOOL cachedDark;
                    if (!ownPNGCache || cachedDark != dark) {
                        cachedDark = dark;
                        ownPNGCache = [NSMapTable weakToStrongObjectsMapTable];
                    }
                    imgPNG = [ownPNGCache objectForKey:button.image];
                    if (!imgPNG) {
                        imgPNG = MBPreviewPNG(button.image, button.image.size, dark);
                        if (ownPNGCache.count >= 16) {
                            [ownPNGCache removeAllObjects];
                        }
                        [ownPNGCache setObject:imgPNG forKey:button.image];
                    }
                }
                [ownJSON addObject:@{
                    @"autosaveName": item.autosaveName ?: @"",
                    @"toolTip": button.toolTip ?: @"",
                    @"frame": @{@"x": @(frame.origin.x), @"y": @(frame.origin.y), @"width": @(frame.size.width), @"height": @(frame.size.height)},
                    @"visible": MBJSONBool(item.visible),
                    @"toggle": MBJSONBool(toggle),
                    @"imagePNG": imgPNG,
                }];
            }

            NSMutableArray *appsJSON = [NSMutableArray new];
            for (NSRunningApplication *app in NSWorkspace.sharedWorkspace.runningApplications) {
                if (!app.bundleIdentifier.length) continue;
                [appsJSON addObject:@{
                    @"pid": @(app.processIdentifier),
                    @"bundleID": app.bundleIdentifier,
                    @"localizedName": app.localizedName ?: @"",
                }];
            }

            NSRunningApplication *ccApp = [NSRunningApplication runningApplicationsWithBundleIdentifier:@"com.apple.controlcenter"].firstObject;
            NSWindow *controlWin = host.control.button.window;
            return @{
                @"slots": slotJSON,
                @"ownItems": ownJSON,
                @"runningApps": appsJSON,
                @"ownPID": @(getpid()),
                @"ownBundleID": NSBundle.mainBundle.bundleIdentifier ?: @"",
                @"controlX": @(controlWin ? controlWin.frame.origin.x : -10000.0),
                @"hasControlWindow": MBJSONBool(controlWin != nil),
                @"controlCenterOwner": ccApp.localizedName ?: @"",
                @"barDark": MBJSONBool(dark),
                @"inputSourceID": sourceID ?: @"",
                @"inputSourceName": sourceName ?: @"",
            };
        });
        return MBJSONCString(snap);
    }
}

char *rockshin_mb_agent_bar_windows(void) {
    @autoreleasepool {
        NSMutableArray *barWindows = [NSMutableArray new];
        for (NSDictionary *w in MBWindows()) {
            NSInteger layer = [w[(__bridge NSString *)kCGWindowLayer] integerValue];
            NSString *name = w[(__bridge NSString *)kCGWindowName] ?: @"";
            NSString *owner = w[(__bridge NSString *)kCGWindowOwnerName] ?: @"";
            if (layer == 24 && ([owner isEqualToString:@"MenuBarAgent"] || [name isEqualToString:@"Menubar"])) {
                CGRect r = MBRect(w);
                NSDictionary *info = @{
                    @"wid": w[(__bridge NSString *)kCGWindowNumber] ?: @0,
                    @"bounds": @{@"x": @(r.origin.x), @"y": @(r.origin.y), @"width": @(r.size.width), @"height": @(r.size.height)},
                };
                if ([owner isEqualToString:@"MenuBarAgent"]) [barWindows insertObject:info atIndex:0];
                else [barWindows addObject:info];
            }
        }
        return MBJSONCString(barWindows);
    }
}

char *rockshin_mb_agent_own_names(void) {
    @autoreleasepool {
        NSArray<NSString *> *names = MBMain(^id {
            NSMutableArray<NSString *> *out = [NSMutableArray new];
            for (NSStatusItem *item in MBOwnItems()) {
                if (item.autosaveName.length) {
                    [out addObject:item.autosaveName];
                }
            }
            return out;
        });
        return MBJSONCString(names ?: @[]);
    }
}

void rockshin_mb_agent_sync_own(const char *jsonVisibility, uint64_t generation) {
    @autoreleasepool {
        NSDictionary *vis = MBParseJSONCString(jsonVisibility);
        if (![vis isKindOfClass:NSDictionary.class]) return;
        MBMain(^id {
            if (![MBUIHost shared].control || generation < mbOwnGen) return nil;
            mbOwnGen = generation;
            for (NSStatusItem *item in MBOwnItems()) {
                if (![item.button.accessibilityIdentifier isEqual:item.autosaveName]) {
                    item.button.accessibilityIdentifier = item.autosaveName;
                }
                NSNumber *show = vis[item.autosaveName];
                if (show && item.visible != show.boolValue) {
                    item.visible = show.boolValue;
                }
            }
            return nil;
        });
    }
}

void rockshin_mb_agent_restore_own(uint64_t generation) {
    @autoreleasepool {
        MBMain(^id {
            if (generation < mbOwnGen && [MBUIHost shared].control) return nil;
            if (generation > mbOwnGen) mbOwnGen = generation;
            for (NSStatusItem *item in MBOwnItems()) {
                if (!item.visible) {
                    item.visible = YES;
                }
            }
            return nil;
        });
    }
}

int rockshin_mb_agent_apply_assessment(const char *jsonPlan, uint64_t generation, double timeoutSec, int wait) {
    @autoreleasepool {
        NSDictionary *plan = MBParseJSONCString(jsonPlan);
        if (![plan isKindOfClass:NSDictionary.class]) return 0;
        NSArray<NSNumber *> *allowedSystem = plan[@"allowedSystem"] ?: @[];
        NSArray<NSString *> *allowedBundles = plan[@"allowedBundles"] ?: @[];
        BOOL asyncMode = NSThread.isMainThread || !wait;

        if (asyncMode) {
            NSNumber *started = MBMain(^id {
                if (![MBUIHost shared].control || generation <= mbFilterGen) return @NO;
                mbFilterGen = generation;
                mbActiveGen = generation;
                MBActivateAssessment(allowedSystem, allowedBundles, ^(id assertion, NSError *err) {
                    dispatch_async(dispatch_get_main_queue(), ^{
                        if (mbActiveGen != generation || ![MBUIHost shared].control) {
                            if (assertion) MBInvalidateAssessment(assertion);
                            return;
                        }
                        if (err || !assertion) {
                            if (assertion) MBInvalidateAssessment(assertion);
                            mbActiveGen = 0;
                            rockshin_menubar_assessment_result(generation, 0);
                            return;
                        }
                        id old = mbActiveAssessment;
                        mbActiveAssessment = assertion;
                        if (old) MBInvalidateAssessment(old);
                        rockshin_menubar_assessment_result(generation, 1);
                    });
                });
                return @YES;
            });
            return started.boolValue ? 1 : 0;
        }

        dispatch_group_t pending = dispatch_group_create();
        dispatch_group_enter(pending);
        __block BOOL finalized = NO;
        __block BOOL accepted = NO;
        __block BOOL groupLeft = NO;
        NSNumber *started = MBMain(^id {
            if (![MBUIHost shared].control || generation <= mbFilterGen) {
                finalized = YES;
                groupLeft = YES;
                dispatch_group_leave(pending);
                return @NO;
            }
            mbFilterGen = generation;
            mbActiveGen = generation;
            MBActivateAssessment(allowedSystem, allowedBundles, ^(id assertion, NSError *err) {
                dispatch_async(dispatch_get_main_queue(), ^{
                    if (finalized || mbActiveGen != generation || ![MBUIHost shared].control) {
                        if (assertion) MBInvalidateAssessment(assertion);
                        if (!finalized) {
                            finalized = YES;
                            accepted = NO;
                        }
                    } else if (err || !assertion) {
                        if (assertion) MBInvalidateAssessment(assertion);
                        finalized = YES;
                        mbActiveGen = 0;
                        accepted = NO;
                    } else {
                        id old = mbActiveAssessment;
                        mbActiveAssessment = assertion;
                        if (old) MBInvalidateAssessment(old);
                        finalized = YES;
                        accepted = YES;
                    }
                    if (!groupLeft) {
                        groupLeft = YES;
                        dispatch_group_leave(pending);
                    }
                });
            });
            return @YES;
        });
        if (!started.boolValue) return 0;
        dispatch_group_wait(pending, dispatch_time(DISPATCH_TIME_NOW, (int64_t)(timeoutSec * NSEC_PER_SEC)));
        NSNumber *result = MBMain(^id {
            if (!finalized) {
                finalized = YES;
                accepted = NO;
                if (mbActiveGen == generation) {
                    mbActiveGen = 0;
                }
                if (!groupLeft) {
                    groupLeft = YES;
                    dispatch_group_leave(pending);
                }
            }
            return @(accepted);
        });
        return result.boolValue ? 1 : 0;
    }
}

void rockshin_mb_agent_clear_assessment(uint64_t generation) {
    @autoreleasepool {
        MBMain(^id {
            if (generation < mbFilterGen) return nil;
            mbFilterGen = generation;
            mbActiveGen = 0;
            if (mbActiveAssessment) {
                MBInvalidateAssessment(mbActiveAssessment);
                mbActiveAssessment = nil;
            }
            return nil;
        });
    }
}

BOOL MBRunAgentDragSequence(CGPoint from, CGPoint to, CGPoint previous, uint64_t lifecycleGen, BOOL sleepBetweenSteps) {
    if (!MBBeginInputOp(lifecycleGen)) return NO;
    enum { steps = 8 };
    CGEventRef events[steps + 2] = {0};
    CGPoint points[steps + 2];
    BOOL complete = YES;
    for (int i = 0; i <= steps + 1; i++) {
        CGFloat t = MIN(i, steps) / (CGFloat)steps;
        points[i] = CGPointMake(from.x + (to.x - from.x) * t, from.y + (to.y - from.y) * t);
        CGEventType type = i == 0 ? kCGEventLeftMouseDown : (i > steps ? kCGEventLeftMouseUp : kCGEventLeftMouseDragged);
        events[i] = CGEventCreateMouseEvent(NULL, type, points[i], kCGMouseButtonLeft);
        if (!events[i]) { complete = NO; break; }
        CGEventSetFlags(events[i], kCGEventFlagMaskCommand);
    }
    BOOL mouseDownSent = NO;
    CGPoint lastPoint = from;
    if (complete) {
        for (int i = 0; i <= steps + 1; i++) {
            if (!MBPostHIDEventIfAllowed(lifecycleGen, events[i])) {
                complete = NO;
                break;
            }
            if (i == 0) mouseDownSent = YES;
            lastPoint = points[i];
            if (sleepBetweenSteps && i <= steps) {
                [NSThread sleepForTimeInterval:1.0 / 60];
            }
        }
    }
    if (complete) {
        MBRestoreCursorIfAllowed(lifecycleGen, previous, to);
    } else if (mouseDownSent) {
        // R6-P1-01 & R8-P2-07: Lifecycle stopped mid-drag after MouseDown; reuse the pre-allocated
        // MouseUp event (events[steps + 1]) relocated to lastPoint so compensation never needs a
        // post-Down allocation, stop dragging immediately, and do NOT warp cursor.
        CGEventRef release = events[steps + 1];
        CGEventSetLocation(release, lastPoint);
        CGEventSetFlags(release, kCGEventFlagMaskCommand);
        MBPostCompensatingHIDRelease(release);
    }
    for (int i = 0; i <= steps + 1; i++) if (events[i]) CFRelease(events[i]);
    MBEndInputOp();
    return complete;
}

int rockshin_mb_agent_drag(double x, double y, double w, double h, int pid, double toX, double toY, uint64_t lifecycleGen) {
    @autoreleasepool {
        if (!MBInputAllowed(lifecycleGen)) return 0;
        CGRect frame = CGRectMake(x, y, w, h);
        CGPoint to = CGPointMake(toX, toY);
        CGPoint from = CGPointMake(CGRectGetMidX(frame), CGRectGetMidY(frame));
        CGRect bar = MBAgentBarAtPoint(from);
        if (!CGRectContainsPoint(bar, from) || !CGRectContainsPoint(bar, to) || fabs(from.y - to.y) > 12) return 0;
        if (!CGPreflightPostEventAccess() || !MBAgentHitMatches(from, (pid_t)pid, frame) || NSEvent.pressedMouseButtons) return 0;
        if (!MBInputAllowed(lifecycleGen)) return 0;
        CGEventRef cursor = CGEventCreate(NULL);
        if (!cursor) return 0;
        CGPoint previous = CGEventGetLocation(cursor);
        CFRelease(cursor);
        return MBRunAgentDragSequence(from, to, previous, lifecycleGen, !MBTestInputSinkActive()) ? 1 : 0;
    }
}

int rockshin_mb_agent_pin_handle(uint64_t handle) {
    @autoreleasepool {
        if (handle == 0) return 0;
        NSLock *lock = MBElementTableLock();
        [lock lock];
        NSNumber *hKey = @(handle);
        BOOL ok = MBElementByHandle()[hKey] != nil;
        if (ok) {
            NSMutableDictionary<NSNumber *, NSNumber *> *pinned = MBPinnedElementCounts();
            pinned[hKey] = @([pinned[hKey] integerValue] + 1);
        }
        [lock unlock];
        return ok ? 1 : 0;
    }
}

void rockshin_mb_agent_unpin_handle(uint64_t handle) {
    @autoreleasepool {
        if (handle == 0) return;
        NSLock *lock = MBElementTableLock();
        [lock lock];
        NSNumber *hKey = @(handle);
        NSMutableDictionary<NSNumber *, NSNumber *> *pinned = MBPinnedElementCounts();
        NSInteger nextCount = [pinned[hKey] integerValue] - 1;
        if (nextCount > 0) {
            pinned[hKey] = @(nextCount);
        } else {
            [pinned removeObjectForKey:hKey];
        }
        [lock unlock];
    }
}

int rockshin_mb_agent_press(uint64_t handle, double x, double y, double w, double h, int pid, uint64_t lifecycleGen) {
    @autoreleasepool {
        if (!MBInputAllowed(lifecycleGen)) return 0;
        MBTestAXPressFn testPressHook = MBGetTestAXPressHook();
        if (testPressHook != NULL && handle != 0) {
            if (!MBBeginInputOp(lifecycleGen)) return 0;
            BOOL hookPressed = testPressHook(handle);
            MBEndInputOp();
            return hookPressed ? 1 : 0;
        }
        id element = nil;
        NSNumber *hKey = handle != 0 ? @(handle) : nil;
        if (hKey) {
            NSLock *lock = MBElementTableLock();
            [lock lock];
            element = MBElementByHandle()[hKey];
            if (element) {
                NSMutableDictionary<NSNumber *, NSNumber *> *pinned = MBPinnedElementCounts();
                pinned[hKey] = @([pinned[hKey] integerValue] + 1);
            }
            [lock unlock];
        }
        BOOL pressed = NO;
        if (element) {
            // R8-P1-02: Atomic revocable/waitable admission barrier around AXUIElementPerformAction.
            if (MBBeginInputOp(lifecycleGen)) {
                AXUIElementRef axRef = (__bridge AXUIElementRef)element;
                AXUIElementSetMessagingTimeout(axRef, 0.5f);
                pressed = AXUIElementPerformAction(axRef, kAXPressAction) == kAXErrorSuccess;
                MBEndInputOp();
            }
            NSLock *lock = MBElementTableLock();
            [lock lock];
            NSMutableDictionary<NSNumber *, NSNumber *> *pinned = MBPinnedElementCounts();
            NSInteger nextCount = [pinned[hKey] integerValue] - 1;
            if (nextCount > 0) {
                pinned[hKey] = @(nextCount);
            } else {
                [pinned removeObjectForKey:hKey];
            }
            [lock unlock];
        }
        if (pressed) {
            return 1;
        }
        if (!MBInputAllowed(lifecycleGen)) return 0;
        CGRect frame = CGRectMake(x, y, w, h);
        CGPoint point = CGPointMake(CGRectGetMidX(frame), CGRectGetMidY(frame));
        if (!CGRectIsEmpty(frame) && CGRectContainsPoint(MBAgentBarAtPoint(point), point) && !NSEvent.pressedMouseButtons &&
            CGPreflightPostEventAccess() && MBAgentHitMatches(point, (pid_t)pid, frame) && MBBeginInputOp(lifecycleGen)) {
            CGEventRef down = CGEventCreateMouseEvent(NULL, kCGEventLeftMouseDown, point, kCGMouseButtonLeft);
            CGEventRef up = CGEventCreateMouseEvent(NULL, kCGEventLeftMouseUp, point, kCGMouseButtonLeft);
            CGEventRef cursor = CGEventCreate(NULL);
            BOOL sent = cursor && down && up && MBInputAllowed(lifecycleGen);
            if (sent) {
                CGPoint previous = CGEventGetLocation(cursor);
                CGEventSetIntegerValueField(down, kCGMouseEventClickState, 1);
                CGEventSetIntegerValueField(up, kCGMouseEventClickState, 1);
                if (MBPostHIDEventIfAllowed(lifecycleGen, down)) {
                    if (MBPostHIDEventIfAllowed(lifecycleGen, up)) {
                        MBRestoreCursorIfAllowed(lifecycleGen, previous, point);
                    } else {
                        MBPostCompensatingHIDRelease(up);
                        sent = NO;
                    }
                } else {
                    sent = NO;
                }
            }
            if (cursor) CFRelease(cursor);
            if (down) CFRelease(down);
            if (up) CFRelease(up);
            MBEndInputOp();
            if (sent) return 1;
        }
        return 0;
    }
}

int rockshin_mb_agent_click_own(const char *autosaveName, double *x, double *y, double *w, double *h, uint64_t lifecycleGen) {
    @autoreleasepool {
        if (!MBInputAllowed(lifecycleGen)) return 0;
        NSString *name = [NSString stringWithUTF8String:autosaveName ?: ""];
        NSDictionary *res = MBMain(^id {
            if (!MBInputAllowed(lifecycleGen)) return nil;
            for (NSStatusItem *candidate in MBOwnItems()) {
                if ([candidate.autosaveName isEqualToString:name]) {
                    NSRect frame = candidate.button.window.frame;
                    if (NSScreen.screens.count) {
                        frame.origin.y = NSMaxY(NSScreen.screens.firstObject.frame) - NSMaxY(frame);
                    }
                    [candidate.button performClick:nil];
                    return @{@"x": @(frame.origin.x), @"y": @(frame.origin.y), @"w": @(frame.size.width), @"h": @(frame.size.height)};
                }
            }
            return nil;
        });
        if (!res) return 0;
        *x = [res[@"x"] doubleValue]; *y = [res[@"y"] doubleValue]; *w = [res[@"w"] doubleValue]; *h = [res[@"h"] doubleValue];
        return 1;
    }
}

int rockshin_mb_agent_control_center_pid(void) {
    @autoreleasepool {
        NSRunningApplication *cc = [NSRunningApplication runningApplicationsWithBundleIdentifier:@"com.apple.controlcenter"].firstObject;
        return cc ? cc.processIdentifier : 0;
    }
}

int rockshin_mb_agent_pid(void) {
    @autoreleasepool {
        NSRunningApplication *agent = [NSRunningApplication runningApplicationsWithBundleIdentifier:@"com.apple.MenuBarAgent"].firstObject;
        return agent ? agent.processIdentifier : 0;
    }
}

char *rockshin_mb_agent_fallback_icon(unsigned int wid, int pid, const char *bundleCStr, int sysID, const char *nameCStr, int dark) {
    @autoreleasepool {
        NSString *bundle = [NSString stringWithUTF8String:bundleCStr ?: ""];
        NSString *name = [NSString stringWithUTF8String:nameCStr ?: ""];
        NSRunningApplication *app = pid > 0 ? [NSRunningApplication runningApplicationWithProcessIdentifier:pid] : nil;
        if (bundle.length && ![app.bundleIdentifier isEqualToString:bundle]) {
            app = [NSRunningApplication runningApplicationsWithBundleIdentifier:bundle].firstObject;
        }
        NSImage *icon = MBFallbackIconForEntry(app, sysID, name, dark != 0);
        if (!icon) return NULL;
        NSString *url = MBPNG(icon);
        if (!url.length) return NULL;
        return strdup(url.UTF8String);
    }
}

char *rockshin_mb_agent_capture(unsigned int barWID, double x, double y, double w, double h, int fixedSystem, int dark, unsigned int wid, int pid, uint64_t lifecycleGen, int *unsupported) {
    @autoreleasepool {
        *unsupported = 0;
        if (!MBCaptureAllowed(lifecycleGen)) return NULL;
        MBTestCaptureFn testCaptureHook = MBGetTestCaptureHook();
        typedef CGImageRef (*CaptureWindows)(CGRect, CFArrayRef, CGWindowImageOption);
        CaptureWindows capture = testCaptureHook ? NULL : (CaptureWindows)dlsym(RTLD_DEFAULT, "CGWindowListCreateImageFromArray");
        if (!testCaptureHook && !capture) {
            *unsupported = 1;
            return NULL;
        }
        // R8-P2-02: Atomic revocable/waitable admission barrier around native capture invocation.
        if (!MBBeginCaptureOp(lifecycleGen)) return NULL;
        CGImageRef img = NULL;
        if (testCaptureHook) {
            img = testCaptureHook(barWID, CGRectMake(x, y, w, h));
        } else {
            const void *value = (const void *)(uintptr_t)barWID;
            CFArrayRef ids = CFArrayCreate(NULL, &value, 1, NULL);
            img = capture(CGRectMake(x, y, w, h), ids, kCGWindowImageBestResolution);
            CFRelease(ids);
        }
        MBEndCaptureOp();
        if (!MBCaptureAllowed(lifecycleGen)) {
            if (img) CGImageRelease(img);
            return NULL;
        }
        NSImage *result = nil;
        if (img) {
            if (CGImageGetWidth(img) > 0 && CGImageGetHeight(img) > 0) {
                CGImageRef cleaned = MBStripMenuBarBackground(img, fixedSystem != 0, dark != 0);
                result = MBCapturedIcon(cleaned ?: img);
                if (cleaned) CGImageRelease(cleaned);
            }
            CGImageRelease(img);
        }
        NSString *url = MBPNG(result);
        if (!url.length) return NULL;
        return strdup(url.UTF8String);
    }
}

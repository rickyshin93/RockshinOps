#import <Cocoa/Cocoa.h>
#include <stdbool.h>
#include <stdlib.h>
#include <string.h>

bool rockshinops_low_power(void) {
	if (@available(macOS 12.0, *)) return NSProcessInfo.processInfo.lowPowerModeEnabled;
	return false;
}

static NSBezierPath *rounded(CGFloat x, CGFloat y, CGFloat w, CGFloat h, CGFloat r) {
	return [NSBezierPath bezierPathWithRoundedRect:NSMakeRect(x, y, w, h) xRadius:r yRadius:r];
}

// Knock out the outline so the plug and bolt stay distinct on any charge level.
static void drawPower(CGFloat x, CGFloat y, CGFloat scale, BOOL charging, NSColor *ink) {
	[NSGraphicsContext saveGraphicsState];
	NSAffineTransform *transform = [NSAffineTransform transform];
	[transform translateXBy:x yBy:y];
	[transform scaleBy:scale];
	[transform concat];
	NSBezierPath *path = [NSBezierPath bezierPath];
	if (charging) {
		[path moveToPoint:NSMakePoint(4.5, 11)];
		[path lineToPoint:NSMakePoint(-7, -1)];
		[path lineToPoint:NSMakePoint(0, -1)];
		[path lineToPoint:NSMakePoint(-4.5, -11)];
		[path lineToPoint:NSMakePoint(7, 1)];
		[path lineToPoint:NSMakePoint(0, 1)];
		[path closePath];
	} else {
		[path moveToPoint:NSMakePoint(-7, 7)];
		[path lineToPoint:NSMakePoint(-7, 1)];
		[path appendBezierPathWithArcWithCenter:NSMakePoint(0, 1) radius:7 startAngle:180 endAngle:360];
		[path lineToPoint:NSMakePoint(7, 7)];
		[path closePath];
		[path appendBezierPath:rounded(-5, 6, 3, 7, 1.5)];
		[path appendBezierPath:rounded(2, 6, 3, 7, 1.5)];
		[path appendBezierPath:rounded(-2, -13, 4, 9, 0.5)];
	}
	path.lineJoinStyle = NSLineJoinStyleRound;
	path.lineWidth = charging ? 6 : 4;
	[NSGraphicsContext saveGraphicsState];
	CGContextSetBlendMode(NSGraphicsContext.currentContext.CGContext, kCGBlendModeClear);
	[path stroke];
	[NSGraphicsContext restoreGraphicsState];
	[ink set];
	[path fill];
	if (charging) {
		path.lineWidth = 2;
		[path stroke];
	}
	[NSGraphicsContext restoreGraphicsState];
}

static NSImage *batteryImage(NSString *style, NSString *value, BOOL hidePercent, BOOL charging, BOOL plugged, BOOL lowPower, NSColor *ink) {
	BOOL brand = [style isEqual:@"rockshin"], status = [style isEqual:@"status"], ios = [style isEqual:@"ios"];
	BOOL powered = charging || plugged;
	CGFloat width = brand || status ? 38 : ios && powered ? 78 : 62;
	NSInteger percent = MIN(100, MAX(0, value.integerValue));
	NSColor *fill = ink;
	if (lowPower) fill = NSColor.systemYellowColor;
	else if ([style isEqual:@"color"]) {
		if (charging) fill = NSColor.systemGreenColor;
		else if (percent <= 20) fill = NSColor.systemRedColor;
		else if (plugged) fill = NSColor.systemBlueColor;
	}
	return [NSImage imageWithSize:NSMakeSize(width, 36) flipped:NO drawingHandler:^BOOL(NSRect rect) {
		[fill set];
		if (brand) {
			// RockshinOps waveform and sample point, scaled from the product artwork.
			NSBezierPath *wave = [NSBezierPath bezierPath];
			[wave moveToPoint:NSMakePoint(3, 17)];
			[wave lineToPoint:NSMakePoint(9, 17)];
			[wave lineToPoint:NSMakePoint(14, 29)];
			[wave lineToPoint:NSMakePoint(20, 7)];
			[wave lineToPoint:NSMakePoint(25, 19)];
			wave.lineCapStyle = NSLineCapStyleRound;
			wave.lineJoinStyle = NSLineJoinStyleRound;
			wave.lineWidth = 4.5;
			[wave stroke];
			[[NSBezierPath bezierPathWithOvalInRect:NSMakeRect(29, 15.5, 7, 7)] fill];
		} else if (status) {
			[[ink colorWithAlphaComponent:0.26] setStroke];
			NSBezierPath *ring = [NSBezierPath bezierPathWithOvalInRect:NSMakeRect(5, 4, 28, 28)];
			ring.lineWidth = 4;
			[ring stroke];
			if (percent) {
				[fill setStroke];
				NSBezierPath *arc = [NSBezierPath bezierPath];
				[arc appendBezierPathWithArcWithCenter:NSMakePoint(19, 18) radius:14 startAngle:90 endAngle:90-3.6*percent clockwise:YES];
				arc.lineWidth = 4;
				arc.lineCapStyle = NSLineCapStyleRound;
				[arc stroke];
			}
			if (powered) drawPower(19, 18, 0.65, charging, ink);
		} else if (ios) {
			NSBezierPath *body = rounded(4, 5, 48, 26, 7);
			[[ink colorWithAlphaComponent:0.52] setFill];
			[body fill];
			[rounded(54, 14, 3, 8, 1.5) fill];
			[NSGraphicsContext saveGraphicsState];
			[body addClip];
			[fill setFill];
			NSRectFill(NSMakeRect(4, 5, round(48 * percent / 100.0), 26));
			if (!hidePercent) {
				NSString *digits = [value stringByReplacingOccurrencesOfString:@"%" withString:@""];
				NSDictionary *attrs = @{NSFontAttributeName: [NSFont systemFontOfSize:19 weight:NSFontWeightBold], NSForegroundColorAttributeName: NSColor.blackColor};
				NSSize size = [digits sizeWithAttributes:attrs];
				if (!lowPower) CGContextSetBlendMode(NSGraphicsContext.currentContext.CGContext, kCGBlendModeDestinationOut);
				[digits drawAtPoint:NSMakePoint(round(28-size.width/2), round(18-size.height/2)) withAttributes:attrs];
			}
			[NSGraphicsContext restoreGraphicsState];
			if (powered) drawPower(68, 18, 0.9, charging, ink);
		} else {
			[[ink colorWithAlphaComponent:0.54] set];
			NSBezierPath *shell = rounded(6, 7, 44, 22, 6);
			shell.lineWidth = 2;
			[shell stroke];
			[rounded(53, 14, 3, 8, 1.5) fill];
			if (percent > 0) {
				CGFloat level = MAX(2, 38 * percent / 100.0);
				[fill setFill];
				[rounded(9, 10, level, 16, MIN(4, level / 2)) fill];
			}
			if (powered) drawPower(28, charging ? 18 : 19, 1, charging, ink);
		}
		return YES;
	}];
}

// Draws the status item at 2x into a bitmap 18pt tall and returns malloc'ed PNG bytes, or NULL.
void *rockshinops_tray_png(const char **symbols, const char **texts, int count, const char *style, bool hidePercent, bool plugged, bool lowPower, bool dark, size_t *length) {
	@autoreleasepool {
		const CGFloat height = 36, itemGap = 16;
		CGFloat size = [NSFont menuBarFontOfSize:0].pointSize * 2;
		NSFont *font = [NSFont monospacedDigitSystemFontOfSize:size weight:NSFontWeightRegular];
		NSImageSymbolConfiguration *config = [NSImageSymbolConfiguration configurationWithPointSize:size weight:NSFontWeightRegular];
		NSMutableArray<NSImage *> *icons = [NSMutableArray array];
		NSMutableArray<NSAttributedString *> *labels = [NSMutableArray array];
		CGFloat width = 0;
		for (int i = 0; i < count; i++) {
			NSString *name = @(symbols[i]), *text = @(texts[i]);
			BOOL battery = [name hasPrefix:@"battery."];
			NSColor *ink = dark ? NSColor.whiteColor : NSColor.blackColor;
			NSFont *labelFont = font;
			NSImage *icon;
			if (battery) {
				NSString *mode = @(style);
				if ([mode isEqual:@"none"]) {
					icon = [[NSImage alloc] initWithSize:NSZeroSize];
					if (lowPower) ink = dark ? NSColor.systemYellowColor : [NSColor colorWithSRGBRed:0.61 green:0.41 blue:0 alpha:1];
				} else {
					icon = batteryImage(mode, text, hidePercent, [name hasSuffix:@".bolt"], plugged, lowPower, ink);
				}
				if (hidePercent || [mode isEqual:@"ios"]) text = @"";
				labelFont = [NSFont monospacedDigitSystemFontOfSize:22 weight:NSFontWeightRegular];
			} else {
				icon = [[NSImage imageWithSystemSymbolName:name accessibilityDescription:nil] imageWithSymbolConfiguration:config];
			}
			if (!icon) return NULL;
			NSAttributedString *label = [[NSAttributedString alloc] initWithString:text attributes:@{NSFontAttributeName:labelFont, NSForegroundColorAttributeName:ink, NSKernAttributeName:battery ? @1 : @0}];
			[icons addObject:icon];
			[labels addObject:label];
			CGFloat gap = icon.size.width && label.length ? (battery ? 3 : 6) : 0;
			width += (i ? itemGap : 0) + icon.size.width + gap + label.size.width;
		}
		NSInteger pixels = (NSInteger)ceil(width);
		if (pixels == 0) return NULL;
		NSBitmapImageRep *rep = [[NSBitmapImageRep alloc] initWithBitmapDataPlanes:NULL pixelsWide:pixels pixelsHigh:(NSInteger)height
			bitsPerSample:8 samplesPerPixel:4 hasAlpha:YES isPlanar:NO colorSpaceName:NSDeviceRGBColorSpace bytesPerRow:0 bitsPerPixel:0];
		if (!rep) return NULL;
		[NSGraphicsContext saveGraphicsState];
		[NSGraphicsContext setCurrentContext:[NSGraphicsContext graphicsContextWithBitmapImageRep:rep]];
		CGFloat x = 0;
		for (int i = 0; i < count; i++) {
			NSImage *icon = icons[i];
			NSAttributedString *label = labels[i];
			if (i) x += itemGap;
			BOOL battery = strncmp(symbols[i], "battery.", 8) == 0;
			CGFloat gap = icon.size.width && label.length ? (battery ? 3 : 6) : 0;
			CGFloat iconX = battery ? round(x + label.size.width + gap) : x;
			CGFloat labelX = battery ? x : x + icon.size.width + gap;
			NSRect frame = NSMakeRect(iconX, round((height - icon.size.height) / 2), icon.size.width, icon.size.height);
			if (frame.size.width) [icon drawInRect:frame fromRect:NSZeroRect operation:NSCompositingOperationSourceOver fraction:1];
			if (label.length) [label drawAtPoint:NSMakePoint(labelX, round((height - label.size.height) / 2))];
			x += icon.size.width + gap + label.size.width;
		}
		[NSGraphicsContext restoreGraphicsState];
		NSData *png = [rep representationUsingType:NSBitmapImageFileTypePNG properties:@{}];
		if (!png) return NULL;
		void *out = malloc(png.length);
		memcpy(out, png.bytes, png.length);
		*length = png.length;
		return out;
	}
}

#import <AppKit/AppKit.h>
#import <ImageIO/ImageIO.h>
#include <stdbool.h>

static NSPasteboardType const historyRestoreType = @"dev.rockshinops.clipboard-history-restore";

int64_t rockshin_clipboard_change_count(void) {
    @autoreleasepool {
        return NSPasteboard.generalPasteboard.changeCount;
    }
}

bool rockshin_clipboard_peek(int64_t previous, bool *accessRequired) {
    @autoreleasepool {
        NSPasteboard *board = NSPasteboard.generalPasteboard;
        if (@available(macOS 15.4, *)) {
            NSPasteboardAccessBehavior behavior = board.accessBehavior;
            if (behavior == NSPasteboardAccessBehaviorAsk || behavior == NSPasteboardAccessBehaviorAlwaysDeny) {
                *accessRequired = true;
                return false;
            }
        }
        *accessRequired = false;
        return board.changeCount != previous;
    }
}

static char *copy_data(NSData *data, int *length) {
    char *result = malloc(data.length);
    if (result == NULL) return NULL;
    memcpy(result, data.bytes, data.length);
    *length = (int)data.length;
    return result;
}

static char *copy_pair(NSData *text, NSData *native, int *length) {
    uint32_t size = CFSwapInt32HostToBig((uint32_t)text.length);
    NSMutableData *entry = [NSMutableData dataWithBytes:&size length:sizeof(size)];
    [entry appendData:text];
    [entry appendData:native];
    return copy_data(entry, length);
}

static char *read_clipboard_change(NSPasteboard *board, int64_t *change, int maxText, int maxImage, int *length,
                                   char **format, bool *accessRequired, bool *tooLarge) {
    if (@available(macOS 15.4, *)) {
        NSPasteboardAccessBehavior behavior = board.accessBehavior;
        // Let the system show its first prompt and wait for an explicit permission choice.
        if (behavior == NSPasteboardAccessBehaviorAsk || behavior == NSPasteboardAccessBehaviorAlwaysDeny) {
            *accessRequired = true;
            return NULL;
        }
    }

    int64_t current = board.changeCount;
    if (current == *change) return NULL;
    NSArray<NSPasteboardItem *> *items = board.pasteboardItems;
    *change = current;
    if (items.count != 1) return NULL;
    NSPasteboardItem *item = items.firstObject;
    NSArray<NSPasteboardType> *types = item.types;
    if ([types containsObject:historyRestoreType] ||
        [types containsObject:@"org.nspasteboard.ConcealedType"] ||
        [types containsObject:@"org.nspasteboard.TransientType"] ||
        [types containsObject:NSPasteboardTypeFileURL] ||
        [types containsObject:@"NSFilenamesPboardType"]) {
        return NULL;
    }

    NSData *text = [types containsObject:NSPasteboardTypeString] ? [item dataForType:NSPasteboardTypeString] : nil;
    if (board.changeCount != current) return NULL;
    if (text.length && text.length <= (NSUInteger)maxText &&
        ![[[NSString alloc] initWithData:text encoding:NSUTF8StringEncoding] autorelease]) text = nil;
    NSPasteboardType imageTypes[] = {NSPasteboardTypePNG, @"public.jpeg", NSPasteboardTypeTIFF};
    char *imageFormats[] = {"png", "jpeg", "tiff"};
    char *pairedFormats[] = {"png+txt", "jpeg+txt", "tiff+txt"};
    bool imageTooLarge = false;
    for (size_t i = 0; i < sizeof(imageTypes) / sizeof(imageTypes[0]); i++) {
        if (![types containsObject:imageTypes[i]]) continue;
        NSData *data = [item dataForType:imageTypes[i]];
        if (board.changeCount != current) return NULL;
        if (data.length == 0) continue;
        if (data.length > (NSUInteger)maxImage) {
            imageTooLarge = true;
            continue;
        }
        if (text.length && text.length <= (NSUInteger)maxText && 4 + text.length + data.length <= (NSUInteger)maxImage) {
            *format = pairedFormats[i];
            return copy_pair(text, data, length);
        }
        *format = imageFormats[i];
        return copy_data(data, length);
    }
    if (imageTooLarge) {
        *tooLarge = true;
        return NULL;
    }
    if (!text.length) return NULL;
    if (text.length > (NSUInteger)maxText) {
        *tooLarge = true;
        return NULL;
    }
    // Preserve one native representation when it fits the text entry budget.
    for (NSPasteboardType type in @[NSPasteboardTypeRTF, NSPasteboardTypeHTML]) {
        if (![types containsObject:type]) continue;
        NSData *rich = [item dataForType:type];
        if (board.changeCount != current) return NULL;
        if (!rich.length || 4 + text.length + rich.length > (NSUInteger)maxText) continue;
        *format = [type isEqual:NSPasteboardTypeRTF] ? "rtf" : "html";
        return copy_pair(text, rich, length);
    }
    *format = "txt";
    return copy_data(text, length);
}

char *rockshin_clipboard_read(int64_t *change, int maxText, int maxImage, int *length,
                             char **format, bool *accessRequired, bool *tooLarge) {
    @autoreleasepool {
        return read_clipboard_change(NSPasteboard.generalPasteboard, change, maxText, maxImage, length, format, accessRequired, tooLarge);
    }
}

static bool write_clipboard_item(NSPasteboard *board, const char *format, const void *bytes, int length, const void *rich, int richLength) {
    @autoreleasepool {
        NSPasteboardType type = nil;
        if (strcmp(format, "txt") == 0 || richLength) type = NSPasteboardTypeString;
        else if (strcmp(format, "png") == 0) type = NSPasteboardTypePNG;
        else if (strcmp(format, "jpeg") == 0) type = @"public.jpeg";
        else if (strcmp(format, "tiff") == 0) type = NSPasteboardTypeTIFF;
        if (type == nil) return false;

        NSPasteboardItem *item = [[NSPasteboardItem alloc] init];
        // Mark the same item so every recorder can skip the restore without missing later external copies.
        bool written = [item setData:[NSData dataWithBytes:bytes length:(NSUInteger)length] forType:type] &&
                       [item setData:[NSData data] forType:historyRestoreType];
        if (written && richLength) {
            NSPasteboardType native = @{@"rtf": NSPasteboardTypeRTF, @"html": NSPasteboardTypeHTML,
                @"png+txt": NSPasteboardTypePNG, @"jpeg+txt": @"public.jpeg", @"tiff+txt": NSPasteboardTypeTIFF}[@(format)];
            written = native && [item setData:[NSData dataWithBytes:rich length:(NSUInteger)richLength] forType:native];
        }
        if (written) {
            [board clearContents];
            written = [board writeObjects:@[item]];
        }
        [item release];
        return written;
    }
}

bool rockshin_clipboard_write(const char *format, const void *bytes, int length, const void *rich, int richLength) {
    return write_clipboard_item(NSPasteboard.generalPasteboard, format, bytes, length, rich, richLength);
}

char *rockshin_clipboard_preview(const char *path, int pixels, int *length) {
    @autoreleasepool {
        NSURL *url = [NSURL fileURLWithFileSystemRepresentation:path isDirectory:NO relativeToURL:nil];
        CGImageSourceRef source;
        if ([url.pathExtension hasSuffix:@"+txt"]) {
            NSData *pair = [NSData dataWithContentsOfURL:url options:NSDataReadingMappedIfSafe error:nil];
            if (pair.length <= 4) return NULL;
            uint32_t n = CFSwapInt32BigToHost(*(const uint32_t *)pair.bytes);
            if (n >= pair.length - 4) return NULL;
            NSData *image = [pair subdataWithRange:NSMakeRange(4 + n, pair.length - 4 - n)];
            source = CGImageSourceCreateWithData((CFDataRef)image, NULL);
        } else {
            source = CGImageSourceCreateWithURL((CFURLRef)url, NULL);
        }
        if (source == NULL) return NULL;
        NSDictionary *options = @{
            (NSString *)kCGImageSourceCreateThumbnailFromImageAlways: @YES,
            (NSString *)kCGImageSourceCreateThumbnailWithTransform: @YES,
            (NSString *)kCGImageSourceThumbnailMaxPixelSize: @(pixels)
        };
        CGImageRef image = CGImageSourceCreateThumbnailAtIndex(source, 0, (CFDictionaryRef)options);
        CFRelease(source);
        if (image == NULL) return NULL;
        NSMutableData *png = [NSMutableData data];
        CGImageDestinationRef destination = CGImageDestinationCreateWithData((CFMutableDataRef)png, CFSTR("public.png"), 1, NULL);
        if (destination == NULL) {
            CGImageRelease(image);
            return NULL;
        }
        CGImageDestinationAddImage(destination, image, NULL);
        bool encoded = CGImageDestinationFinalize(destination);
        CFRelease(destination);
        CGImageRelease(image);
        if (!encoded || png.length == 0) return NULL;
        return copy_data(png, length);
    }
}

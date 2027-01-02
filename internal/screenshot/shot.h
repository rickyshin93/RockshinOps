#pragma once
#import <Cocoa/Cocoa.h>
#import "native.h"

typedef NS_ENUM(NSInteger, RSTool) {
    RSSelect,
    RSRect,
    RSOval,
    RSArrow,
    RSBrush,
    RSMosaic,
    RSBlur,
    RSText,
    RSTag,
    RSHighlight,
    RSWatermark,
    RSStep,
    RSUndo,
    RSRedo,
    RSOCR,
    RSPin,
    RSSave,
    RSCopy,
    RSCancel,
    RSMore
};

@interface RSBitmap : NSObject
@property(nonatomic, readonly) CGImageRef image;
@property(nonatomic, readonly) NSSize size;
- (instancetype)initWithImage:(CGImageRef)image size:(NSSize)size;
- (NSRect)pixels:(NSRect)rect;
- (void)draw;
@end

NSColor *RSColor(unsigned rgb);
NSArray<NSColor *> *RSPalette(void);
BOOL RSMatchesCommand(NSEvent *event, NSString *key, BOOL shift);

@interface RSEdit : NSObject <NSCopying>
@property(nonatomic) RSTool tool;
@property(nonatomic) NSPoint from, to;
@property(nonatomic) NSInteger colorIndex, weight;
@property(nonatomic) CGFloat fontSize, opacity;
@property(nonatomic) BOOL freehand, reversed;
@property(nonatomic, readonly) NSColor *color;
@property(nonatomic, readonly) NSFont *font;
@property(nonatomic, readonly) CGFloat brushSize;
@property(nonatomic, readonly) NSRect textFrame;
@property(nonatomic, readonly) NSRect drawingBounds;
- (void)drawTag;
@property(nonatomic, copy) NSString *text;
@property(nonatomic, strong) NSBezierPath *stroke;
- (BOOL)drawOn:(RSBitmap *)frame;
@end

@interface RSLayer : NSObject
@property(nonatomic, readonly) RSBitmap *image;
- (instancetype)initWithFrame:(RSBitmap *)frame edits:(NSArray<RSEdit *> *)edits;
- (BOOL)append:(RSEdit *)edit;
@end

NSRect RSBox(NSPoint a, NSPoint b);
NSRect RSSnap(NSArray<NSValue *> *windows, NSRect display, NSPoint local, CGFloat top);
RSBitmap *RSRender(RSBitmap *frame, NSRect crop, NSArray<RSEdit *> *edits, NSProgress *work);
NSString *RSRecognize(RSBitmap *image, NSArray<NSString *> *languages, NSProgress *work, NSString **failure);
NSData *RSPNG(RSBitmap *image);
BOOL RSWrite(NSPasteboard *board, NSData *image, NSString *text);
NSButton *RSButton(NSString *symbol, NSString *label, id target, SEL action);
void RSShowPin(uint64_t owner, RSBitmap *image, NSRect location, NSDictionary *labels);
void RSNotice(NSString *message);
void RSExport(uint64_t owner, RSBitmap *image, BOOL save, NSDictionary *labels, BOOL (^live)(void),
              void (^done)(NSString *error));

@interface RSCanvas : NSView
@property(nonatomic) uint64_t owner;
@property(nonatomic, strong) RSBitmap *frameImage;
@property(nonatomic, copy) NSDictionary *labels;
@property(nonatomic, copy) NSArray *languages;
@property(nonatomic, copy) NSArray<NSValue *> *windows;
@property(nonatomic) CGFloat primaryTop;
@property(nonatomic, readonly) BOOL busy;
- (void)performTool:(RSTool)tool;
- (void)styleChanged;
- (void)copyText;
- (void)copyRecognized:(NSString *)text;
- (void)clearPreview;
- (void)focusSelection;
- (void)resetSelection;
- (BOOL)handleKey:(NSEvent *)event;
- (void)track:(NSPoint)point;
@end

@interface RSOverlay : NSPanel
@end
NSSet<NSNumber *> *RSExcludedWindows(void);

@interface RSToolbar : NSView
@property(nonatomic, readonly) NSRect mainRect, optionsRect;
- (void)updateForCrop:(NSRect)crop style:(RSEdit *)style undo:(BOOL)undo redo:(BOOL)redo;
- (void)resetPosition;
- (BOOL)dismissMenu;
@end

@interface RSOCRCard : NSView
@property(nonatomic, readonly) NSString *text;
- (instancetype)initForCanvas:(RSCanvas *)canvas crop:(NSRect)crop text:(NSString *)text;
- (void)focusText;
@end

#pragma once
#import <Cocoa/Cocoa.h>
#import "native.h"

typedef NS_ENUM(NSInteger, RSTool) {
    RSSelect,
    RSRect,
    RSOval,
    RSLine,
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
    RSMore,
    RSTranslate,
    RSLanguages,
    RSQR,
    RSScroll,
    RSEditScroll
};

typedef NS_ENUM(NSInteger, RSCaptureMode) { RSStillMode, RSRecordMode, RSScrollMode, RSExtractMode };

@class VNRequest;
@interface RSBitmap : NSObject
@property(nonatomic, readonly) CGImageRef image;
@property(nonatomic, readonly) NSSize size;
- (instancetype)initWithImage:(CGImageRef)image size:(NSSize)size;
- (NSRect)pixels:(NSRect)rect;
- (BOOL)performRequest:(VNRequest *)request error:(NSError **)error;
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
NSView *RSTranslateText(NSView *parent, NSString *text, NSString *target, void (^done)(NSString *result));
NSString *RSReadQR(RSBitmap *image, NSProgress *work, NSString **failure);
NSData *RSPNG(RSBitmap *image);
BOOL RSWrite(NSPasteboard *board, NSData *image, NSString *text);
NSButton *RSButton(NSString *symbol, NSString *label, id target, SEL action);
void RSShowPin(uint64_t owner, RSBitmap *image, NSRect location, NSDictionary *labels);
void RSNotice(NSString *message);
void RSExport(uint64_t owner, RSBitmap *image, BOOL save, NSDictionary *labels, BOOL (^live)(void),
              void (^done)(NSString *error));

@interface RSLoupe : NSView
@property(nonatomic, readonly) NSPoint pixel;
@property(nonatomic, readonly) NSString *colorValue;
@property(nonatomic) BOOL hex;
- (void)follow:(NSPoint)cursor avoiding:(NSRect)avoid;
@end

@interface RSCanvas : NSView
@property(nonatomic) RSCaptureMode captureMode;
@property(nonatomic, weak) NSArray<NSPanel *> *capturePanels;
@property(nonatomic, copy) NSDictionary *recording;
- (void)beginCapture;
- (void)endRecording:(NSString *)error;
@property(nonatomic) uint64_t owner;
@property(nonatomic, strong) RSBitmap *frameImage;
@property(nonatomic, copy) NSDictionary *labels;
@property(nonatomic, copy) NSArray *languages;
@property(nonatomic, copy) NSArray<NSValue *> *windows;
@property(nonatomic) CGFloat primaryTop;
@property(nonatomic) NSUInteger maxScrollPixels, scrollIntervalMs;
@property(nonatomic, readonly) BOOL busy;
@property(nonatomic, readonly) NSString *qrText;
@property(nonatomic, copy) NSString *translationTarget;
- (void)performTool:(RSTool)tool;
- (void)styleChanged;
- (void)endScroll:(NSString *)error;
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
- (void)updateQRButton:(NSString *)reason;
- (void)resetPosition;
- (BOOL)dismissMenu;
@end

@interface RSOCRCard : NSView
@property(nonatomic, readonly) NSString *text;
- (instancetype)initForCanvas:(RSCanvas *)canvas crop:(NSRect)crop title:(NSString *)heading text:(NSString *)text;
- (void)focusText;
@end

@interface RSScrollStrip : NSObject
@property(nonatomic, readonly) NSUInteger height;
- (instancetype)initWithLimit:(NSUInteger)limit;
- (NSString *)appendImage:(CGImageRef)image;
- (RSBitmap *)result;
@end

@interface RSScrollSession : NSObject
- (void)start:(RSCanvas *)canvas crop:(NSRect)crop;
- (void)finish:(RSTool)tool;
- (void)stop;
@end

@class SCContentFilter, SCStreamConfiguration;
void RSRegion(RSCanvas *canvas, NSRect crop, NSArray<NSPanel *> *controls,
              void (^ready)(SCContentFilter *, SCStreamConfiguration *));
@interface RSMarkupButton : NSButton
@property(nonatomic) BOOL chosen, monochrome;
@end
RSMarkupButton *RSScrollButton(RSTool tool, NSString *label, id target, SEL action);
NSPanel *RSFloatingPanel(NSWindow *window, NSRect frame);

enum { RSCaptureBlue = 0x2955ed, RSRecordingPink = 0xcf408b };

@interface RSCaptureOptions : NSView
@property(nonatomic, readonly) NSString *cameraID, *microphoneID;
@property(nonatomic, readonly) BOOL gif, camera, cursor, clicks, microphone, speaker;
- (instancetype)initForCanvas:(RSCanvas *)canvas;
- (void)place:(NSRect)crop;
@end

@interface RSRecorder : NSObject
@property(nonatomic, readonly) BOOL previewing;
- (void)start:(RSCanvas *)canvas crop:(NSRect)crop options:(RSCaptureOptions *)options;
- (void)stop;
- (BOOL)handleKey:(NSEvent *)event;
@end

@class AVAsset;
void RSJoinClips(NSArray<NSURL *> *paths, void (^completion)(AVAsset *, double, NSString *));
void RSExportClip(AVAsset *movie, NSURL *url, double start, double end, NSInteger fps, NSInteger edge,
                  NSProgress *work, void (^completion)(NSString *));
NSImage *RSPlaybackIcon(BOOL playing);
NSButton *RSAction(NSString *title, unsigned color, id target, SEL action);
NSString *RSTimestamp(double seconds);

@interface RSClipPreview : NSView
- (instancetype)initForCanvas:(RSCanvas *)canvas movie:(AVAsset *)movie duration:(double)duration
                       folder:(NSURL *)folder gif:(BOOL)gif;
- (void)play;
- (void)stop;
@end
BOOL RSWriteClip(NSPasteboard *board, NSData *data, BOOL gif);

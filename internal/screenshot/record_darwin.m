#import "shot.h"
#import <AVFoundation/AVFoundation.h>
#import <ScreenCaptureKit/ScreenCaptureKit.h>

NSString *RSTimestamp(double seconds) {
    NSInteger total = MAX(0, floor(seconds));
    return [NSString stringWithFormat:@"%02ld:%02ld:%02ld", total / 3600, total / 60 % 60, total % 60];
}

@interface RSCountdown : NSTextField
@end
@implementation RSCountdown
- (BOOL)isOpaque { return NO; }
- (void)drawRect:(NSRect)dirty {
    if (!self.stringValue.length)
        return;
    [[NSColor colorWithWhite:0 alpha:0.60] setFill];
    [[NSBezierPath bezierPathWithOvalInRect:self.bounds] fill];
    NSDictionary *attrs = @{NSFontAttributeName:self.font, NSForegroundColorAttributeName:NSColor.whiteColor};
    NSSize size = [self.stringValue sizeWithAttributes:attrs];
    CGFloat y = NSMidY(self.bounds) + self.font.capHeight / 2 - self.font.ascender;
    [self.stringValue drawAtPoint:NSMakePoint(round(NSMidX(self.bounds) - size.width / 2), round(y)) withAttributes:attrs];
}
@end

@interface RSRecordGrip : NSView
@end
@implementation RSRecordGrip
- (void)drawRect:(NSRect)dirty {
    [RSColor(0x646a73) setFill];
    for (NSInteger i = 0; i < 6; i++)
        [[NSBezierPath bezierPathWithOvalInRect:NSMakeRect(2 + i % 2 * 5, 4 + i / 2 * 5, 2.5, 2.5)] fill];
}
- (void)mouseDown:(NSEvent *)event { [self.window performWindowDragWithEvent:event]; }
@end

@interface RSRecorder () <SCStreamDelegate, SCRecordingOutputDelegate>
@property(nonatomic, weak) RSCanvas *canvas;
@property(nonatomic, strong) SCStream *stream;
@property(nonatomic, strong) SCRecordingOutput *output;
@end

@implementation RSRecorder {
    RSCaptureOptions *_options;
    NSRect _crop, _screenRect;
    NSPanel *_controls, *_cameraPanel;
    NSButton *_pause, *_finish;
    NSTextField *_elapsed, *_countdown;
    NSTimer *_timer;
    double _started, _duration, _limit;
    NSInteger _remaining;
    BOOL _pausing, _paused;
    SCContentFilter *_filter;
    SCStreamConfiguration *_config;
    NSURL *_folder;
    NSMutableArray<NSURL *> *_paths;
    AVCaptureSession *_camera;
    dispatch_queue_t _cameraQueue;
    RSClipPreview *_preview;
}

- (void)start:(RSCanvas *)canvas crop:(NSRect)crop options:(RSCaptureOptions *)options {
    _canvas = canvas;
    _crop = crop;
    _options = options;
    _limit = [canvas.recording[@"maxSeconds"] doubleValue];
    _remaining = [canvas.recording[@"countdown"] integerValue];
    _screenRect = [canvas.window convertRectToScreen:[canvas convertRect:crop toView:nil]];
    NSRect pixel = [canvas.frameImage pixels:crop];
    if (MIN(NSWidth(pixel), NSHeight(pixel)) < 32) {
        [canvas endRecording:canvas.labels[@"选区过小或过大，请重新框选"]];
        return;
    }
    _folder = [NSFileManager.defaultManager.temporaryDirectory URLByAppendingPathComponent:NSUUID.UUID.UUIDString isDirectory:YES];
    NSError *error = nil;
    if (![NSFileManager.defaultManager createDirectoryAtURL:_folder withIntermediateDirectories:NO
                                                attributes:@{NSFilePosixPermissions:@0700} error:&error]) {
        _folder = nil;
        [canvas endRecording:error.localizedDescription];
        return;
    }
    _paths = [NSMutableArray array];
    [self authorize];
}

- (void)authorize {
    if (!_canvas.window)
        return;
    for (AVMediaType type in @[AVMediaTypeVideo, AVMediaTypeAudio]) {
        BOOL video = [type isEqual:AVMediaTypeVideo];
        if (!(video ? _options.camera : _options.microphone))
            continue;
        AVAuthorizationStatus status = [AVCaptureDevice authorizationStatusForMediaType:type];
        if (status == AVAuthorizationStatusNotDetermined) {
            [AVCaptureDevice requestAccessForMediaType:type completionHandler:^(BOOL granted) {
                dispatch_async(dispatch_get_main_queue(), ^{
                    if (granted)
                        [self authorize];
                    else
                        [self denied:video];
                });
            }];
            return;
        }
        if (status != AVAuthorizationStatusAuthorized) {
            [self denied:video];
            return;
        }
    }
    if (_options.camera && ![self prepareCamera]) {
        [_canvas endRecording:_canvas.labels[@"无法启动摄像头"]];
        return;
    }
    _canvas.window.opaque = NO;
    _canvas.window.backgroundColor = NSColor.clearColor;
    _canvas.window.ignoresMouseEvents = NO;
    _canvas.needsDisplay = YES;
    [self showControls];
    [_controls orderFrontRegardless];
    RSRegion(_canvas, _crop, @[_controls], ^(SCContentFilter *filter, SCStreamConfiguration *cfg) {
        if (!self.canvas.window)
            return;
        if (!filter) {
            [self fail:nil];
            return;
        }
        self->_filter = filter;
        self->_config = cfg;
        // Fit within the H.264 encoder's frame budget without changing the selected area.
        double scale = MIN(1, MIN(4096.0 / MAX(cfg.width, cfg.height), 2304.0 / MIN(cfg.width, cfg.height)));
        cfg.width = MAX(2, (size_t)(cfg.width * scale / 2) * 2);
        cfg.height = MAX(2, (size_t)(cfg.height * scale / 2) * 2);
        cfg.minimumFrameInterval = CMTimeMake(1, [self.canvas.recording[self->_options.gif ? @"gifFPS" : @"videoFPS"] intValue]);
        cfg.showsCursor = self->_options.cursor;
        cfg.showMouseClicks = self->_options.clicks;
        cfg.pixelFormat = kCVPixelFormatType_32BGRA;
        cfg.capturesAudio = self->_options.speaker;
        cfg.captureMicrophone = self->_options.microphone;
        if (cfg.captureMicrophone && self->_options.microphoneID)
            cfg.microphoneCaptureDeviceID = self->_options.microphoneID;
        [self tick];
        __weak RSRecorder *weak = self;
        self->_timer = [NSTimer scheduledTimerWithTimeInterval:1 repeats:YES block:^(NSTimer *timer) { [weak tick]; }];
    });
}

- (void)denied:(BOOL)video {
    [_canvas endRecording:_canvas.labels[video ? @"请允许摄像头访问或关闭摄像头" : @"请允许麦克风访问或关闭麦克风"]];
}

- (BOOL)prepareCamera {
    AVCaptureDevice *device = _options.cameraID ? [AVCaptureDevice deviceWithUniqueID:_options.cameraID]
                                                : [AVCaptureDevice defaultDeviceWithMediaType:AVMediaTypeVideo];
    if (!device)
        return NO;
    AVCaptureDeviceInput *input = [AVCaptureDeviceInput deviceInputWithDevice:device error:nil];
    _camera = [AVCaptureSession new];
    if (!input || ![_camera canAddInput:input])
        return NO;
    [_camera addInput:input];
    CGFloat side = MIN(140, MIN(NSWidth(_screenRect), NSHeight(_screenRect)) * 0.32);
    _cameraPanel = RSFloatingPanel(_canvas.window, NSMakeRect(NSMaxX(_screenRect) - side - 8, NSMinY(_screenRect) + 8, side, side));
    _cameraPanel.movableByWindowBackground = YES;
    _cameraPanel.hasShadow = NO;
    NSView *view = _cameraPanel.contentView;
    view.layer.cornerRadius = side / 2;
    view.layer.masksToBounds = YES;
    AVCaptureVideoPreviewLayer *layer = [AVCaptureVideoPreviewLayer layerWithSession:_camera];
    layer.videoGravity = AVLayerVideoGravityResizeAspectFill;
    layer.frame = view.bounds;
    [view.layer addSublayer:layer];
    _cameraQueue = dispatch_queue_create("rockshinops.record.camera", DISPATCH_QUEUE_SERIAL);
    [self runCamera:YES];
    return YES;
}
- (void)runCamera:(BOOL)run {
    if (!_cameraQueue)
        return;
    AVCaptureSession *session = _camera;
    if (run)
        [_cameraPanel orderFrontRegardless];
    else
        [_cameraPanel orderOut:nil];
    dispatch_async(_cameraQueue, ^{
        if (run) {
            [session startRunning];
            if (!session.running)
                dispatch_async(dispatch_get_main_queue(), ^{
                    [self.canvas endRecording:self.canvas.labels[@"无法启动摄像头"]];
                });
        } else
            [session stopRunning];
    });
}

- (void)showControls {
    NSRect screen = _canvas.window.frame;
    NSFont *font = [NSFont systemFontOfSize:12];
    CGFloat buttonWidth = MAX(76, ceil([_canvas.labels[@"结束录制"] sizeWithAttributes:@{NSFontAttributeName:font}].width) + 24);
    CGFloat w = 202 + buttonWidth, y = NSMinY(_screenRect) - 51;
    if (y < NSMinY(screen) + 6)
        y = MIN(NSMaxY(screen) - 47, NSMinY(_screenRect) + 10);
    CGFloat x = MAX(NSMinX(screen) + 6, MIN(NSMaxX(screen) - w - 6, NSMaxX(_screenRect) - w - 2));
    _controls = RSFloatingPanel(_canvas.window, NSMakeRect(x, y, w, 41));
    _controls.level = _canvas.window.level + 2;
    _controls.movableByWindowBackground = YES;
    // Register the window for exclusion before revealing it at the end of the countdown.
    _controls.ignoresMouseEvents = YES;
    _controls.hasShadow = NO;
    NSView *view = _controls.contentView;
    view.hidden = YES;
    [view addSubview:[[RSRecordGrip alloc] initWithFrame:NSMakeRect(12, 10, 14, 22)]];
    _pause = RSButton(@"pause.fill", _canvas.labels[@"暂停录制"], self, @selector(pause));
    _pause.frame = NSMakeRect(34, 5, 32, 32);
    _pause.contentTintColor = RSColor(0x2b2f36);
    _pause.enabled = NO;
    [view addSubview:_pause];
    _elapsed = [NSTextField labelWithString:_canvas.labels[@"正在获取画面…"]];
    _elapsed.textColor = RSColor(0x646a73);
    _elapsed.font = [NSFont monospacedDigitSystemFontOfSize:14 weight:NSFontWeightRegular];
    _elapsed.frame = NSMakeRect(72, 9, 118, 21);
    [view addSubview:_elapsed];
    _finish = RSAction(_canvas.labels[@"取消"], 0xf54a45, self, @selector(finish));
    _finish.font = font;
    _finish.frame = NSMakeRect(193, 7, buttonWidth, 28);
    [view addSubview:_finish];
    CGFloat side = MIN(160, MIN(NSWidth(screen), NSHeight(screen)));
    CGFloat cx = MAX(0, MIN(NSWidth(screen) - side, floor(NSMidX(_crop) - side / 2)));
    CGFloat cy = MAX(0, MIN(NSHeight(screen) - side, floor(NSMidY(_crop) - side / 2)));
    _countdown = [[RSCountdown alloc] initWithFrame:NSMakeRect(cx, cy, side, side)];
    _countdown.editable = _countdown.selectable = _countdown.bordered = _countdown.drawsBackground = NO;
    _countdown.font = [NSFont systemFontOfSize:90 weight:NSFontWeightBold width:NSFontWidthCondensed];
    [_canvas addSubview:_countdown];
}

- (void)tick {
    if (_remaining > 0) {
        _countdown.stringValue = @(_remaining--).stringValue;
        return;
    }
    if (_countdown) {
        [_countdown removeFromSuperview];
        _countdown = nil;
        _controls.contentView.hidden = NO;
        _controls.ignoresMouseEvents = NO;
        _controls.hasShadow = YES;
        _canvas.window.ignoresMouseEvents = YES;
        [self recordSegment];
        return;
    }
    double total = _duration + (_started ? CACurrentMediaTime() - _started : 0);
    NSInteger elapsed = MIN(total, _limit), limit = _limit;
    _elapsed.stringValue = [NSString stringWithFormat:@"%02ld:%02ld  /  %02ld:%02ld",
        elapsed / 60, elapsed % 60, limit / 60, limit % 60];
    if (total >= _limit && _finish.enabled)
        [self finish];
}

- (void)recordSegment {
    _pause.enabled = _finish.enabled = NO;
    _paused = NO;
    SCRecordingOutputConfiguration *file = [SCRecordingOutputConfiguration new];
    file.outputURL = [_folder URLByAppendingPathComponent:[NSString stringWithFormat:@"%zu.mp4", _paths.count]];
    file.videoCodecType = AVVideoCodecTypeH264;
    file.outputFileType = AVFileTypeMPEG4;
    [_paths addObject:file.outputURL];
    _output = [[SCRecordingOutput alloc] initWithConfiguration:file delegate:self];
    [self startStream];
}

- (void)startStream {
    _stream = [[SCStream alloc] initWithFilter:_filter configuration:_config delegate:self];
    NSError *error = nil;
    if (![_stream addRecordingOutput:_output error:&error]) {
        [self fail:error];
        return;
    }
    SCStream *stream = _stream;
    [stream startCaptureWithCompletionHandler:^(NSError *error) {
        dispatch_async(dispatch_get_main_queue(), ^{
            if (self.stream != stream) {
                if (!error)
                    [stream stopCaptureWithCompletionHandler:nil];
            } else if (error)
                [self fail:error];
        });
    }];
}

- (void)recordingOutputDidStartRecording:(SCRecordingOutput *)output {
    dispatch_async(dispatch_get_main_queue(), ^{
        if (output != self.output)
            return;
        self->_started = CACurrentMediaTime();
        self->_pause.enabled = self->_finish.enabled = YES;
        self->_finish.title = self->_finish.accessibilityLabel = self.canvas.labels[@"结束录制"];
        [self updatePause];
        [self tick];
    });
}

- (void)updatePause {
    _pause.accessibilityLabel = _pause.toolTip = _canvas.labels[_paused ? @"继续录制" : @"暂停录制"];
    _pause.image = RSPlaybackIcon(!_paused);
}

- (void)pause {
    if (!_pause.enabled)
        return;
    if (_paused) {
        [self runCamera:YES];
        [self recordSegment];
    } else
        [self closeSegment:YES];
}

- (void)finish {
    if (!_finish.enabled)
        return;
    if (_paused)
        [self assemble];
    else if (_started)
        [self closeSegment:NO];
    else
        [_canvas endRecording:nil];
}

- (void)closeSegment:(BOOL)pause {
    _pause.enabled = _finish.enabled = NO;
    _pausing = pause;
    _duration += CACurrentMediaTime() - _started;
    _started = 0;
    SCStream *stream = _stream;
    [stream stopCaptureWithCompletionHandler:^(NSError *error) {
        dispatch_async(dispatch_get_main_queue(), ^{
            if (error && self.stream == stream)
                [self fail:error];
        });
    }];
    [self runCamera:NO];
}
- (void)recordingOutputDidFinishRecording:(SCRecordingOutput *)output {
    dispatch_async(dispatch_get_main_queue(), ^{
        if (output != self.output)
            return;
        self.output = nil;
        self.stream = nil;
        if (self->_pausing && self->_duration < self->_limit) {
            self->_pausing = NO;
            self->_paused = YES;
            self->_pause.enabled = self->_finish.enabled = YES;
            [self updatePause];
            [self tick];
        } else
            [self assemble];
    });
}
- (void)recordingOutput:(SCRecordingOutput *)output didFailWithError:(NSError *)error {
    dispatch_async(dispatch_get_main_queue(), ^{
        if (output == self.output)
            [self fail:error];
    });
}
- (void)stream:(SCStream *)stream didStopWithError:(NSError *)error {
    dispatch_async(dispatch_get_main_queue(), ^{
        if (stream == self.stream)
            [self fail:error];
    });
}
- (void)fail:(NSError *)error {
    if ([error.domain isEqual:SCStreamErrorDomain] && error.code == SCStreamErrorUserDeclined)
        goShotDenied(_canvas.owner);
    [_canvas endRecording:error.localizedDescription ?: _canvas.labels[@"录屏失败，请重试"]];
}

- (BOOL)previewing { return _preview != nil; }

- (void)assemble {
    _pause.enabled = _finish.enabled = NO;
    [_timer invalidate];
    [_controls orderOut:nil];
    [self runCamera:NO];
    _canvas.window.ignoresMouseEvents = NO;
    [_canvas.window makeKeyWindow];
    RSJoinClips(_paths, ^(AVAsset *movie, double duration, NSString *error) {
        if (!self.canvas.window)
            return;
        if (!movie) {
            [self.canvas endRecording:error];
            return;
        }
        self->_preview = [[RSClipPreview alloc] initForCanvas:self.canvas movie:movie duration:MIN(self->_limit, duration)
                                                      folder:self->_folder gif:self->_options.gif];
        [self.canvas addSubview:self->_preview];
        self.canvas.needsDisplay = YES;
    });
}

- (BOOL)handleKey:(NSEvent *)event {
    if (event.type != NSEventTypeKeyDown || event.isARepeat)
        return NO;
    if (event.keyCode == 53) {
        if (_preview)
            goShotEnd(_canvas.owner);
        // The start time is cleared while a segment is closing. Esc must not
        // discard that segment or the files a pending join is still reading.
        else if (_paths.count)
            [self finish];
        else
            [_canvas endRecording:nil];
    } else if (event.keyCode == 49) {
        if (_preview)
            [_preview play];
        else
            [self pause];
    } else
        return NO;
    return YES;
}

- (void)stop {
    [_timer invalidate];
    [_countdown removeFromSuperview];
    [_preview stop];
    [_preview removeFromSuperview];
    [_controls close];
    [self runCamera:NO];
    [_cameraPanel close];
    _output = nil;
    SCStream *stream = _stream;
    _stream = nil;
    [stream stopCaptureWithCompletionHandler:nil];
    _canvas.window.ignoresMouseEvents = NO;
    _canvas.window.backgroundColor = NSColor.windowBackgroundColor;
    _canvas.window.opaque = YES;
    _canvas = nil;
    // Unlink while the session still owns the directory, including on application quit.
    if (_folder) {
        NSError *error = nil;
        if (![NSFileManager.defaultManager removeItemAtURL:_folder error:&error])
            NSLog(@"Recording cleanup failed (%ld)", error.code);
        _folder = nil;
    }
}
@end

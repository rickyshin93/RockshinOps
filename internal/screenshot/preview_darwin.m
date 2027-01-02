#import "shot.h"
#import <AVFoundation/AVFoundation.h>
#import <UniformTypeIdentifiers/UniformTypeIdentifiers.h>

BOOL RSWriteClip(NSPasteboard *board, NSData *data, BOOL gif) {
    NSPasteboardItem *item = [NSPasteboardItem new];
    if (!data.length || ![item setData:data forType:(gif ? UTTypeGIF : UTTypeMPEG4Movie).identifier] ||
        ![item setData:NSData.data forType:@"org.nspasteboard.TransientType"])
        return NO;
    [board clearContents];
    return [board writeObjects:@[item]];
}

static CMTime position(double t) { return CMTimeMakeWithSeconds(t, 600); }

@implementation RSClipPreview {
    __weak RSCanvas *_canvas;
    AVAsset *_movie;
    AVPlayer *_player;
    AVPlayerLayer *_video;
    id _observer;
    NSButton *_play, *_save, *_copy;
    NSTextField *_time;
    NSURL *_folder;
    NSSavePanel *_panel;
    NSProgress *_work;
    BOOL _gif;
    NSInteger _handle;
    BOOL _playing, _seeking;
    NSInteger _elapsed, _length, _playhead;
    double _duration, _lower, _upper, _current;
}

- (instancetype)initForCanvas:(RSCanvas *)canvas movie:(AVAsset *)movie duration:(double)duration
                       folder:(NSURL *)folder gif:(BOOL)gif {
    NSRect bounds = canvas.bounds;
    CGFloat w = MIN(640, NSWidth(bounds) - 24), h = MIN(546, NSHeight(bounds) - 24);
    if (!(self = [super initWithFrame:NSMakeRect(round(NSMidX(bounds) - w / 2), round(NSMidY(bounds) - h / 2), w, h)]))
        return nil;
    _canvas = canvas;
    _duration = _upper = duration;
    _elapsed = _playhead = -1;
    _gif = gif;
    _folder = folder;
    _movie = movie;
    self.wantsLayer = YES;
    NSShadow *shadow = [NSShadow new];
    shadow.shadowColor = [NSColor colorWithWhite:0 alpha:0.24];
    shadow.shadowBlurRadius = 18;
    shadow.shadowOffset = NSMakeSize(0, -4);
    self.shadow = shadow;
    self.layer.cornerRadius = 8;
    self.layer.masksToBounds = YES;
    _player = [AVPlayer playerWithPlayerItem:[AVPlayerItem playerItemWithAsset:movie]];
    _player.currentItem.forwardPlaybackEndTime = position(_upper);
    _video = [AVPlayerLayer playerLayerWithPlayer:_player];
    _video.frame = NSMakeRect(0, 66, w, h - 66);
    _video.backgroundColor = NSColor.blackColor.CGColor;
    [self.layer addSublayer:_video];
    _play = RSButton(@"play.fill", canvas.labels[@"播放或暂停"], self, @selector(play));
    _play.frame = NSMakeRect(8, 4, 32, 32);
    _play.image = RSPlaybackIcon(NO);
    _play.contentTintColor = RSColor(0x1f2329);
    [self addSubview:_play];
    _time = [NSTextField labelWithString:@""];
    _time.font = [NSFont monospacedDigitSystemFontOfSize:14 weight:NSFontWeightRegular];
    _time.textColor = RSColor(0x646a73);
    _save = RSAction(canvas.labels[@"下载"], RSCaptureBlue, self, @selector(save));
    _copy = RSAction(canvas.labels[@"复制到剪贴板"], RSCaptureBlue, self, @selector(copyClip));
    CGFloat x = w;
    for (NSButton *button in @[_copy, _save]) {
        button.font = [NSFont systemFontOfSize:12 weight:NSFontWeightMedium];
        CGFloat width = MAX(48, ceil([button.title sizeWithAttributes:@{NSFontAttributeName:button.font}].width) + 16);
        x -= width + 10;
        button.frame = NSMakeRect(x, 5, width, 30);
        [self addSubview:button];
    }
    _time.frame = NSMakeRect(46, 10, MAX(0, x - 54), 20);
    _time.lineBreakMode = NSLineBreakByTruncatingTail;
    [self addSubview:_time];
    NSButton *close = RSButton(@"xmark.circle.fill", canvas.labels[@"关闭"], self, @selector(close));
    close.frame = NSMakeRect(w - 40, h - 40, 32, 32);
    [self addSubview:close];
    [self refresh];
    __weak RSClipPreview *weak = self;
    double interval = MIN(1, MAX(1.0 / 15, duration / (w - 20)));
    _observer = [_player addPeriodicTimeObserverForInterval:position(interval) queue:dispatch_get_main_queue()
                                                 usingBlock:^(CMTime t) { [weak update:CMTimeGetSeconds(t)]; }];
    return self;
}

- (void)stop {
    [_panel cancel:nil];
    [_work cancel];
    [_player pause];
    if (_observer)
        [_player removeTimeObserver:_observer];
    _observer = nil;
    [_player.currentItem cancelPendingSeeks];
    _video.player = nil;
    _canvas = nil;
}
- (void)close { goShotEnd(_canvas.owner); }
- (void)drawRect:(NSRect)dirty {
    CGFloat w = NSWidth(self.bounds);
    [NSColor.blackColor setFill];
    NSRectFill(NSMakeRect(0, 66, w, NSHeight(self.bounds) - 66));
    [NSColor.whiteColor setFill];
    NSRectFill(NSMakeRect(0, 0, w, 40));
    [RSColor(0x121315) setFill];
    NSRectFill(NSMakeRect(0, 40, w, 26));
    CGFloat left = round((w - 20) * _lower / _duration);
    CGFloat right = round((w - 20) * _upper / _duration) + 10;
    [RSColor(0x1f2329) setFill];
    NSRectFill(NSMakeRect(left, 40, right - left, 26));
    for (int i = 0; i < 2; i++) {
        CGFloat x = i ? right : left;
        [RSColor(0x4e83fd) setFill];
        NSRectFill(NSMakeRect(x, 40, 10, 26));
        [RSColor(0x2146ae) setFill];
        NSRectFill(NSMakeRect(x + 3, 45, 1, 16));
        NSRectFill(NSMakeRect(x + 6, 45, 1, 16));
    }
    [RSColor(0x85ceff) setFill];
    NSRectFill(NSMakeRect(_playhead - 1, 42, 3, 22));
}
- (void)update:(double)time {
    if (_handle || _seeking || _work || !isfinite(time))
        return;
    _current = MAX(_lower, MIN(time, _upper));
    [self refresh];
}
- (void)refresh {
    NSInteger elapsed = MAX(0, _current - _lower), length = _upper - _lower;
    if (_elapsed != elapsed || _length != length) {
        _elapsed = elapsed;
        _length = length;
        _time.stringValue = [NSString stringWithFormat:@"%@ / %@", RSTimestamp(elapsed), RSTimestamp(length)];
    }
    BOOL playing = _player.rate > 0;
    if (_playing != playing) {
        _playing = playing;
        _play.image = RSPlaybackIcon(playing);
    }
    NSInteger x = 10 + round((NSWidth(self.bounds) - 20) * _current / _duration);
    if (_handle == 1 || _handle == 2 || _playhead < 0)
        [self setNeedsDisplayInRect:NSMakeRect(0, 40, NSWidth(self.bounds), 26)];
    else if (x != _playhead) {
        [self setNeedsDisplayInRect:NSMakeRect(_playhead - 1, 42, 3, 22)];
        [self setNeedsDisplayInRect:NSMakeRect(x - 1, 42, 3, 22)];
    }
    _playhead = x;
}
- (void)play {
    if (_work)
        return;
    if (_player.rate)
        [_player pause];
    else {
        if (_current >= _upper - 0.01 || _current < _lower) {
            _current = _lower;
            [self seekPreview];
        }
        [_player play];
    }
    [self refresh];
}
- (void)mouseDown:(NSEvent *)event {
    NSPoint point = [self convertPoint:event.locationInWindow fromView:nil];
    if (_work || point.y < 40 || point.y >= 66)
        return;
    [_player pause];
    double scale = (NSWidth(self.bounds) - 20) / _duration;
    _handle = fabs(point.x - _lower * scale - 5) <= 8 ? 1 : fabs(point.x - _upper * scale - 15) <= 8 ? 2 : 3;
    [self mouseDragged:event];
}
- (void)mouseDragged:(NSEvent *)event {
    if (!_handle)
        return;
    CGFloat x = [self convertPoint:event.locationInWindow fromView:nil].x;
    double t = (x - (_handle == 1 ? 5 : _handle == 2 ? 15 : 10)) * _duration / (NSWidth(self.bounds) - 20);
    double gap = MIN(0.1, _duration);
    if (_handle == 1)
        _lower = MAX(0, MIN(t, _upper - gap));
    else if (_handle == 2)
        _upper = MAX(_lower + gap, MIN(t, _duration));
    _current = MAX(_lower, MIN(t, _upper));
    if (_handle == 2)
        _player.currentItem.forwardPlaybackEndTime = position(_upper);
    [self seekPreview];
    [self refresh];
}
- (void)mouseUp:(NSEvent *)event { _handle = 0; }

// Update the playhead immediately. Let one exact video seek finish before chasing the newest pointer.
- (void)seekPreview {
    if (_seeking)
        return;
    _seeking = YES;
    CMTime target = position(_current);
    __weak RSClipPreview *weak = self;
    [_player seekToTime:target toleranceBefore:kCMTimeZero toleranceAfter:kCMTimeZero completionHandler:^(BOOL finished) {
        dispatch_async(dispatch_get_main_queue(), ^{
            RSClipPreview *view = weak;
            if (!view || !view->_canvas)
                return;
            view->_seeking = NO;
            if (!view->_work && CMTimeCompare(target, position(view->_current)) != 0)
                [view seekPreview];
        });
    }];
}

- (void)save {
    [_player pause];
    _panel = [NSSavePanel savePanel];
    _panel.allowedContentTypes = @[_gif ? UTTypeGIF : UTTypeMPEG4Movie];
    _panel.nameFieldStringValue = [NSString stringWithFormat:@"RockshinOps-%lld.%@", (long long)NSDate.date.timeIntervalSince1970,
                                                             _gif ? @"gif" : @"mp4"];
    _panel.level = self.window.level + 1;
    [_panel beginSheetModalForWindow:self.window completionHandler:^(NSModalResponse response) {
        NSURL *url = self->_panel.URL;
        self->_panel = nil;
        if (response == NSModalResponseOK && url)
            [self exportTo:url];
    }];
}
- (void)copyClip { [self exportTo:nil]; }

- (void)exportTo:(NSURL *)target {
    if (_work || !_canvas.window || !goShotCanStart(_canvas.owner))
        return;
    [_player pause];
    _save.enabled = _copy.enabled = _play.enabled = NO;
    _work = [NSProgress discreteProgressWithTotalUnitCount:100];
    _time.stringValue = _canvas.labels[@"正在处理…"];
    NSString *name = [NSUUID.UUID.UUIDString stringByAppendingPathExtension:_gif ? @"gif" : @"mp4"];
    NSURL *temp = [_folder URLByAppendingPathComponent:name];
    NSInteger fps = _gif ? [_canvas.recording[@"gifFPS"] integerValue] : 0;
    NSInteger edge = [_canvas.recording[@"gifMaxEdge"] integerValue];
    RSExportClip(_movie, temp, _lower, _upper, fps, edge, _work, ^(NSString *error) {
        if (!self->_canvas.window || self->_work.cancelled)
            return;
        if (error) {
            [self completed:error];
            return;
        }
        NSProgress *job = self->_work;
        dispatch_async(dispatch_get_global_queue(QOS_CLASS_USER_INITIATED, 0), ^{
            NSError *failure = nil;
            NSData *data = [NSData dataWithContentsOfURL:temp options:NSDataReadingMappedIfSafe error:&failure];
            if (target && data && !job.cancelled)
                [data writeToURL:target options:NSDataWritingAtomic error:&failure];
            dispatch_async(dispatch_get_main_queue(), ^{
                if (job.cancelled || !self->_canvas.window)
                    return;
                if (!failure && !target && !RSWriteClip(NSPasteboard.generalPasteboard, data, self->_gif))
                    [self completed:self->_canvas.labels[@"无法写入剪贴板"]];
                else
                    [self completed:failure.localizedDescription];
            });
        });
    });
}
- (void)completed:(NSString *)error {
    if (!_canvas.window)
        return;
    if (!error) {
        goShotEnd(_canvas.owner);
        return;
    }
    _work = nil;
    _elapsed = -1;
    _save.enabled = _copy.enabled = _play.enabled = YES;
    [self refresh];
    RSNotice(error);
}
@end

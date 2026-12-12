// Feed constructed events directly to the callback. Never install a tap or post events.
#import <Cocoa/Cocoa.h>
static CGError screenAtPoint(CGPoint point, uint32_t max, CGDirectDisplayID *number, uint32_t *n) {
    *n = 1; *number = 42;
    return kCGErrorSuccess;
}
#define CGGetDisplaysWithPoint screenAtPoint
#import "../keys_darwin.m"
#import <assert.h>

static int count, code, step;
static bool available = true;
int rockshinDisplayKey(uint32_t display, int c, int s) {
    if (c == 0x10) assert(display == 42);
    count++;
    code = c;
    step = s;
    return available;
}
void rockshinDisplayChanged(void) {}

static bool sendMedia(int key, int state, bool repeat, NSEventModifierFlags flags) {
    NSEvent *keyEvent = [NSEvent otherEventWithType:NSEventTypeSystemDefined
        location:NSMakePoint(10, 10) modifierFlags:flags timestamp:0 windowNumber:0 context:nil
        subtype:NX_SUBTYPE_AUX_CONTROL_BUTTONS data1:(key << 16) | (state << 8) | repeat data2:0];
    CGEventRef event = keyEvent.CGEvent;
    assert(event);
    CGEventSetLocation(event, CGPointMake(10,10));
    return !mediaKey(NULL, CGEventGetType(event), event, NULL);
}

int main(void) {
    @autoreleasepool {
        assert(!sendMedia(NX_KEYTYPE_PLAY, NX_KEYDOWN, false, 0));
        assert(!sendMedia(NX_KEYTYPE_SOUND_UP, NX_KEYDOWN, false, NSEventModifierFlagOption));
        assert(count == 0);
        assert(sendMedia(NX_KEYTYPE_BRIGHTNESS_UP, NX_KEYDOWN, false, 0));
        assert(code == 0x10 && step == 1);
        assert(sendMedia(NX_KEYTYPE_BRIGHTNESS_UP, NX_KEYDOWN, true, 0));
        assert(sendMedia(NX_KEYTYPE_BRIGHTNESS_UP, NX_KEYUP, false, 0));
        assert(count == 2);
        assert(sendMedia(NX_KEYTYPE_SOUND_DOWN, NX_KEYDOWN, false, 0));
        assert(code == 0x62 && step == -1);
        assert(sendMedia(NX_KEYTYPE_MUTE, NX_KEYDOWN, false, 0));
        assert(code == 0x62 && step == 0);
        assert(sendMedia(NX_KEYTYPE_MUTE, NX_KEYDOWN, true, 0));
        assert(count == 4);
        available = false;
        assert(!sendMedia(NX_KEYTYPE_BRIGHTNESS_DOWN, NX_KEYDOWN, false, 0));
        assert(!sendMedia(NX_KEYTYPE_BRIGHTNESS_DOWN, NX_KEYUP, false, 0));
    }
}

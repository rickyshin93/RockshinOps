#import "events_darwin.h"
#import "platform_darwin.h"
#import <os/lock.h>

static os_unfair_lock MBDeliveryTestLock = OS_UNFAIR_LOCK_INIT;
static MBTestDeliveryMode MBDeliveryTestMode = MBTestDeliveryComplete;
static BOOL MBDeliveryTestFrameChanged = YES;
static CFRunLoopRunResult MBLastTestRunLoopResult = 0;

void rockshin_mb_set_test_delivery_mode(MBTestDeliveryMode mode) {
    os_unfair_lock_lock(&MBDeliveryTestLock);
    MBDeliveryTestMode = mode;
    os_unfair_lock_unlock(&MBDeliveryTestLock);
}

void rockshin_mb_set_test_frame_change(BOOL changed) {
    os_unfair_lock_lock(&MBDeliveryTestLock);
    MBDeliveryTestFrameChanged = changed;
    os_unfair_lock_unlock(&MBDeliveryTestLock);
}

BOOL MBTestFrameChangeResult(void) {
    os_unfair_lock_lock(&MBDeliveryTestLock);
    BOOL v = MBDeliveryTestFrameChanged;
    os_unfair_lock_unlock(&MBDeliveryTestLock);
    return v;
}

CFRunLoopRunResult rockshin_mb_last_test_runloop_result(void) {
    os_unfair_lock_lock(&MBDeliveryTestLock);
    CFRunLoopRunResult r = MBLastTestRunLoopResult;
    os_unfair_lock_unlock(&MBDeliveryTestLock);
    return r;
}

typedef struct {
    CGEventRef event;
    pid_t pid;
    uint64_t lifecycleGen;
    int64_t marker;
    CFMachPortRef processTap;
    CFMachPortRef sessionTap;
    BOOL processDisabled;
    BOOL sessionDisabled;
    BOOL loopStopped;
    MBEventDeliveryOutcome outcome;
} MBDelivery;

static CGEventRef MBProcessEvent(CGEventTapProxy proxy, CGEventType type, CGEventRef event, void *context) {
    (void)proxy;
    MBDelivery *delivery = context;
    if (delivery->processDisabled || delivery->loopStopped) return event;
    if (type == kCGEventNull && CGEventGetIntegerValueField(event, kCGEventSourceUserData) == delivery->marker) {
        delivery->processDisabled = YES;
        if (delivery->processTap) CGEventTapEnable(delivery->processTap, false);
        if (MBPostSessionEventIfAllowed(delivery->lifecycleGen, delivery->event)) {
            delivery->outcome.sessionPosted = YES;
        } else {
            delivery->loopStopped = YES;
            CFRunLoopStop(CFRunLoopGetCurrent());
            return NULL;
        }
        return NULL;
    }
    return event;
}

static CGEventRef MBSessionEvent(CGEventTapProxy proxy, CGEventType type, CGEventRef event, void *context) {
    (void)proxy;
    MBDelivery *delivery = context;
    if (delivery->sessionDisabled || delivery->loopStopped) return event;
    if (type == CGEventGetType(delivery->event) && CGEventGetIntegerValueField(event, kCGEventSourceUserData) == delivery->marker) {
        // R8-P2-08: Reject out-of-order session echoes that arrive before Stage 1 (MBProcessEvent)
        // actually posted the event to kCGSessionEventTap.
        if (!delivery->outcome.sessionPosted) {
            return event;
        }
        delivery->sessionDisabled = YES;
        if (delivery->sessionTap) CGEventTapEnable(delivery->sessionTap, false);
        if (MBPostPidEventIfAllowed(delivery->lifecycleGen, delivery->pid, delivery->event)) {
            delivery->outcome.pidPosted = YES;
        }
        delivery->loopStopped = YES;
        CFRunLoopStop(CFRunLoopGetCurrent());
    }
    return event;
}

static void MBDriveTestDeliveryCallbacks(MBDelivery *delivery, CGEventRef wake, MBTestDeliveryMode mode) {
    // R8-P2-08: Drive the EXACT production MBProcessEvent / MBSessionEvent callbacks, marker checks,
    // tap-disable guards, and CFRunLoopStop protocol on a real CFRunLoopSource0 so any breakage in
    // production callbacks immediately fails smoke tests!
    if (mode == MBTestDeliveryTimeoutBeforeSession) return;
    CFRunLoopRef loop = CFRunLoopGetCurrent();
    __block int step = 0;
    CGEventRef wrongWake = CGEventCreate(NULL);
    if (wrongWake) CGEventSetIntegerValueField(wrongWake, kCGEventSourceUserData, delivery->marker ^ 0x55AA);
    // NOTE: On macOS CoreGraphics, CGEventCreateCopy preserves the source's userData and silently
    // ignores subsequent CGEventSetIntegerValueField(..., kCGEventSourceUserData, ...); allocate a
    // fresh event with a NULL source so wrongSess genuinely carries a distinct marker!
    CGEventRef wrongSess = CGEventCreateMouseEvent(NULL, CGEventGetType(delivery->event), CGEventGetLocation(delivery->event), kCGMouseButtonLeft);
    if (wrongSess) CGEventSetIntegerValueField(wrongSess, kCGEventSourceUserData, delivery->marker ^ 0xAA55);

    CFRunLoopPerformBlock(loop, kCFRunLoopDefaultMode, ^{
        if (mode == MBTestDeliveryWrongMarkerOnly) {
            if (wrongWake) MBProcessEvent(NULL, kCGEventNull, wrongWake, delivery);
            return;
        }
        if (mode == MBTestDeliveryWrongMarkerThenComplete) {
            if (wrongWake) MBProcessEvent(NULL, kCGEventNull, wrongWake, delivery);
        }
        if (mode == MBTestDeliveryOutOfOrderAndLateSession) {
            // Out-of-order Stage 2 before Stage 1 MUST be ignored by MBSessionEvent!
            MBSessionEvent(NULL, CGEventGetType(delivery->event), delivery->event, delivery);
        }
        // Stage 1: production MBProcessEvent receives marked wake.
        MBProcessEvent(NULL, kCGEventNull, wake, delivery);
        step = 1;
        if (delivery->loopStopped) return;
        if (mode == MBTestDeliveryTimeoutAfterSession) {
            // Stage 1 posted to session, then Stage 2 times out before arriving.
            return;
        }
        if (mode == MBTestDeliveryWrongStage2MarkerOnly) {
            // R8-P2-08: Stage 1 already succeeded (sessionPosted == YES); now inject a Stage-2 event
            // with the WRONG marker and do NOT stop the RunLoop, proving MBSessionEvent's Stage-2
            // marker guard independently rejects it (neither pidPosted nor CFRunLoopStop fires).
            if (wrongSess) MBSessionEvent(NULL, CGEventGetType(delivery->event), wrongSess, delivery);
            return;
        }
        if (mode == MBTestDeliveryWrongMarkerThenComplete) {
            // Inject wrong Stage-2 marker AFTER Stage 1 succeeded, before delivering the valid Stage-2 echo.
            if (wrongSess) MBSessionEvent(NULL, CGEventGetType(delivery->event), wrongSess, delivery);
        }
        // Stage 2: production MBSessionEvent receives marked session echo (MUST call CFRunLoopStop!).
        MBSessionEvent(NULL, CGEventGetType(delivery->event), delivery->event, delivery);
        step = 2;
        if (mode == MBTestDeliveryOutOfOrderAndLateSession) {
            // Duplicate / late Stage 2 after loopStopped & sessionDisabled MUST be ignored!
            MBSessionEvent(NULL, CGEventGetType(delivery->event), delivery->event, delivery);
        }
    });
    CFRunLoopWakeUp(loop);
    // Keep a short timeout for intentional timeout modes so smoke tests stay fast while
    // proving real production CFRunLoopStop returns kCFRunLoopRunStopped (not TimedOut)!
    CFTimeInterval runTimeout = (mode == MBTestDeliveryTimeoutAfterSession ||
                                 mode == MBTestDeliveryWrongMarkerOnly ||
                                 mode == MBTestDeliveryWrongStage2MarkerOnly) ? 0.02 : 0.25;
    CFRunLoopRunResult runRes = CFRunLoopRunInMode(kCFRunLoopDefaultMode, runTimeout, false);
    os_unfair_lock_lock(&MBDeliveryTestLock);
    MBLastTestRunLoopResult = runRes;
    os_unfair_lock_unlock(&MBDeliveryTestLock);
    (void)step;
    if (wrongWake) CFRelease(wrongWake);
    if (wrongSess) CFRelease(wrongSess);
}

MBEventDeliveryOutcome MBDeliverMenuBarEvent(CGEventRef event, pid_t pid, uint64_t lifecycleGen) {
    MBEventDeliveryOutcome empty = {.sessionPosted = NO, .pidPosted = NO};
    if (!MBInputAllowed(lifecycleGen)) return empty;
    MBDelivery delivery = {
        .event = event,
        .pid = pid,
        .lifecycleGen = lifecycleGen,
        .marker = (int64_t)(uintptr_t)event,
        .outcome = empty,
    };
    CGEventSetIntegerValueField(event, kCGEventSourceUserData, delivery.marker);

    if (MBTestInputSinkActive()) {
        os_unfair_lock_lock(&MBDeliveryTestLock);
        MBTestDeliveryMode mode = MBDeliveryTestMode;
        os_unfair_lock_unlock(&MBDeliveryTestLock);
        CGEventRef wake = CGEventCreate(NULL);
        if (!wake) return empty;
        CGEventSetIntegerValueField(wake, kCGEventSourceUserData, delivery.marker);
        if (MBPostPidEventIfAllowed(lifecycleGen, pid, wake)) {
            MBDriveTestDeliveryCallbacks(&delivery, wake, mode);
        }
        CFRelease(wake);
        return delivery.outcome;
    }

    delivery.processTap = CGEventTapCreateForPid(pid, kCGTailAppendEventTap, kCGEventTapOptionDefault, CGEventMaskBit(kCGEventNull), MBProcessEvent, &delivery);
    delivery.sessionTap = CGEventTapCreate(kCGSessionEventTap, kCGTailAppendEventTap, kCGEventTapOptionListenOnly, CGEventMaskBit(CGEventGetType(event)), MBSessionEvent, &delivery);
    if (!delivery.processTap || !delivery.sessionTap) {
        if (delivery.processTap) { CFMachPortInvalidate(delivery.processTap); CFRelease(delivery.processTap); }
        if (delivery.sessionTap) { CFMachPortInvalidate(delivery.sessionTap); CFRelease(delivery.sessionTap); }
        return empty;
    }
    CFRunLoopRef loop = CFRunLoopGetCurrent();
    CFRunLoopSourceRef processSource = CFMachPortCreateRunLoopSource(NULL, delivery.processTap, 0);
    CFRunLoopSourceRef sessionSource = CFMachPortCreateRunLoopSource(NULL, delivery.sessionTap, 0);
    CFRunLoopAddSource(loop, processSource, kCFRunLoopDefaultMode);
    CFRunLoopAddSource(loop, sessionSource, kCFRunLoopDefaultMode);
    if (MBInputAllowed(lifecycleGen)) {
        CGEventRef wake = CGEventCreate(NULL);
        if (wake) {
            CGEventSetIntegerValueField(wake, kCGEventSourceUserData, delivery.marker);
            if (MBPostPidEventIfAllowed(lifecycleGen, pid, wake)) {
                // A bounded protocol acknowledgement, not a delay added to successful delivery.
                CFRunLoopRunInMode(kCFRunLoopDefaultMode, 0.25, false);
            }
            CFRelease(wake);
        }
    }
    CFRunLoopRemoveSource(loop, processSource, kCFRunLoopDefaultMode);
    CFRunLoopRemoveSource(loop, sessionSource, kCFRunLoopDefaultMode);
    CFMachPortInvalidate(delivery.processTap); CFMachPortInvalidate(delivery.sessionTap);
    CFRelease(processSource); CFRelease(sessionSource);
    CFRelease(delivery.processTap); CFRelease(delivery.sessionTap);
    return delivery.outcome;
}

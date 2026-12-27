#import <ApplicationServices/ApplicationServices.h>
#import <stdint.h>

typedef struct {
    BOOL sessionPosted; // Stage 1: MBProcessEvent posted event to kCGSessionEventTap
    BOOL pidPosted;     // Stage 2: MBSessionEvent posted event to target PID
} MBEventDeliveryOutcome;

typedef enum {
    MBTestDeliveryComplete = 0,
    MBTestDeliveryTimeoutAfterSession = 1,
    MBTestDeliveryTimeoutBeforeSession = 2,
    MBTestDeliveryWrongMarkerThenComplete = 3,
    MBTestDeliveryOutOfOrderAndLateSession = 4,
    MBTestDeliveryWrongMarkerOnly = 5,
    MBTestDeliveryWrongStage2MarkerOnly = 6,
} MBTestDeliveryMode;

// Delivers one status-item event through the owning app and session stream, with acknowledgement,
// verifying the owning lifecycle remains active before each event post and reporting each stage's
// actual delivery status so callers only compensate unpaired MouseDown stages.
MBEventDeliveryOutcome MBDeliverMenuBarEvent(CGEventRef event, pid_t pid, uint64_t lifecycleGen);

void rockshin_mb_set_test_delivery_mode(MBTestDeliveryMode mode);
void rockshin_mb_set_test_frame_change(BOOL changed);
BOOL MBTestFrameChangeResult(void);
CFRunLoopRunResult rockshin_mb_last_test_runloop_result(void);

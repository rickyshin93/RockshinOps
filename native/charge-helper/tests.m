// Unprivileged harness. Only the fake client and in-memory preferences are used.
#import "Limit.h"
#import "PowerMode.h"
#import "SMC.h"
#import "Registration.h"
#include <assert.h>

@interface FakeRegistration : NSObject
@property BOOL removed;
@property NSError *failure;
@property SMAppServiceStatus status;
@property int attempts;
@end

@implementation FakeRegistration
- (BOOL)registerAndReturnError:(NSError **)error {
    self.attempts++;
    if (self.failure) {
        *error = self.failure;
        return NO;
    }
    self.status = SMAppServiceStatusEnabled;
    return YES;
}
- (void)unregisterWithCompletionHandler:(void (^)(NSError *))handler {
    dispatch_async(dispatch_get_global_queue(QOS_CLASS_DEFAULT, 0), ^{
        self.removed = !self.failure;
        handler(self.failure);
    });
}
@end

static void testRegistration(void) {
    NSString *idle = @"\tactive count = 0\n\tstate = not running\n\tparent bundle identifier = fixture\n"
                     @"\tparent bundle version = 0.5.19\n\t\tactive count = 1\n";
    NSString *failed = [[idle stringByReplacingOccurrencesOfString:@"not running" withString:@"spawn scheduled"]
                        stringByAppendingString:@"\tlast exit code = 78: EX_CONFIG\n\tjob state = spawn failed\n"];
    NSString *signingFailed = [failed stringByReplacingOccurrencesOfString:@"last exit code = 78: EX_CONFIG" withString:@"last exit reason = OS_REASON_CODESIGNING"];
    assert(registrationAction(signingFailed, @"fixture", @"0.5.23") == ROCRefresh);
    assert(registrationAction(failed, @"fixture", @"0.5.23") == ROCRefresh);
    assert(registrationAction(failed, @"fixture", @"0.5.19") == ROCRefresh);
    assert(registrationAction(idle, @"fixture", @"0.5.100") == ROCKeep);
    assert(registrationAction(idle, @"fixture", @"0.5.19") == ROCKeep);
    assert(registrationAction(failed, @"fixture", @"0.5.9") == ROCKeep);
    assert(registrationAction(failed, @"other", @"0.5.23") == ROCKeep);
    assert(registrationAction(nil, @"fixture", @"0.5.23") == ROCKeep);
    NSString *active = [idle stringByReplacingOccurrencesOfString:@"not running" withString:@"running"];
    assert(registrationAction(active, @"fixture", @"0.5.23") == ROCKeep);
    assert(registrationAction(active, @"fixture", @"0.5.19") == ROCKeep);
    assert(registrationAction([failed stringByReplacingOccurrencesOfString:@"count = 0" withString:@"count = 1"], @"fixture", @"0.5.23") == ROCDefer);
    FakeRegistration *service = [FakeRegistration new];
    NSError *error = nil;
    assert(unregisterForRepair((id)service, &error) && service.removed && !error);
    service.failure = [NSError errorWithDomain:NSPOSIXErrorDomain code:EPERM userInfo:nil];
    assert(!unregisterForRepair((id)service, &error) && !service.removed && error == service.failure);
    assert(!registerHelper((id)service, YES, ^{ assert(false); }, &error));
    service.failure = [NSError errorWithDomain:SMAppServiceErrorDomain code:EPERM userInfo:nil];
    assert(!registerHelper((id)service, NO, ^{ assert(false); }, &error));
    service.status = SMAppServiceStatusRequiresApproval;
    assert(!registerHelper((id)service, YES, ^{ assert(false); }, &error));
    service.status = SMAppServiceStatusNotRegistered;
    assert(!registerHelper((id)service, YES, ^{ service.status = SMAppServiceStatusRequiresApproval; }, &error));
    assert(service.attempts == 4);
    service.status = SMAppServiceStatusNotRegistered;
    assert(!registerHelper((id)service, YES, ^{}, &error) && service.attempts == 6);
    assert(registerHelper((id)service, YES, ^{ service.failure = nil; }, &error));
    assert(service.attempts == 8 && service.status == SMAppServiceStatusEnabled && !error);
}

typedef struct {
    uint32_t key;
    uint32_t size;
    uint8_t bytes[4];
} FakeSMCEntry;

typedef struct {
    FakeSMCEntry entries[8];
    int count;
    int failWriteAt;
    int failWriteAt2;
    int failWriteCode;
    int failWriteCode2;
    bool mutateOnFailWriteAt;
    uint32_t failReadKey;
    int failReadCode;
    int writes;
} FakeSMC;

static int fakeSMCRead(void *ctx, uint32_t key, uint32_t size, uint8_t *out) {
    FakeSMC *s = (FakeSMC *)ctx;
    if (s->failReadKey != 0 && s->failReadKey == key) {
        return s->failReadCode;
    }
    for (int i = 0; i < s->count; i++) {
        if (s->entries[i].key == key && s->entries[i].size == size) {
            memcpy(out, s->entries[i].bytes, size);
            return ROC_SMC_OK;
        }
    }
    return ROC_SMC_UNSUPPORTED;
}

static int fakeSMCWrite(void *ctx, uint32_t key, uint32_t size, const uint8_t *in) {
    FakeSMC *s = (FakeSMC *)ctx;
    s->writes++;
    if (s->failWriteAt > 0 && s->writes == s->failWriteAt) {
        s->failWriteAt = 0;
        if (s->mutateOnFailWriteAt) {
            s->mutateOnFailWriteAt = false;
            for (int i = 0; i < s->count; i++) {
                if (s->entries[i].key == key && s->entries[i].size == size) {
                    memcpy(s->entries[i].bytes, in, size);
                    break;
                }
            }
        }
        return s->failWriteCode;
    }
    if (s->failWriteAt2 > 0 && s->writes == s->failWriteAt2) {
        s->failWriteAt2 = 0;
        return s->failWriteCode2;
    }
    for (int i = 0; i < s->count; i++) {
        if (s->entries[i].key == key && s->entries[i].size == size) {
            memcpy(s->entries[i].bytes, in, size);
            return ROC_SMC_OK;
        }
    }
    return ROC_SMC_UNSUPPORTED;
}

static void fakeSMCSet(FakeSMC *s, const char k[4], uint32_t size, const uint8_t *bytes) {
    uint32_t key = rocSMCKey(k);
    for (int i = 0; i < s->count; i++) {
        if (s->entries[i].key == key) {
            s->entries[i].size = size;
            memcpy(s->entries[i].bytes, bytes, size);
            return;
        }
    }
    s->entries[s->count].key = key;
    s->entries[s->count].size = size;
    memcpy(s->entries[s->count].bytes, bytes, size);
    s->count++;
}

static void testSMC(void) {
    FakeSMC empty = {0};
    ROCSMCOps emptyOps = {.ctx = &empty, .read = fakeSMCRead, .write = fakeSMCWrite};
    assert(rocSMCDetect(emptyOps) == ROCSMCNone);

    // Firmware-managed limit (bfF0 / bfD0 / bfE0)
    FakeSMC fw = {0};
    uint8_t zero1[1] = {0}, zero4[4] = {0};
    fakeSMCSet(&fw, "bfF0", 1, zero1);
    fakeSMCSet(&fw, "bfD0", 4, zero4);
    fakeSMCSet(&fw, "bfE0", 4, zero4);
    ROCSMCOps fwOps = {.ctx = &fw, .read = fakeSMCRead, .write = fakeSMCWrite};
    assert(rocSMCDetect(fwOps) == ROCSMCFirmware);
    int limit = 0;
    assert(rocSMCReadFirmware(fwOps, &limit) && limit == 100);
    assert(rocSMCWriteFirmware(fwOps, 80, 90, 20) == ROCChanged);
    assert(rocSMCWriteFirmware(fwOps, 19, 100, 20) == ROCUnsupported);
    assert(rocSMCWriteFirmware(fwOps, 80, 100, 20) == ROCSaved);
    assert(rocSMCReadFirmware(fwOps, &limit) && limit == 80);
    uint8_t lower[4] = {0};
    assert(fakeSMCRead(&fw, rocSMCKey("bfE0"), 4, lower) == ROC_SMC_OK && rocReadLE32(lower) == 78);
    // Pre-write read failure must report ROCPreconditionFailed (never wrote hardware).
    FakeSMC missingFW = {0};
    ROCSMCOps missingFWOps = {.ctx = &missingFW, .read = fakeSMCRead, .write = fakeSMCWrite};
    assert(rocSMCWriteFirmware(missingFWOps, 80, 100, 20) == ROCPreconditionFailed && missingFW.writes == 0);
    assert(rocSMCWriteInhibit(missingFWOps, ROCSMCInhibitCHTE, 1, 0) == ROCPreconditionFailed && missingFW.writes == 0);

    // Rollback on mid-sequence write failure preserves previous 80% limit and reports verified rollback.
    fw.writes = 0;
    fw.failWriteAt = 3;
    fw.failWriteCode = ROC_SMC_ERROR;
    assert(rocSMCWriteFirmware(fwOps, 65, 80, 20) == ROCPreconditionFailed);
    assert(rocSMCReadFirmware(fwOps, &limit) && limit == 80);
    // When mid-sequence rollback ALSO fails, return ROCPartialWrite (dirty intermediate state) even if error was unsupported.
    fw.writes = 0;
    fw.failWriteAt = 3;
    fw.failWriteCode = ROC_SMC_UNSUPPORTED;
    fw.failWriteAt2 = 4;
    fw.failWriteCode2 = ROC_SMC_ERROR;
    assert(rocSMCWriteFirmware(fwOps, 65, 80, 20) == ROCPartialWrite);
    // Pre-write metadata read failure (ROC_SMC_PREWRITE_ERROR) MUST return ROCPreconditionFailed, never ROCFailed.
    fw.writes = 0;
    fw.failWriteAt = 1;
    fw.failWriteCode = ROC_SMC_PREWRITE_ERROR;
    uint8_t mode2[1] = {2}, u80[4], l78[4];
    rocWriteLE32(u80, 80);
    rocWriteLE32(l78, 78);
    fakeSMCSet(&fw, "bfF0", 1, mode2);
    fakeSMCSet(&fw, "bfD0", 4, u80);
    fakeSMCSet(&fw, "bfE0", 4, l78);
    assert(rocSMCWriteFirmware(fwOps, 65, 80, 20) == ROCPreconditionFailed);
    // R8-P1-06: Firmware first write (bfF0=0) returns ROC_SMC_ERROR while mutating bfF0=0, then rollback writes bfF0=0 OK
    // and bfD0 rollback fails -> hardware is dirty (100%) and helper MUST return ROCPartialWrite (never ROCFailed)!
    fakeSMCSet(&fw, "bfF0", 1, mode2);
    fakeSMCSet(&fw, "bfD0", 4, u80);
    fakeSMCSet(&fw, "bfE0", 4, l78);
    fw.writes = 0;
    fw.failWriteAt = 1;
    fw.failWriteCode = ROC_SMC_ERROR;
    fw.mutateOnFailWriteAt = true;
    fw.failWriteAt2 = 3; // rollback bfD0 fails after rollback bfF0=0 succeeds
    fw.failWriteCode2 = ROC_SMC_ERROR;
    assert(rocSMCWriteFirmware(fwOps, 65, 80, 20) == ROCPartialWrite);
    assert(rocSMCReadFirmware(fwOps, &limit) && limit == 100);
    // And when first write fails WITHOUT mutating hardware, pre-rollback read verifies intact 80% and avoids destructive rollback!
    fakeSMCSet(&fw, "bfF0", 1, mode2);
    fakeSMCSet(&fw, "bfD0", 4, u80);
    fakeSMCSet(&fw, "bfE0", 4, l78);
    fw.writes = 0;
    fw.failWriteAt = 1;
    fw.failWriteCode = ROC_SMC_ERROR;
    fw.mutateOnFailWriteAt = false;
    assert(rocSMCWriteFirmware(fwOps, 65, 80, 20) == ROCPreconditionFailed && fw.writes == 1);
    assert(rocSMCReadFirmware(fwOps, &limit) && limit == 80);
    // Permission denial maps to ROCUnsupported.
    fw.writes = 0;
    fw.failWriteAt = 1;
    fw.failWriteCode = ROC_SMC_UNSUPPORTED;
    assert(rocSMCWriteFirmware(fwOps, 100, 80, 20) == ROCUnsupported);
    assert(rocSMCWriteFirmware(fwOps, 100, 80, 20) == ROCSaved);
    assert(rocSMCReadFirmware(fwOps, &limit) && limit == 100);

    // CHTE charge inhibit
    FakeSMC chte = {0};
    fakeSMCSet(&chte, "CHTE", 4, zero4);
    ROCSMCOps chteOps = {.ctx = &chte, .read = fakeSMCRead, .write = fakeSMCWrite};
    assert(rocSMCDetect(chteOps) == ROCSMCInhibitCHTE);
    int inhibited = -1;
    assert(rocSMCReadInhibit(chteOps, ROCSMCInhibitCHTE, &inhibited) && inhibited == 0);
    assert(rocSMCWriteInhibit(chteOps, ROCSMCInhibitCHTE, 1, 1) == ROCChanged);
    // R8-P1-04: Pre-write metadata failure returns ROCPreconditionFailed.
    chte.writes = 0;
    chte.failWriteAt = 1;
    chte.failWriteCode = ROC_SMC_PREWRITE_ERROR;
    assert(rocSMCWriteInhibit(chteOps, ROCSMCInhibitCHTE, 1, 0) == ROCPreconditionFailed);
    assert(rocSMCWriteInhibit(chteOps, ROCSMCInhibitCHTE, 1, 0) == ROCSaved);
    assert(rocSMCReadInhibit(chteOps, ROCSMCInhibitCHTE, &inhibited) && inhibited == 1);
    chte.writes = 0;
    chte.failWriteAt = 1;
    chte.failWriteCode = ROC_SMC_UNSUPPORTED;
    assert(rocSMCWriteInhibit(chteOps, ROCSMCInhibitCHTE, 0, -1) == ROCUnsupported);
    assert(rocSMCWriteInhibit(chteOps, ROCSMCInhibitCHTE, 0, -1) == ROCSaved);
    assert(rocSMCReadInhibit(chteOps, ROCSMCInhibitCHTE, &inhibited) && inhibited == 0);

    // M1 Pro, macOS 15.0: AlDente can leave both legacy switches at 01 after quitting.
    int external = -1;
    assert(rocSMCReadSwitches(chteOps, rocSMCDetect(chteOps), &inhibited, &external) && !inhibited && !external);
    uint8_t held[1] = {1};
    fakeSMCSet(&chte, "CH0B", 1, held);
    fakeSMCSet(&chte, "CH0C", 1, held);
    assert(rocSMCReadSwitches(chteOps, rocSMCDetect(chteOps), &inhibited, &external) && !inhibited && external);
    assert(rocSMCWriteInhibit(chteOps, ROCSMCInhibitCHTE, 1, 0) == ROCSaved);
    assert(rocSMCReadSwitches(chteOps, rocSMCDetect(chteOps), &inhibited, &external) && inhibited && external);
    assert(rocSMCWriteInhibit(chteOps, ROCSMCInhibitCHTE, 0, 1) == ROCSaved);
    assert(rocSMCReadSwitches(chteOps, rocSMCDetect(chteOps), &inhibited, &external) && !inhibited && external);
    fakeSMCSet(&chte, "CH0B", 1, zero1);
    assert(rocSMCReadSwitches(chteOps, rocSMCDetect(chteOps), &inhibited, &external) && !inhibited && external);
    fakeSMCSet(&chte, "CH0C", 1, zero1);
    assert(rocSMCReadSwitches(chteOps, rocSMCDetect(chteOps), &inhibited, &external) && !inhibited && !external);
    chte.failReadKey = rocSMCKey("CH0C");
    chte.failReadCode = ROC_SMC_ERROR;
    assert(!rocSMCReadSwitches(chteOps, rocSMCDetect(chteOps), &inhibited, &external));
    chte.failReadKey = rocSMCKey("CHTE");
    assert(rocSMCDetect(chteOps) == ROCSMCNone);

    // CH0B + CH0C charge inhibit with paired write, single-snapshot check, and rollback
    FakeSMC legacy = {0};
    fakeSMCSet(&legacy, "CH0B", 1, zero1);
    fakeSMCSet(&legacy, "CH0C", 1, zero1);
    ROCSMCOps legacyOps = {.ctx = &legacy, .read = fakeSMCRead, .write = fakeSMCWrite};
    assert(rocSMCDetect(legacyOps) == ROCSMCInhibitCH0B);
    assert(rocSMCWriteInhibit(legacyOps, ROCSMCInhibitCH0B, 1, 0) == ROCSaved);
    assert(rocSMCReadInhibit(legacyOps, ROCSMCInhibitCH0B, &inhibited) && inhibited == 1);
    legacy.writes = 0;
    legacy.failWriteAt = 2;
    legacy.failWriteCode = ROC_SMC_ERROR;
    assert(rocSMCWriteInhibit(legacyOps, ROCSMCInhibitCH0B, 0, 1) == ROCPreconditionFailed);
    assert(rocSMCReadInhibit(legacyOps, ROCSMCInhibitCH0B, &inhibited) && inhibited == 1);
    // CH0B written, CH0C unsupported, AND CH0B rollback fails -> MUST return ROCPartialWrite (dirty intermediate state)!
    legacy.writes = 0;
    legacy.failWriteAt = 2;
    legacy.failWriteCode = ROC_SMC_UNSUPPORTED;
    legacy.failWriteAt2 = 3;
    legacy.failWriteCode2 = ROC_SMC_ERROR;
    assert(rocSMCWriteInhibit(legacyOps, ROCSMCInhibitCH0B, 0, 1) == ROCPartialWrite);
    // Restore CH0B back to 0x02 so subsequent tests start cleanly at inhibited=1.
    uint8_t inhByte[1] = {0x02};
    fakeSMCSet(&legacy, "CH0B", 1, inhByte);
    assert(rocSMCWriteInhibit(legacyOps, ROCSMCInhibitCH0B, 0, 1) == ROCSaved);
    assert(rocSMCReadInhibit(legacyOps, ROCSMCInhibitCH0B, &inhibited) && inhibited == 0);

    // N-P1-05 Path A: CH0B writes 2 OK, CH0C mutates 2 AND returns ROC_SMC_ERROR, CH0B rolls back 0 OK, CH0C rollback fails ->
    // MUST return ROCPartialWrite (NEVER ROCPreconditionFailed while CH0C remains 2)!
    fakeSMCSet(&legacy, "CH0B", 1, zero1);
    fakeSMCSet(&legacy, "CH0C", 1, zero1);
    legacy.writes = 0;
    legacy.failWriteAt = 2;
    legacy.failWriteCode = ROC_SMC_ERROR;
    legacy.mutateOnFailWriteAt = true;
    legacy.failWriteAt2 = 4; // write 3 rolls back CH0B, write 4 rolls back CH0C (fails!)
    legacy.failWriteCode2 = ROC_SMC_ERROR;
    assert(rocSMCWriteInhibit(legacyOps, ROCSMCInhibitCH0B, 1, 0) == ROCPartialWrite);
    assert(rocSMCReadInhibit(legacyOps, ROCSMCInhibitCH0B, &inhibited) && inhibited == 1);
    // When CH0C rollback succeeds instead, BOTH CH0B and CH0C are genuinely restored to 0!
    fakeSMCSet(&legacy, "CH0B", 1, zero1);
    fakeSMCSet(&legacy, "CH0C", 1, zero1);
    legacy.writes = 0;
    legacy.failWriteAt = 2;
    legacy.failWriteCode = ROC_SMC_ERROR;
    legacy.mutateOnFailWriteAt = true;
    assert(rocSMCWriteInhibit(legacyOps, ROCSMCInhibitCH0B, 1, 0) == ROCPreconditionFailed);
    assert(rocSMCReadInhibit(legacyOps, ROCSMCInhibitCH0B, &inhibited) && inhibited == 0);

    // N-P1-05 Path B: CH0B=2, CH0C=2; CH0C read returns ROC_SMC_ERROR -> MUST NOT pretend CH0C is absent!
    fakeSMCSet(&legacy, "CH0B", 1, inhByte);
    fakeSMCSet(&legacy, "CH0C", 1, inhByte);
    legacy.writes = 0;
    legacy.failReadKey = rocSMCKey("CH0C");
    legacy.failReadCode = ROC_SMC_ERROR;
    assert(!rocSMCReadInhibit(legacyOps, ROCSMCInhibitCH0B, &inhibited));
    assert(rocSMCWriteInhibit(legacyOps, ROCSMCInhibitCH0B, 0, 1) == ROCPreconditionFailed && legacy.writes == 0);
    legacy.failReadKey = 0;
    // Genuine single-key hardware (only CH0B present, CH0C returns ROC_SMC_UNSUPPORTED) still works!
    FakeSMC singleB = {0};
    fakeSMCSet(&singleB, "CH0B", 1, inhByte);
    ROCSMCOps singleBOps = {.ctx = &singleB, .read = fakeSMCRead, .write = fakeSMCWrite};
    assert(rocSMCReadInhibit(singleBOps, ROCSMCInhibitCH0B, &inhibited) && inhibited == 1);
    assert(rocSMCWriteInhibit(singleBOps, ROCSMCInhibitCH0B, 0, 1) == ROCSaved);
    assert(rocSMCReadInhibit(singleBOps, ROCSMCInhibitCH0B, &inhibited) && inhibited == 0);
}

@interface FakeClient : NSObject
@property int mode, limit;
@property int resumedLimit;
@property NSDictionary *prefs;
@property BOOL failWrite, externalChange, failModeReadAfterDisable;
@property int writes, disableCalls;
@end

@implementation FakeClient
- (BOOL)isMCLSupported { return YES; }
- (NSArray *)availableChargeLimitsWithError:(NSError **)error { return @[@80, @85, @90, @95, @100]; }
- (NSUInteger)isMCLCurrentlyEnabled:(NSError **)error {
    if (self.failModeReadAfterDisable && self.disableCalls > 0) {
        if (error) *error = [NSError errorWithDomain:@"test" code:1 userInfo:nil];
        return 0;
    }
    return self.mode;
}
- (unsigned char)getMCLLimitWithError:(NSError **)error { return self.limit; }
- (BOOL)enableMCL:(NSError **)error {
    self.limit = self.mode == 3 && self.resumedLimit ? self.resumedLimit : 80;
    self.mode = 1;
    self.prefs = @{@"MCLFeatureState": @1, @"mclLimitValue": @(self.limit)};
    return YES;
}
- (BOOL)disableMCL:(NSError **)error { self.disableCalls++; self.mode = 0; self.limit = 100; return YES; }
- (BOOL)temporarilyDisableMCL:(NSError **)error { self.disableCalls++; self.mode = 3; self.limit = 100; return YES; }
- (ROCChargeResult)apply:(int)target from:(int)expected mode:(int)mode {
    return rocSetLimit((ROCChargeRequest){ROCOpPowerUI, target, expected, mode}, (id)self,
        ^{ return self.prefs; }, ^BOOL(NSDictionary *values) {
            self.writes++;
            self.prefs = values;
            if (self.externalChange) self.prefs = @{@"MCLFeatureState": @1, @"mclLimitValue": @90};
            if (self.failWrite) { self.failWrite = NO; return NO; }
            if (self.mode == 1) self.limit = [self.prefs[@"mclLimitValue"] intValue];
            return YES;
        });
}
@end

static void testBatteryMode(void) {
    NSTask *slow = [NSTask new];
    slow.executableURL = [NSURL fileURLWithPath:@"/bin/sleep"];
    slow.arguments = @[@"5"];
    NSTimeInterval start = NSProcessInfo.processInfo.systemUptime;
    assert(!rocRunPowerTask(slow, [NSDate dateWithTimeIntervalSinceNow:0.05]));
    assert(NSProcessInfo.processInfo.systemUptime - start < 2);
    NSTask *failed = [NSTask new];
    failed.executableURL = [NSURL fileURLWithPath:@"/usr/bin/false"];
    assert(!rocRunPowerTask(failed, [NSDate dateWithTimeIntervalSinceNow:2]));
    xpc_object_t msg = xpc_dictionary_create(NULL, NULL, 0);
    xpc_dictionary_set_int64(msg, "op", ROCOpBatteryMode);
    for (int from = -1; from <= 3; ++from) {
        for (int to = -1; to <= 3; ++to) {
            xpc_dictionary_set_int64(msg, "expected", from);
            xpc_dictionary_set_int64(msg, "target", to);
            ROCChargeRequest parsed;
            BOOL valid = (from == 1 && (to == 0 || to == 2)) || (to == 1 && (from == 0 || from == 2));
            assert(rocDecode(msg, &parsed) == valid);
            if (valid) assert(parsed.op == ROCOpBatteryMode && parsed.expected == from && parsed.target == to);
        }
    }
    assert(rocSetBatteryMode(1, 0, ^NSString *(NSArray *args) { (void)args; return nil; }, ^BOOL{ return YES; }) == ROCFailed);
    assert(rocSetBatteryMode(1, 0, ^NSString *(NSArray *args) { (void)args; return @""; }, ^BOOL{ return YES; }) == ROCFailed);
    assert(rocBatteryMode(@"Battery Power:\n sleep 1\nAC Power:\n powermode 1", NULL) == ROCModeUnsupported);
    assert(rocBatteryMode(@"Battery Power:\n no data", NULL) == ROCModeReadFailed);
    assert(rocBatteryMode(@"Battery Power:\n lowpowermode 2", NULL) == ROCModeReadFailed);
    assert(rocBatteryMode(@"Battery Power:\n powermode 1x", NULL) == ROCModeReadFailed);
    for (NSString *key in @[@"powermode", @"lowpowermode"]) {
        int original = [key isEqualToString:@"powermode"] ? 2 : 0;
        __block int mode = original, writes = 0;
        __block BOOL apply = YES;
        ROCPMSet run = ^NSString *(NSArray *args) {
            if ([args.firstObject isEqualToString:@"-g"]) {
                assert(([args isEqual:@[@"-g", @"custom"]]));
                return [NSString stringWithFormat:@"AC Power:\n powermode 1\nBattery Power:\n %@   %d\n", key, mode];
            }
            assert(args.count == 3 && [args[0] isEqual:@"-b"] && [args[1] isEqual:key]);
            if (apply) mode = [args[2] intValue];
            writes++;
            return @"";
        };
        BOOL (^battery)(void) = ^BOOL{ return YES; };
        assert(rocSetBatteryMode(1, original, run, ^BOOL{ return NO; }) == ROCChanged);
        assert(rocSetBatteryMode(1, 1, run, battery) == ROCChanged);
        assert(writes == 0);
        assert(rocSetBatteryMode(1, original, run, battery) == ROCSaved && mode == 1);
        assert(rocSetBatteryMode(original, 1, run, battery) == ROCSaved && mode == original);
        apply = NO;
        assert(rocSetBatteryMode(1, original, run, battery) == ROCFailed && writes == 3);
    }
}

int main(void) {
    @autoreleasepool {
        ROCChargeRequest decoded;
        xpc_object_t probe = xpc_dictionary_create(NULL, NULL, 0);
        xpc_dictionary_set_int64(probe, "op", ROCOpProbe);
        assert(rocIsProbe(probe) && !rocDecode(probe, &decoded));
        xpc_dictionary_set_int64(probe, "target", 75);
        xpc_dictionary_set_int64(probe, "expected", 100);
        assert(!rocIsProbe(probe) && !rocDecode(probe, &decoded));
        xpc_object_t msg = xpc_dictionary_create(NULL, NULL, 0);
        xpc_dictionary_set_int64(msg, "target", 75);
        xpc_dictionary_set_int64(msg, "expected", 100);
        assert(!rocDecode(msg, &decoded));
        xpc_dictionary_set_string(msg, "mode", "0");
        assert(!rocDecode(msg, &decoded));
        xpc_dictionary_set_int64(msg, "mode", 0);
        assert(rocDecode(msg, &decoded) && decoded.target == 75 && decoded.expected == 100 && decoded.mode == 0);
        for (NSNumber *bad in @[@(-1), @19, @100, @(INT64_MAX)]) {
            xpc_dictionary_set_int64(msg, "target", bad.longLongValue);
            assert(!rocDecode(msg, &decoded));
        }
        xpc_dictionary_set_int64(msg, "target", 20);
        xpc_dictionary_set_int64(msg, "mode", 1);
        assert(!rocDecode(msg, &decoded));
        xpc_dictionary_set_int64(msg, "expected", 75);
        assert(rocDecode(msg, &decoded));
        xpc_dictionary_set_string(msg, "command", "forbidden");
        assert(!rocDecode(msg, &decoded));

        FakeClient *resume = [FakeClient new];
        resume.prefs = @{@"MCLFeatureState": @3, @"mclLimitValue": @75};
        resume.resumedLimit = 75;
        [resume temporarilyDisableMCL:NULL];
        resume.failModeReadAfterDisable = YES;
        assert([resume apply:75 from:100 mode:3] == ROCPreconditionFailed && resume.mode == 3);
        resume.failModeReadAfterDisable = NO;
        assert([resume apply:75 from:100 mode:3] == ROCSaved && resume.limit == 75 && resume.writes == 0);

        FakeClient *client = [FakeClient new];
        client.limit = 100;
        client.prefs = @{};
        assert([client apply:75 from:100 mode:0] == ROCSaved && client.limit == 75);
        assert([client apply:73 from:75 mode:1] == ROCSaved && client.limit == 73);
        assert([client apply:72 from:75 mode:1] == ROCChanged);
        assert([client apply:90 from:73 mode:1] == ROCUnsupported);
        assert(client.writes == 2);
        client.failWrite = YES;
        assert([client apply:72 from:73 mode:1] == ROCPreconditionFailed && client.limit == 73 && client.writes == 4);
        [client temporarilyDisableMCL:NULL];
        client.failWrite = YES;
        assert([client apply:73 from:100 mode:3] == ROCPreconditionFailed && client.mode == 3 && client.limit == 100);
        assert([client apply:73 from:100 mode:3] == ROCSaved && client.limit == 73);
        client.externalChange = client.failWrite = YES;
        assert([client apply:72 from:73 mode:1] == ROCChanged);
        assert([client.prefs[@"mclLimitValue"] intValue] == 90 && client.writes == 8);
        assert([client apply:70 from:73 mode:1] == ROCChanged && client.writes == 8);
        // Pre-write nil readPrefs returns ROCPreconditionFailed without writing hardware.
        int preWrites = client.writes;
        assert(rocSetLimit((ROCChargeRequest){ROCOpPowerUI, 70, 73, 1}, (id)client,
            ^NSDictionary *{ return nil; }, ^BOOL(NSDictionary *v) { (void)v; client.writes++; return YES; }) == ROCPreconditionFailed);
        assert(client.writes == preWrites);
        // R8-P1-05: Post-write active limit confirmed at target, then readPrefs() returns nil -> MUST return ROCFailed (uncertain), NEVER ROCChanged!
        client.mode = 1; client.limit = 80;
        client.prefs = @{@"MCLFeatureState": @1, @"mclLimitValue": @80};
        __block int readsP105 = 0;
        ROCChargeResult resP105 = rocSetLimit((ROCChargeRequest){ROCOpPowerUI, 75, 80, 1}, (id)client,
            ^NSDictionary *{
                readsP105++;
                if (readsP105 == 1) return client.prefs;
                return nil;
            },
            ^BOOL(NSDictionary *values) {
                client.prefs = values;
                client.limit = 75;
                return YES;
            });
        assert(resP105 == ROCFailed && client.limit == 75);

        // R8-P1-05 (rollback active-state read error): disableMCL runs, then isMCLCurrentlyEnabled returns NSError ->
        // MUST return ROCPartialWrite (NEVER ROCPreconditionFailed)!
        FakeClient *cErr = [FakeClient new];
        cErr.mode = 0; cErr.limit = 100; cErr.prefs = @{};
        cErr.failWrite = YES;
        cErr.failModeReadAfterDisable = YES;
        assert([cErr apply:75 from:100 mode:0] == ROCPartialWrite);

        // R8-P1-09 (external active limit changed while prefs stayed at 75): MUST return ROCChanged WITHOUT rolling back!
        FakeClient *cExt = [FakeClient new];
        cExt.mode = 0; cExt.limit = 100; cExt.prefs = @{};
        ROCChargeResult resExt = rocSetLimit((ROCChargeRequest){ROCOpPowerUI, 75, 100, 0}, (id)cExt,
            ^{ return cExt.prefs; },
            ^BOOL(NSDictionary *values) {
                cExt.writes++;
                cExt.prefs = values;
                // Simulate external tool changing active limit to 85 while prefs stay 75.
                cExt.mode = 1;
                cExt.limit = 85;
                return NO;
            });
        assert(resExt == ROCChanged && cExt.disableCalls == 0 && cExt.limit == 85 && cExt.writes == 1);

        // Decode SMC firmware and inhibit XPC requests
        xpc_object_t smcMsg = xpc_dictionary_create(NULL, NULL, 0);
        xpc_dictionary_set_int64(smcMsg, "op", ROCOpSMCFirmware);
        xpc_dictionary_set_int64(smcMsg, "target", 80);
        xpc_dictionary_set_int64(smcMsg, "expected", 100);
        assert(rocDecode(smcMsg, &decoded) && decoded.op == ROCOpSMCFirmware && decoded.target == 80 && decoded.expected == 100);
        xpc_dictionary_set_int64(smcMsg, "target", 100);
        xpc_dictionary_set_int64(smcMsg, "expected", 80);
        assert(rocDecode(smcMsg, &decoded) && decoded.target == 100);
        xpc_dictionary_set_int64(smcMsg, "target", 19);
        assert(!rocDecode(smcMsg, &decoded));
        xpc_dictionary_set_int64(smcMsg, "op", ROCOpSMCInhibit);
        xpc_dictionary_set_int64(smcMsg, "target", 1);
        xpc_dictionary_set_int64(smcMsg, "expected", 0);
        assert(rocDecode(smcMsg, &decoded) && decoded.op == ROCOpSMCInhibit && decoded.target == 1 && decoded.expected == 0);
        xpc_dictionary_set_int64(smcMsg, "target", 0);
        xpc_dictionary_set_int64(smcMsg, "expected", -1);
        assert(rocDecode(smcMsg, &decoded) && decoded.target == 0 && decoded.expected == -1);
        xpc_dictionary_set_int64(smcMsg, "target", 2);
        assert(!rocDecode(smcMsg, &decoded));

        testRegistration();
        testBatteryMode();
        testSMC();
    }
}

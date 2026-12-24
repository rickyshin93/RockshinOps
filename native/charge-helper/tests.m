// Unprivileged harness. Only the fake client and in-memory preferences are used.
#import "Limit.h"
#import "PowerMode.h"
#import "SMC.h"
#include <assert.h>

typedef struct {
    uint32_t key;
    uint32_t size;
    uint8_t bytes[4];
} FakeSMCEntry;

typedef struct {
    FakeSMCEntry entries[8];
    int count;
    int failWriteAt;
    int failWriteCode;
    int writes;
} FakeSMC;

static int fakeSMCRead(void *ctx, uint32_t key, uint32_t size, uint8_t *out) {
    FakeSMC *s = (FakeSMC *)ctx;
    for (int i = 0; i < s->count; i++) {
        if (s->entries[i].key == key && s->entries[i].size == size) {
            memcpy(out, s->entries[i].bytes, size);
            return ROC_SMC_OK;
        }
    }
    return ROC_SMC_ERROR;
}

static int fakeSMCWrite(void *ctx, uint32_t key, uint32_t size, const uint8_t *in) {
    FakeSMC *s = (FakeSMC *)ctx;
    s->writes++;
    if (s->failWriteAt > 0 && s->writes == s->failWriteAt) {
        s->failWriteAt = 0;
        return s->failWriteCode;
    }
    for (int i = 0; i < s->count; i++) {
        if (s->entries[i].key == key && s->entries[i].size == size) {
            memcpy(s->entries[i].bytes, in, size);
            return ROC_SMC_OK;
        }
    }
    return ROC_SMC_ERROR;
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
    // Rollback on mid-sequence write failure preserves previous 80% limit.
    fw.writes = 0;
    fw.failWriteAt = 3;
    fw.failWriteCode = ROC_SMC_ERROR;
    assert(rocSMCWriteFirmware(fwOps, 65, 80, 20) == ROCFailed);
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
    assert(rocSMCWriteInhibit(chteOps, ROCSMCInhibitCHTE, 1, 0) == ROCSaved);
    assert(rocSMCReadInhibit(chteOps, ROCSMCInhibitCHTE, &inhibited) && inhibited == 1);
    chte.writes = 0;
    chte.failWriteAt = 1;
    chte.failWriteCode = ROC_SMC_UNSUPPORTED;
    assert(rocSMCWriteInhibit(chteOps, ROCSMCInhibitCHTE, 0, -1) == ROCUnsupported);
    assert(rocSMCWriteInhibit(chteOps, ROCSMCInhibitCHTE, 0, -1) == ROCSaved);
    assert(rocSMCReadInhibit(chteOps, ROCSMCInhibitCHTE, &inhibited) && inhibited == 0);

    // CH0B + CH0C charge inhibit with paired write and rollback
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
    assert(rocSMCWriteInhibit(legacyOps, ROCSMCInhibitCH0B, 0, 1) == ROCFailed);
    assert(rocSMCReadInhibit(legacyOps, ROCSMCInhibitCH0B, &inhibited) && inhibited == 1);
    assert(rocSMCWriteInhibit(legacyOps, ROCSMCInhibitCH0B, 0, 1) == ROCSaved);
    assert(rocSMCReadInhibit(legacyOps, ROCSMCInhibitCH0B, &inhibited) && inhibited == 0);
}

@interface FakeClient : NSObject
@property int mode, limit;
@property NSDictionary *prefs;
@property BOOL failWrite, externalChange;
@property int writes;
@end

@implementation FakeClient
- (BOOL)isMCLSupported { return YES; }
- (NSArray *)availableChargeLimitsWithError:(NSError **)error { return @[@80, @85, @90, @95, @100]; }
- (NSUInteger)isMCLCurrentlyEnabled:(NSError **)error { return self.mode; }
- (unsigned char)getMCLLimitWithError:(NSError **)error { return self.limit; }
- (BOOL)enableMCL:(NSError **)error {
    self.mode = 1;
    self.limit = 80;
    self.prefs = @{@"MCLFeatureState": @1, @"mclLimitValue": @80};
    return YES;
}
- (BOOL)disableMCL:(NSError **)error { self.mode = 0; self.limit = 100; return YES; }
- (BOOL)temporarilyDisableMCL:(NSError **)error { self.mode = 3; self.limit = 100; return YES; }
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

        FakeClient *client = [FakeClient new];
        client.limit = 100;
        client.prefs = @{};
        assert([client apply:75 from:100 mode:0] == ROCSaved && client.limit == 75);
        assert([client apply:73 from:75 mode:1] == ROCSaved && client.limit == 73);
        assert([client apply:72 from:75 mode:1] == ROCChanged);
        assert([client apply:90 from:73 mode:1] == ROCUnsupported);
        assert(client.writes == 2);
        client.failWrite = YES;
        assert([client apply:72 from:73 mode:1] == ROCFailed && client.limit == 73 && client.writes == 4);
        [client temporarilyDisableMCL:NULL];
        client.failWrite = YES;
        assert([client apply:73 from:100 mode:3] == ROCFailed && client.mode == 3 && client.limit == 100);
        assert([client apply:73 from:100 mode:3] == ROCSaved && client.limit == 73);
        client.externalChange = client.failWrite = YES;
        assert([client apply:72 from:73 mode:1] == ROCChanged);
        assert([client.prefs[@"mclLimitValue"] intValue] == 90 && client.writes == 8);
        assert([client apply:70 from:73 mode:1] == ROCChanged && client.writes == 8);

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

        testBatteryMode();
        testSMC();
    }
}

#import "../../battery_helper_protocol_darwin.h"
#import "PowerUI.h"

typedef struct { ROCChargeOp op; int target, expected, mode; } ROCChargeRequest;

static BOOL rocIsProbe(xpc_object_t message) {
    return xpc_dictionary_get_count(message) == 1 && xpc_dictionary_get_int64(message, "op") == ROCOpProbe;
}

static BOOL rocDecode(xpc_object_t message, ROCChargeRequest *request) {
    if (xpc_get_type(message) != XPC_TYPE_DICTIONARY || xpc_dictionary_get_count(message) != 3) return NO;
    xpc_object_t opField = xpc_dictionary_get_value(message, "op");
    if (opField) {
        for (const char **key = (const char *[]){"op", "target", "expected", NULL}; *key; key++) {
            xpc_object_t field = xpc_dictionary_get_value(message, *key);
            if (!field || xpc_get_type(field) != XPC_TYPE_INT64) return NO;
        }
        int64_t op = xpc_dictionary_get_int64(message, "op");
        int64_t target = xpc_dictionary_get_int64(message, "target");
        int64_t expected = xpc_dictionary_get_int64(message, "expected");
        if (op == ROCOpBatteryMode) {
            if (target < ROCModeAutomatic || target > ROCModeHigh || expected < ROCModeAutomatic ||
                expected > ROCModeHigh || (target == ROCModeLow) == (expected == ROCModeLow)) return NO;
            *request = (ROCChargeRequest){ROCOpBatteryMode, (int)target, (int)expected, 0};
            return YES;
        }
        if (op == ROCOpSMCFirmware) {
            if (target < ROC_MIN_CHARGE || target > 100 || expected < 1 || expected > 100 || target == expected) return NO;
            *request = (ROCChargeRequest){ROCOpSMCFirmware, (int)target, (int)expected, 0};
            return YES;
        }
        if (op == ROCOpSMCInhibit) {
            if ((target != 0 && target != 1) || (expected != -1 && expected != 0 && expected != 1)) return NO;
            *request = (ROCChargeRequest){ROCOpSMCInhibit, (int)target, (int)expected, 0};
            return YES;
        }
        return NO;
    }
    for (const char **key = (const char *[]){"target", "expected", "mode", NULL}; *key; key++) {
        xpc_object_t field = xpc_dictionary_get_value(message, *key);
        if (!field || xpc_get_type(field) != XPC_TYPE_INT64) return NO;
    }
    int64_t target = xpc_dictionary_get_int64(message, "target");
    int64_t expected = xpc_dictionary_get_int64(message, "expected");
    int64_t mode = xpc_dictionary_get_int64(message, "mode");
    if (target < ROC_MIN_CHARGE || target >= 100 || target == expected) return NO;
    if (mode == 1) {
        if (expected < ROC_MIN_CHARGE || expected >= 100) return NO;
    } else if ((mode != 0 && mode != 3) || expected != 100) return NO;
    *request = (ROCChargeRequest){ROCOpPowerUI, (int)target, (int)expected, (int)mode};
    return YES;
}

static int rocActiveLimit(id<ROCChargeClient> client) {
    NSError *error = nil;
    NSUInteger mode = [client isMCLCurrentlyEnabled:&error];
    if (error || mode != 1) return 0;
    int current = [client getMCLLimitWithError:&error];
    return error ? 0 : current;
}

// The caller supplies only integers. The preference domain, keys and notification
// are fixed here. The operations are injected for non-privileged regression tests.
static ROCChargeResult rocSetLimit(ROCChargeRequest request, id<ROCChargeClient> client,
                                  NSDictionary *(^readPrefs)(void), BOOL (^writePrefs)(NSDictionary *)) {
    if (![client isMCLSupported] || ![client respondsToSelector:@selector(enableMCL:)]) return ROCUnsupported;
    NSError *error = nil;
    NSArray *levels = [client availableChargeLimitsWithError:&error];
    if (error || !levels.count || [levels containsObject:@(request.target)]) return ROCUnsupported;
    NSDictionary *previous = readPrefs();
    if (!previous) return ROCFailed;
    if ([client isMCLCurrentlyEnabled:&error] != (NSUInteger)request.mode || error ||
        [client getMCLLimitWithError:&error] != request.expected || error) return ROCChanged;
    if (request.mode == 1 && ([previous[@"MCLFeatureState"] intValue] != 1 ||
        [previous[@"mclLimitValue"] intValue] != request.expected)) return ROCChanged;

    int (^savedLimit)(void) = ^int {
        NSDictionary *prefs = readPrefs();
        return [prefs[@"MCLFeatureState"] intValue] == 1 ? [prefs[@"mclLimitValue"] intValue] : 0;
    };
    BOOL enabling = request.mode != 1;
    if (enabling) {
        if (![client enableMCL:&error] || error) return ROCFailed;
        // PowerUI queues an initial 80% write. It must land before the custom limit.
        BOOL ready = NO;
        for (int i = 0; i < 20; i++) {
            [NSThread sleepForTimeInterval:0.1];
            if (rocActiveLimit(client) == 80 && savedLimit() == 80) { ready = YES; break; }
        }
        if (!ready) {
            // Restore a partial enable only if the saved policy is still ours.
            NSDictionary *now = readPrefs();
            if (rocActiveLimit(client) == 80 && [now isEqual:previous]) {
                if (request.mode == 0) [client disableMCL:&error];
                else [client temporarilyDisableMCL:&error];
            }
            return ROCFailed;
        }
    }
    BOOL written = writePrefs(@{@"MCLFeatureState": @1, @"mclLimitValue": @(request.target)});
    if (written) {
        for (int i = 0; i < 20; i++) {
            [NSThread sleepForTimeInterval:0.1];
            if (rocActiveLimit(client) == request.target)
                return savedLimit() == request.target ? ROCSaved : ROCChanged;
        }
    }
    // Roll back only our own write, never overwrite a concurrent external change.
    int current = savedLimit();
    if (current != request.target && !(enabling && current == 80 && rocActiveLimit(client) == 80)) return ROCChanged;
    if (request.mode == 0) [client disableMCL:&error];
    else if (request.mode == 3) [client temporarilyDisableMCL:&error];
    writePrefs(previous);
    return ROCFailed;
}

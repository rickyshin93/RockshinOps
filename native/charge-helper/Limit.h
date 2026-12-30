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

static BOOL rocReadActiveState(id<ROCChargeClient> client, int *outMode, int *outLimit) {
    NSError *error = nil;
    NSUInteger mode = [client isMCLCurrentlyEnabled:&error];
    if (error) return NO;
    if (mode != 1) {
        *outMode = (int)mode;
        *outLimit = 0;
        return YES;
    }
    int current = [client getMCLLimitWithError:&error];
    if (error) return NO;
    *outMode = 1;
    *outLimit = current;
    return YES;
}

static int rocActiveLimit(id<ROCChargeClient> client) {
    int mode = -1, limit = 0;
    if (!rocReadActiveState(client, &mode, &limit)) return -1;
    return mode == 1 ? limit : 0;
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
    if (!previous) return ROCPreconditionFailed;
    NSUInteger currentMode = [client isMCLCurrentlyEnabled:&error];
    if (error) return ROCPreconditionFailed;
    if (currentMode != (NSUInteger)request.mode) return ROCChanged;
    int currentLimit = [client getMCLLimitWithError:&error];
    if (error) return ROCPreconditionFailed;
    if (currentLimit != request.expected) return ROCChanged;
    if (request.mode == 1 && ([previous[@"MCLFeatureState"] intValue] != 1 ||
        [previous[@"mclLimitValue"] intValue] != request.expected)) return ROCChanged;

    BOOL (^readSavedLimit)(int *) = ^BOOL(int *outLimit) {
        NSDictionary *prefs = readPrefs();
        if (!prefs) return NO;
        *outLimit = [prefs[@"MCLFeatureState"] intValue] == 1 ? [prefs[@"mclLimitValue"] intValue] : 0;
        return YES;
    };
    BOOL enabling = request.mode != 1;
    if (enabling) {
        if (![client enableMCL:&error] || error) return ROCFailed;
        // Wait for the initial 80% write unless ending a temporary override
        // has already restored the target in both PowerUI and preferences.
        BOOL ready = NO;
        for (int i = 0; i < 20; i++) {
            [NSThread sleepForTimeInterval:0.1];
            int savedNow = 0;
            int active = rocActiveLimit(client);
            if (request.mode == 3 && active == request.target && readSavedLimit(&savedNow) && savedNow == active) return ROCSaved;
            if (active == 80 && readSavedLimit(&savedNow) && savedNow == 80) { ready = YES; break; }
        }
        if (!ready) {
            // Restore a partial enable only if BOTH live active state and saved prefs are still ours.
            NSDictionary *now = readPrefs();
            int curMode = -1, curLimit = 0;
            if (now && rocReadActiveState(client, &curMode, &curLimit) &&
                curMode == 1 && curLimit == 80 && [now isEqual:previous]) {
                BOOL modeOK = (request.mode == 0) ? ([client disableMCL:&error] && !error)
                                                  : ([client temporarilyDisableMCL:&error] && !error);
                int afterMode = -1, afterLimit = 0;
                // R8-P1-05: Require a successful active-state query matching exact original mode!
                if (modeOK && rocReadActiveState(client, &afterMode, &afterLimit) && afterMode == request.mode) {
                    return ROCPreconditionFailed;
                }
                return ROCPartialWrite;
            }
            return ROCFailed;
        }
    }
    BOOL written = writePrefs(@{@"MCLFeatureState": @1, @"mclLimitValue": @(request.target)});
    if (written) {
        for (int i = 0; i < 20; i++) {
            [NSThread sleepForTimeInterval:0.1];
            if (rocActiveLimit(client) == request.target) {
                int savedNow = 0;
                // R8-P1-05: Unreadable preferences after confirmed active limit MUST report uncertain failure,
                // never ROCChanged (which would wrongly classify a landed write as a definitive rejection).
                if (!readSavedLimit(&savedNow)) return ROCFailed;
                return savedNow == request.target ? ROCSaved : ROCChanged;
            }
        }
    }
    // R8-P1-09: Roll back ONLY when BOTH saved prefs AND active PowerUI policy are proven to be ours;
    // never overwrite a concurrent external change to either saved prefs or active limit!
    int current = 0;
    if (!readSavedLimit(&current)) return ROCFailed;
    int activeMode = -1, activeLimit = 0;
    if (!rocReadActiveState(client, &activeMode, &activeLimit)) return ROCFailed;
    BOOL prefOurs = (current == request.target) || (enabling && current == 80);
    BOOL activeOurs = NO;
    if (enabling) {
        activeOurs = (activeMode == 1 && (activeLimit == request.target || activeLimit == 80)) ||
                     (activeMode == request.mode);
    } else {
        activeOurs = (activeMode == 1 && (activeLimit == request.target || activeLimit == request.expected));
    }
    if (!prefOurs || !activeOurs) return ROCChanged;
    BOOL modeOK = YES;
    if (request.mode == 0) modeOK = [client disableMCL:&error] && !error;
    else if (request.mode == 3) modeOK = [client temporarilyDisableMCL:&error] && !error;
    BOOL prefOK = writePrefs(previous);
    if (modeOK && prefOK) {
        NSDictionary *after = readPrefs();
        int afterMode = -1, afterLimit = 0;
        // R8-P1-05: Active-state query error MUST NEVER masquerade as restored-to-off (0).
        BOOL activeReadOK = rocReadActiveState(client, &afterMode, &afterLimit);
        BOOL activeOK = activeReadOK && (request.mode == 1
            ? (afterMode == 1 && afterLimit == request.expected)
            : (afterMode == request.mode));
        if (after && [after isEqual:previous] && activeOK) {
            return ROCPreconditionFailed;
        }
    }
    return ROCPartialWrite;
}

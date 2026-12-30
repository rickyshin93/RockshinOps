#import <ServiceManagement/ServiceManagement.h>
#import "../../battery_helper_protocol_darwin.h"
#import "../../native/charge-helper/PowerMode.h"

int roc_read_battery_mode(int timeout) {
    @autoreleasepool {
        return rocBatteryMode(rocPMSet(@[@"-g", @"custom"], [NSDate dateWithTimeIntervalSinceNow:timeout]), NULL);
    }
}

static SMAppService *chargeService(void) {
    return [SMAppService daemonServiceWithPlistName:@ROC_CHARGE_ID ".plist"];
}

// The registrar runs as the current user. Its own bundle identity lets macOS
// approve a new signing channel without modifying another app's registration.
static NSInteger registrarStatus(NSString *action, NSString **failure) {
    NSString *path = [NSBundle.mainBundle.bundlePath stringByAppendingPathComponent:@"Contents/Helpers/RockshinOps Charge.app"];
    NSString *requirement = rocPeerRequirement(rocRegistrarIdentifier());
    SecStaticCodeRef code = NULL;
    SecRequirementRef rule = NULL;
    OSStatus status = requirement ? SecRequirementCreateWithString((__bridge CFStringRef)requirement, kSecCSDefaultFlags, &rule) : errSecCSUnsigned;
    if (status == errSecSuccess) status = SecStaticCodeCreateWithPath((__bridge CFURLRef)[NSURL fileURLWithPath:path], kSecCSDefaultFlags, &code);
    if (status == errSecSuccess) status = SecStaticCodeCheckValidity(code, kSecCSStrictValidate, rule);
    if (rule) CFRelease(rule);
    if (code) CFRelease(code);
    if (status != errSecSuccess) {
        if (failure) *failure = [NSString stringWithFormat:@"Charge registrar signature: %d", (int)status];
        return -1;
    }
    NSTask *task = [[[NSTask alloc] init] autorelease];
    task.executableURL = [NSURL fileURLWithPath:[path stringByAppendingPathComponent:@"Contents/MacOS/registrar"]];
    task.arguments = @[action];
    NSPipe *output = [NSPipe pipe];
    task.standardOutput = output;
    task.standardError = output;
    NSError *error = nil;
    if (![task launchAndReturnError:&error]) {
        if (failure) *failure = error.description;
        return -1;
    }
    NSData *data = [output.fileHandleForReading readDataToEndOfFile];
    [task waitUntilExit];
    NSInteger result = task.terminationStatus;
    if (task.terminationReason == NSTaskTerminationReasonExit &&
        ((result >= 0 && result <= 3) || (result == ROC_REGISTRAR_DEFERRED && [action isEqualToString:@"refresh"]))) return result;
    if (failure) *failure = [[[NSString alloc] initWithData:data encoding:NSUTF8StringEncoding] autorelease] ?: @"Charge registrar failed";
    return -1;
}

// Charge policy access is serialized by the Go charge controller. Cache only
// display reads; enable, disable and XPC writes always check current status.
static NSTimeInterval lastScopedCheck;
static NSInteger lastScopedStatus = -1;
static NSInteger scopedStatus(int interval) {
    NSTimeInterval now = NSProcessInfo.processInfo.systemUptime;
    if (lastScopedCheck == 0 || now - lastScopedCheck >= interval) {
        lastScopedStatus = registrarStatus(@"status", NULL);
        lastScopedCheck = now;
    }
    return lastScopedStatus;
}

const char *roc_charge_helper_status(int interval) {
    @autoreleasepool {
        if (!rocSigningFingerprint()) {
            NSString *path = [NSBundle.mainBundle.bundlePath stringByAppendingPathComponent:@"Contents/Library/LaunchDaemons/" ROC_CHARGE_ID ".plist"];
            return [NSFileManager.defaultManager fileExistsAtPath:path] ? "missing" : "manual";
        }
        NSInteger scoped = scopedStatus(interval);
        if (scoped == SMAppServiceStatusEnabled) return "enabled";
        SMAppServiceStatus legacy = chargeService().status;
        if (legacy == SMAppServiceStatusEnabled) return "legacy";
        switch (scoped) {
            case SMAppServiceStatusRequiresApproval: return "approval";
            case SMAppServiceStatusNotRegistered:
            case SMAppServiceStatusNotFound:
                return legacy == SMAppServiceStatusRequiresApproval ? "approval" : "off";
            default: return "missing";
        }
    }
}

char *roc_configure_charge_helper(bool enable, bool repair) {
    @autoreleasepool {
        SMAppService *legacy = chargeService();
        SMAppServiceStatus status = legacy.status;
        BOOL repairScoped = repair && scopedStatus(0) == SMAppServiceStatusEnabled;
        if (enable && !repair && status == SMAppServiceStatusEnabled) return NULL;
        // Migrate a broken legacy registration to the certificate-scoped service.
        if ((!enable && (status == SMAppServiceStatusEnabled || status == SMAppServiceStatusRequiresApproval)) ||
            (repair && !repairScoped && status == SMAppServiceStatusEnabled)) {
            NSError *error = nil;
            if (![legacy unregisterAndReturnError:&error]) return strdup(error.description.UTF8String ?: "SMAppService.unregister");
        }
        NSString *failure = nil;
        NSInteger result = registrarStatus(repairScoped ? @"repair" : enable ? @"enable" : @"disable", &failure);
        lastScopedCheck = 0;
        if (result == SMAppServiceStatusRequiresApproval && enable) {
            [SMAppService openSystemSettingsLoginItems];
            return NULL;
        }
        if ((enable && result == SMAppServiceStatusEnabled) ||
            (!enable && (result == SMAppServiceStatusNotRegistered || result == SMAppServiceStatusNotFound))) return NULL;
        return strdup(failure.UTF8String ?: "SMAppService.status");
    }
}

// uncertainKind: 0 = definite, 1 = interrupted/uncertain, 2 = timed out (helper serial queue may still be executing!)
static int exchangeChargeXPC(NSString *service, xpc_object_t message, int timeoutSeconds, int *uncertainKind) {
    NSString *helper = rocPeerRequirement(service);
    if (!helper) return ROCOffline;
    xpc_connection_t connection = xpc_connection_create_mach_service(service.UTF8String, NULL, XPC_CONNECTION_MACH_SERVICE_PRIVILEGED);
    if (!connection) return ROCOffline;
    if (xpc_connection_set_peer_code_signing_requirement(connection, helper.UTF8String)) {
        xpc_connection_cancel(connection);
        xpc_release(connection);
        return ROCOffline;
    }
    xpc_connection_set_event_handler(connection, ^(xpc_object_t event) {});
    xpc_connection_activate(connection);
    dispatch_semaphore_t done = dispatch_semaphore_create(0);
    dispatch_retain(done); // The reply may arrive after the deadline.
    __block int result = ROCOffline;
    __block int replyKind = 0;
    xpc_connection_send_message_with_reply(connection, message, dispatch_get_global_queue(QOS_CLASS_USER_INITIATED, 0), ^(xpc_object_t reply) {
        if (xpc_get_type(reply) == XPC_TYPE_DICTIONARY) {
            result = (int)xpc_dictionary_get_int64(reply, "result");
        } else if (reply == XPC_ERROR_CONNECTION_INTERRUPTED) {
            // Daemon was reachable and crashed/disconnected mid-request; write may have landed.
            replyKind = 1;
        }
        dispatch_semaphore_signal(done);
        dispatch_release(done);
    });
    long timeout = dispatch_semaphore_wait(done, dispatch_time(DISPATCH_TIME_NOW, timeoutSeconds * NSEC_PER_SEC));
    xpc_connection_cancel(connection);
    xpc_release(connection);
    dispatch_release(done);
    if (timeout) {
        if (uncertainKind) *uncertainKind = 2;
        return ROCOffline;
    }
    if (uncertainKind) *uncertainKind = replyKind;
    return result;
}

static int probeService(NSString *service, int timeout) {
    xpc_object_t message = xpc_dictionary_create(NULL, NULL, 0);
    xpc_dictionary_set_int64(message, "op", ROCOpProbe);
    int result = exchangeChargeXPC(service, message, timeout, NULL);
    xpc_release(message);
    return result;
}

// Never replay a write. A signed, read-only probe is the only operation that
// may be repeated after launchd confirms the approved daemon cannot start.
static int sendChargeXPC(xpc_object_t message, int timeout, int *uncertainKind) {
    if (uncertainKind) *uncertainKind = 0;
    if (scopedStatus(0) != SMAppServiceStatusEnabled) {
        if (chargeService().status != SMAppServiceStatusEnabled) return ROCOffline;
        return message ? exchangeChargeXPC(@ROC_CHARGE_ID, message, timeout, uncertainKind)
                       : probeService(@ROC_CHARGE_ID, timeout);
    }
    NSString *service = rocScopedChargeService();
    int result = probeService(service, timeout);
    if (result == ROCOffline) {
        NSArray *locations = NSSearchPathForDirectoriesInDomains(NSApplicationDirectory, NSLocalDomainMask | NSUserDomainMask, YES);
        if (![locations containsObject:NSBundle.mainBundle.bundlePath.stringByDeletingLastPathComponent]) return ROCOffline;
        NSString *failure = nil;
        NSInteger status = registrarStatus(@"refresh", &failure);
        lastScopedCheck = 0;
        if (failure) NSLog(@"Charge helper refresh: %@", failure);
        if (status != SMAppServiceStatusEnabled) return ROCOffline;
        result = probeService(service, timeout);
    }
    if (!message) return result;
    if (result != ROCReady) return ROCOffline;
    return exchangeChargeXPC(service, message, timeout, uncertainKind);
}

int roc_probe_charge_helper(int timeout) {
    @autoreleasepool {
        return sendChargeXPC(NULL, timeout, NULL);
    }
}

int roc_send_charge_limit(int target, int expected, int mode, int *uncertainKind) {
    @autoreleasepool {
        xpc_object_t message = xpc_dictionary_create(NULL, NULL, 0);
        xpc_dictionary_set_int64(message, "target", target);
        xpc_dictionary_set_int64(message, "expected", expected);
        xpc_dictionary_set_int64(message, "mode", mode);
        int result = sendChargeXPC(message, 10, uncertainKind);
        xpc_release(message);
        return result;
    }
}

int roc_send_charge_operation(int op, int target, int expected, int *uncertainKind) {
    @autoreleasepool {
        xpc_object_t message = xpc_dictionary_create(NULL, NULL, 0);
        xpc_dictionary_set_int64(message, "op", op);
        xpc_dictionary_set_int64(message, "target", target);
        xpc_dictionary_set_int64(message, "expected", expected);
        int result = sendChargeXPC(message, 10, uncertainKind);
        xpc_release(message);
        return result;
    }
}

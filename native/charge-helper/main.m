#import "Limit.h"
#import "PowerMode.h"
#import "SMC.h"
#import <AppKit/AppKit.h>
#import <IOKit/ps/IOPowerSources.h>
#import <IOKit/ps/IOPSKeys.h>
#include <notify.h>
#include <sys/stat.h>
#include <unistd.h>

static ROCChargeResult applySMCLimit(ROCChargeRequest request) {
    io_connect_t conn = 0;
    if (!rocSMCOpen(&conn)) return ROCUnsupported;
    ROCSMCOps ops = rocSMCIOKitOps(&conn);
    ROCSMCBackend backend = rocSMCDetect(ops);
    ROCChargeResult result = ROCUnsupported;
    if (request.op == ROCOpSMCFirmware && backend == ROCSMCFirmware) {
        result = rocSMCWriteFirmware(ops, request.target, request.expected, ROC_MIN_CHARGE);
    } else if (request.op == ROCOpSMCInhibit &&
               (backend == ROCSMCInhibitCHTE || backend == ROCSMCInhibitCH0B)) {
        result = rocSMCWriteInhibit(ops, backend, request.target, request.expected);
    }
    rocSMCClose(conn);
    return result;
}

static BOOL onBattery(void) {
    CFTypeRef snapshot = IOPSCopyPowerSourcesInfo();
    if (!snapshot) return NO;
    CFStringRef source = IOPSGetProvidingPowerSourceType(snapshot);
    BOOL battery = source && CFEqual(source, CFSTR(kIOPSBatteryPowerValue));
    CFRelease(snapshot);
    return battery;
}

static ROCChargeResult applyLimit(ROCChargeRequest request) {
    if ([NSRunningApplication runningApplicationsWithBundleIdentifier:@"com.apphousekitchen.aldente-pro"].count) return ROCConflict;
    if (request.op == ROCOpSMCFirmware || request.op == ROCOpSMCInhibit) return applySMCLimit(request);
    if (NSProcessInfo.processInfo.operatingSystemVersion.majorVersion != 27) return ROCUnsupported;
    CFStringRef domain = CFSTR("com.apple.smartcharging.topoffprotection");
    NSArray *keys = @[@"MCLFeatureState", @"mclLimitValue"];
    CFStringRef user = kCFPreferencesCurrentUser, host = kCFPreferencesAnyHost;
    return rocSetLimit(request, chargeClient(), ^NSDictionary *{
        if (!CFPreferencesSynchronize(domain, user, host)) return nil;
        return CFBridgingRelease(CFPreferencesCopyMultiple((__bridge CFArrayRef)keys, domain, user, host));
    }, ^BOOL(NSDictionary *values) {
        NSMutableArray *remove = [keys mutableCopy];
        [remove removeObjectsInArray:values.allKeys];
        CFPreferencesSetMultiple((__bridge CFDictionaryRef)values, (__bridge CFArrayRef)remove, domain, user, host);
        return CFPreferencesSynchronize(domain, user, host) &&
               notify_post("com.apple.smartcharging.defaultschanged") == NOTIFY_STATUS_OK;
    });
}

static xpc_connection_t listener;
static dispatch_source_t idle;
static void armIdleExit(void) {
    dispatch_source_set_timer(idle, dispatch_time(DISPATCH_TIME_NOW, ROC_IDLE_SECONDS * NSEC_PER_SEC),
                             DISPATCH_TIME_FOREVER, 0);
}

static void handle(xpc_object_t message) {
    if (xpc_get_type(message) != XPC_TYPE_DICTIONARY) return;
    xpc_connection_t peer = xpc_dictionary_get_remote_connection(message);
    xpc_object_t reply = xpc_dictionary_create_reply(message);
    if (!peer || !reply) return;
    ROCChargeRequest request;
    ROCChargeResult result = ROCInvalid;
    struct stat console;
    if (stat("/dev/console", &console) == 0 && console.st_uid != 0 &&
        xpc_connection_get_euid(peer) == console.st_uid) {
        if (rocIsProbe(message)) {
            result = ROCReady;
        } else if (rocDecode(message, &request)) {
            if (request.op == ROCOpBatteryMode) {
                NSDate *deadline = [NSDate dateWithTimeIntervalSinceNow:ROC_POWER_TIMEOUT];
                result = rocSetBatteryMode(request.target, request.expected,
                    ^NSString *(NSArray *args) { return rocPMSet(args, deadline); }, ^BOOL{ return onBattery(); });
            } else {
                result = applyLimit(request);
            }
            armIdleExit();
        }
    }
    xpc_dictionary_set_int64(reply, "result", result);
    xpc_connection_send_message(peer, reply);
}

int main(void) {
    @autoreleasepool {
        if (geteuid() != 0) return EXIT_FAILURE;
        NSString *client = rocPeerRequirement(@ROC_APP_ID);
        if (!client) return EXIT_FAILURE;
        dispatch_queue_t queue = dispatch_get_main_queue();
#ifdef ROC_SCOPED_SERVICE
        NSString *service = rocScopedChargeService();
#else
        NSString *service = @ROC_CHARGE_ID;
#endif
        if (!service) return EXIT_FAILURE;
        listener = xpc_connection_create_mach_service(service.UTF8String, queue, XPC_CONNECTION_MACH_SERVICE_LISTENER);
        if (!listener || xpc_connection_set_peer_code_signing_requirement(listener, client.UTF8String)) return EXIT_FAILURE;
        // The same serial queue owns the writes and the idle timer.
        idle = dispatch_source_create(DISPATCH_SOURCE_TYPE_TIMER, 0, 0, queue);
        dispatch_source_set_event_handler(idle, ^{ exit(EXIT_SUCCESS); });
        armIdleExit();
        dispatch_activate(idle);
        xpc_connection_set_event_handler(listener, ^(xpc_object_t peer) {
            if (xpc_get_type(peer) != XPC_TYPE_CONNECTION) return;
            xpc_connection_set_target_queue(peer, queue);
            xpc_connection_set_event_handler(peer, ^(xpc_object_t message) {
                @autoreleasepool { handle(message); }
            });
            xpc_connection_activate(peer);
        });
        xpc_connection_activate(listener);
        dispatch_main();
    }
}

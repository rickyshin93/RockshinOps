#import <ServiceManagement/ServiceManagement.h>
#import "native/charge-helper/Protocol.h"

static SMAppService *chargeService(void) {
    return [SMAppService daemonServiceWithPlistName:@ROC_CHARGE_ID ".plist"];
}

const char *roc_charge_helper_status(void) {
    @autoreleasepool {
        NSString *root = NSBundle.mainBundle.bundlePath;
        NSString *path = [root stringByAppendingPathComponent:@"Contents/Library/LaunchDaemons/" ROC_CHARGE_ID ".plist"];
        if (![NSFileManager.defaultManager fileExistsAtPath:path]) {
            // A damaged signed bundle must never fall back to prompting for every write.
            static BOOL signedApp;
            static dispatch_once_t once;
            dispatch_once(&once, ^{ signedApp = rocPeerRequirement(@ROC_CHARGE_ID) != nil; });
            return signedApp ? "missing" : "manual";
        }
        switch (chargeService().status) {
            case SMAppServiceStatusEnabled: return "enabled";
            case SMAppServiceStatusRequiresApproval: return "approval";
            case SMAppServiceStatusNotRegistered: return "off";
            default: return "missing";
        }
    }
}

char *roc_configure_charge_helper(int enable) {
    @autoreleasepool {
        SMAppService *service = chargeService();
        NSError *error = nil;
        if (enable) {
            if (service.status == SMAppServiceStatusEnabled) return NULL;
            if (service.status != SMAppServiceStatusRequiresApproval) {
                if (!rocPeerRequirement(@ROC_CHARGE_ID)) return strdup("Missing signing identity");
                if (![service registerAndReturnError:&error] && service.status != SMAppServiceStatusRequiresApproval)
                    return strdup(error.description.UTF8String ?: "SMAppService.register");
            }
            if (service.status == SMAppServiceStatusRequiresApproval) {
                [SMAppService openSystemSettingsLoginItems];
                return NULL;
            }
            if (service.status != SMAppServiceStatusEnabled) return strdup("SMAppService.status");
        } else if (service.status != SMAppServiceStatusNotRegistered && ![service unregisterAndReturnError:&error]) {
            return strdup(error.description.UTF8String ?: "SMAppService.unregister");
        }
        return NULL;
    }
}

int roc_send_charge_limit(int target, int expected, int mode) {
    @autoreleasepool {
        if (chargeService().status != SMAppServiceStatusEnabled) return ROCOffline;
        NSString *helper = rocPeerRequirement(@ROC_CHARGE_ID);
        if (!helper) return ROCOffline;
        xpc_connection_t connection = xpc_connection_create_mach_service(ROC_CHARGE_ID, NULL, XPC_CONNECTION_MACH_SERVICE_PRIVILEGED);
        if (!connection) return ROCOffline;
        if (xpc_connection_set_peer_code_signing_requirement(connection, helper.UTF8String)) {
            xpc_connection_cancel(connection);
            xpc_release(connection);
            return ROCOffline;
        }
        xpc_connection_set_event_handler(connection, ^(xpc_object_t event) {});
        xpc_connection_activate(connection);
        xpc_object_t message = xpc_dictionary_create(NULL, NULL, 0);
        xpc_dictionary_set_int64(message, "target", target);
        xpc_dictionary_set_int64(message, "expected", expected);
        xpc_dictionary_set_int64(message, "mode", mode);
        dispatch_semaphore_t done = dispatch_semaphore_create(0);
        dispatch_retain(done); // The reply may arrive after the deadline.
        __block int result = ROCOffline;
        xpc_connection_send_message_with_reply(connection, message, dispatch_get_global_queue(QOS_CLASS_USER_INITIATED, 0), ^(xpc_object_t reply) {
            if (xpc_get_type(reply) == XPC_TYPE_DICTIONARY) result = (int)xpc_dictionary_get_int64(reply, "result");
            dispatch_semaphore_signal(done);
            dispatch_release(done);
        });
        xpc_release(message);
        long timeout = dispatch_semaphore_wait(done, dispatch_time(DISPATCH_TIME_NOW, 10 * NSEC_PER_SEC));
        xpc_connection_cancel(connection);
        xpc_release(connection);
        dispatch_release(done);
        return timeout ? ROCOffline : result;
    }
}

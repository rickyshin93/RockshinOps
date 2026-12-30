#import <ServiceManagement/ServiceManagement.h>

static BOOL unregisterForRepair(SMAppService *service, NSError **error) {
    // unregisterAndReturnError can return while launchd is still removing the old job.
    dispatch_semaphore_t done = dispatch_semaphore_create(0);
    __block NSError *failure;
    [service unregisterWithCompletionHandler:^(NSError *err) {
        failure = err;
        dispatch_semaphore_signal(done);
    }];
    if (dispatch_semaphore_wait(done, dispatch_time(DISPATCH_TIME_NOW, ROC_POWER_TIMEOUT * NSEC_PER_SEC))) {
        *error = [NSError errorWithDomain:NSPOSIXErrorDomain code:ETIMEDOUT userInfo:nil];
        return NO;
    }
    *error = failure;
    return !failure;
}

// On macOS 27 launchd can finish removal before background item management
// accepts the replacement. Only retry our own completed repair, never approval.
static BOOL registerHelper(SMAppService *service, BOOL repair, void (^waitForRemoval)(void), NSError **error) {
    if ([service registerAndReturnError:error]) return YES;
    if (!repair || ![(*error).domain isEqualToString:SMAppServiceErrorDomain] ||
        (*error).code != EPERM || service.status != SMAppServiceStatusNotRegistered) return NO;
    waitForRemoval();
    if (service.status != SMAppServiceStatusNotRegistered) return service.status == SMAppServiceStatusEnabled;
    *error = nil;
    return [service registerAndReturnError:error];
}

// Status is read-only. Replacing a registration can discard macOS approval,
// so only an explicit repair may unregister an enabled service before setup.
static int runRegistrar(SMAppService *service, const char *action, void (^waitForRemoval)(void)) {
    SMAppServiceStatus current = service.status;
    if (strcmp(action, "status") == 0) return (int)current;
    BOOL enable = strcmp(action, "enable") == 0;
    BOOL disable = strcmp(action, "disable") == 0;
    BOOL repair = strcmp(action, "repair") == 0;
    if (!enable && !disable && !repair) return 4;
    if (repair && current != SMAppServiceStatusEnabled) return (int)current;
    if (enable && (current == SMAppServiceStatusEnabled || current == SMAppServiceStatusRequiresApproval)) return (int)current;
    if (disable && (current == SMAppServiceStatusNotRegistered || current == SMAppServiceStatusNotFound)) return (int)current;
    NSError *error = nil;
    if ((disable && ![service unregisterAndReturnError:&error]) || (repair && !unregisterForRepair(service, &error))) {
        fprintf(stderr, "%s\n", error.description.UTF8String ?: "SMAppService.unregister");
        return 4;
    }
    if ((enable || repair) && !registerHelper(service, repair, waitForRemoval, &error) &&
        service.status != SMAppServiceStatusRequiresApproval) {
        fprintf(stderr, "%s\n", error.description.UTF8String ?: "SMAppService.register");
        return 4;
    }
    return (int)service.status;
}

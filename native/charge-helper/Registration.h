#import <ServiceManagement/ServiceManagement.h>

// Only the top-level job fields describe this service. Nested endpoints also
// report activity. Unknown launchctl formats must leave registration alone.
typedef NS_ENUM(NSInteger, ROCRegistrationAction) { ROCKeep, ROCDefer, ROCRefresh };

static ROCRegistrationAction registrationAction(NSString *job, NSString *identifier, NSString *version) {
    NSArray<NSString *> *lines = [job componentsSeparatedByString:@"\n"];
    if (![lines containsObject:[@"\tparent bundle identifier = " stringByAppendingString:identifier]]) return ROCKeep;
    NSString *prefix = @"\tparent bundle version = ";
    for (NSString *line in lines) {
        if (![line hasPrefix:prefix]) continue;
        NSString *previous = [line substringFromIndex:prefix.length];
        if ([previous rangeOfString:@"^[0-9]+[.][0-9]+[.][0-9]+$" options:NSRegularExpressionSearch].location == NSNotFound) return ROCKeep;
        NSComparisonResult order = [previous compare:version options:NSNumericSearch];
        BOOL failed = [lines containsObject:@"\tjob state = spawn failed"] &&
            ([lines containsObject:@"\tlast exit code = 78: EX_CONFIG"] ||
             [lines containsObject:@"\tlast exit reason = OS_REASON_CODESIGNING"]);
        if (!failed || order == NSOrderedDescending) return ROCKeep;
        BOOL idle = [lines containsObject:@"\tactive count = 0"] &&
            ([lines containsObject:@"\tstate = not running"] || [lines containsObject:@"\tstate = spawn scheduled"]);
        return idle ? ROCRefresh : ROCDefer;
    }
    return ROCKeep;
}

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

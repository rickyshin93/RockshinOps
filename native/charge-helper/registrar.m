#import "Registration.h"
#import "../../battery_helper_protocol_darwin.h"

static NSString *registeredJob(void) {
    NSTask *task = [NSTask new];
    task.executableURL = [NSURL fileURLWithPath:@"/bin/launchctl"];
    task.arguments = @[@"print", [@"system/" stringByAppendingString:rocScopedChargeService()]];
    NSPipe *output = [NSPipe pipe];
    task.standardOutput = output;
    if (![task launchAndReturnError:NULL]) return nil;
    NSData *data = [output.fileHandleForReading readDataToEndOfFile];
    [task waitUntilExit];
    if (task.terminationStatus != 0) return nil;
    return [[NSString alloc] initWithData:data encoding:NSUTF8StringEncoding];
}

int main(int argc, char **argv) {
    @autoreleasepool {
        if (argc != 2 || ![NSBundle.mainBundle.bundleIdentifier isEqualToString:rocRegistrarIdentifier()]) return 4;
        NSString *plist = [rocScopedChargeService() stringByAppendingString:@".plist"];
        SMAppService *service = [SMAppService daemonServiceWithPlistName:plist];
        NSError *error = nil;
        SMAppServiceStatus current = service.status;
        BOOL enable = strcmp(argv[1], "enable") == 0;
        BOOL disable = strcmp(argv[1], "disable") == 0;
        BOOL repair = strcmp(argv[1], "repair") == 0;
        if (strcmp(argv[1], "refresh") == 0) {
            NSString *version = [NSBundle.mainBundle objectForInfoDictionaryKey:@"CFBundleVersion"];
            if (current != SMAppServiceStatusEnabled || !version.length) return (int)current;
            ROCRegistrationAction action = registrationAction(registeredJob(), NSBundle.mainBundle.bundleIdentifier, version);
            if (action != ROCRefresh) return ROC_REGISTRAR_DEFERRED;
            current = service.status;
            repair = YES;
        }
        if (!enable && !disable && !repair) return strcmp(argv[1], "status") == 0 ? (int)current : 4;
        if (repair && current != SMAppServiceStatusEnabled) return (int)current;
        if (enable && (current == SMAppServiceStatusEnabled || current == SMAppServiceStatusRequiresApproval)) return (int)current;
        if (disable && (current == SMAppServiceStatusNotRegistered || current == SMAppServiceStatusNotFound)) return (int)current;
        if ((disable && ![service unregisterAndReturnError:&error]) || (repair && !unregisterForRepair(service, &error))) {
            fprintf(stderr, "%s\n", error.description.UTF8String ?: "SMAppService.unregister");
            return 4;
        }
        if ((enable || repair) && !registerHelper(service, repair, ^{
            [NSThread sleepForTimeInterval:ROC_REGISTRATION_RECHECK_MS / 1000.0];
        }, &error) && service.status != SMAppServiceStatusRequiresApproval) {
            fprintf(stderr, "%s\n", error.description.UTF8String ?: "SMAppService.register");
            return 4;
        }
        return (int)service.status;
    }
}

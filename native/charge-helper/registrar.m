#import "Registration.h"
#import "../../battery_helper_protocol_darwin.h"

int main(int argc, char **argv) {
    @autoreleasepool {
        if (argc != 2 || ![NSBundle.mainBundle.bundleIdentifier isEqualToString:rocRegistrarIdentifier()]) return 4;
        NSString *plist = [rocScopedChargeService() stringByAppendingString:@".plist"];
        SMAppService *service = [SMAppService daemonServiceWithPlistName:plist];
        return runRegistrar(service, argv[1], ^{
            [NSThread sleepForTimeInterval:ROC_REGISTRATION_RECHECK_MS / 1000.0];
        });
    }
}

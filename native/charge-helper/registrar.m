#import <ServiceManagement/ServiceManagement.h>
#import "../../battery_helper_protocol_darwin.h"

int main(int argc, char **argv) {
    @autoreleasepool {
        if (argc != 2 || ![NSBundle.mainBundle.bundleIdentifier isEqualToString:rocRegistrarIdentifier()]) return 4;
        NSString *plist = [rocScopedChargeService() stringByAppendingString:@".plist"];
        SMAppService *service = [SMAppService daemonServiceWithPlistName:plist];
        NSError *error = nil;
        if (strcmp(argv[1], "enable") == 0) {
            if (service.status != SMAppServiceStatusEnabled && service.status != SMAppServiceStatusRequiresApproval &&
                ![service registerAndReturnError:&error] && service.status != SMAppServiceStatusRequiresApproval) {
                fprintf(stderr, "%s\n", error.description.UTF8String ?: "SMAppService.register");
                return 4;
            }
        } else if (strcmp(argv[1], "disable") == 0) {
            if (service.status != SMAppServiceStatusNotRegistered && service.status != SMAppServiceStatusNotFound &&
                ![service unregisterAndReturnError:&error]) {
                fprintf(stderr, "%s\n", error.description.UTF8String ?: "SMAppService.unregister");
                return 4;
            }
        } else if (strcmp(argv[1], "status") != 0) {
            return 4;
        }
        return (int)service.status;
    }
}

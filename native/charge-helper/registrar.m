#import <ServiceManagement/ServiceManagement.h>
#import "../../battery_helper_protocol_darwin.h"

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
        if (!enable && !disable && !repair) return strcmp(argv[1], "status") == 0 ? (int)current : 4;
        if (repair && current != SMAppServiceStatusEnabled) return (int)current;
        if (enable && (current == SMAppServiceStatusEnabled || current == SMAppServiceStatusRequiresApproval)) return (int)current;
        if (disable && (current == SMAppServiceStatusNotRegistered || current == SMAppServiceStatusNotFound)) return (int)current;
        if ((disable || repair) && ![service unregisterAndReturnError:&error]) {
            fprintf(stderr, "%s\n", error.description.UTF8String ?: "SMAppService.unregister");
            return 4;
        }
        if ((enable || repair) && ![service registerAndReturnError:&error] && service.status != SMAppServiceStatusRequiresApproval) {
            fprintf(stderr, "%s\n", error.description.UTF8String ?: "SMAppService.register");
            return 4;
        }
        return (int)service.status;
    }
}

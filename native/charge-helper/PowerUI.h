#import <Foundation/Foundation.h>
#include <dlfcn.h>

// PowerUI is not in the public SDK. Load only the manual-limit interface,
// and leave unsupported OS versions and hardware in read-only mode.
@protocol ROCChargeClient <NSObject>
- (instancetype)initWithClientName:(NSString *)name;
- (BOOL)isMCLSupported;
- (BOOL)enableMCL:(NSError **)error;
- (NSArray<NSNumber *> *)availableChargeLimitsWithError:(NSError **)error;
- (NSUInteger)isMCLCurrentlyEnabled:(NSError **)error;
- (unsigned char)getMCLLimitWithError:(NSError **)error;
- (BOOL)setMCLLimit:(unsigned char)limit error:(NSError **)error;
- (BOOL)disableMCL:(NSError **)error;
- (BOOL)temporarilyDisableMCL:(NSError **)error;
@end

static id<ROCChargeClient> chargeClient(void) {
    static id<ROCChargeClient> client;
    static dispatch_once_t once;
    dispatch_once(&once, ^{
        if (@available(macOS 26.4, *)) {
            if (!dlopen("/System/Library/PrivateFrameworks/PowerUI.framework/PowerUI", RTLD_LOCAL | RTLD_NOW)) return;
            Class cls = NSClassFromString(@"PowerUISmartChargeClient");
            SEL selectors[] = {@selector(initWithClientName:), @selector(isMCLSupported),
                @selector(availableChargeLimitsWithError:), @selector(isMCLCurrentlyEnabled:),
                @selector(getMCLLimitWithError:), @selector(setMCLLimit:error:),
                @selector(disableMCL:), @selector(temporarilyDisableMCL:)};
            for (size_t i = 0; i < sizeof(selectors)/sizeof(SEL); i++) {
                if (![cls instancesRespondToSelector:selectors[i]]) return;
            }
            client = [(id<ROCChargeClient>)[cls alloc] initWithClientName:@"RockshinOps"];
        }
    });
    return client;
}

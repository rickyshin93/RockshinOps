// Unprivileged harness. Only the fake client and in-memory preferences are used.
#import "Limit.h"
#include <assert.h>

@interface FakeClient : NSObject
@property int mode, limit;
@property NSDictionary *prefs;
@property BOOL failWrite, externalChange;
@property int writes;
@end

@implementation FakeClient
- (BOOL)isMCLSupported { return YES; }
- (NSArray *)availableChargeLimitsWithError:(NSError **)error { return @[@80, @85, @90, @95, @100]; }
- (NSUInteger)isMCLCurrentlyEnabled:(NSError **)error { return self.mode; }
- (unsigned char)getMCLLimitWithError:(NSError **)error { return self.limit; }
- (BOOL)enableMCL:(NSError **)error {
    self.mode = 1;
    self.limit = 80;
    self.prefs = @{@"MCLFeatureState": @1, @"mclLimitValue": @80};
    return YES;
}
- (BOOL)disableMCL:(NSError **)error { self.mode = 0; self.limit = 100; return YES; }
- (BOOL)temporarilyDisableMCL:(NSError **)error { self.mode = 3; self.limit = 100; return YES; }
- (ROCChargeResult)apply:(int)target from:(int)expected mode:(int)mode {
    return rocSetLimit((ROCChargeRequest){target, expected, mode}, (id)self,
        ^{ return self.prefs; }, ^BOOL(NSDictionary *values) {
            self.writes++;
            self.prefs = values;
            if (self.externalChange) self.prefs = @{@"MCLFeatureState": @1, @"mclLimitValue": @90};
            if (self.failWrite) { self.failWrite = NO; return NO; }
            if (self.mode == 1) self.limit = [self.prefs[@"mclLimitValue"] intValue];
            return YES;
        });
}
@end

int main(void) {
    @autoreleasepool {
        ROCChargeRequest decoded;
        xpc_object_t msg = xpc_dictionary_create(NULL, NULL, 0);
        xpc_dictionary_set_int64(msg, "target", 75);
        xpc_dictionary_set_int64(msg, "expected", 100);
        assert(!rocDecode(msg, &decoded));
        xpc_dictionary_set_string(msg, "mode", "0");
        assert(!rocDecode(msg, &decoded));
        xpc_dictionary_set_int64(msg, "mode", 0);
        assert(rocDecode(msg, &decoded) && decoded.target == 75 && decoded.expected == 100 && decoded.mode == 0);
        for (NSNumber *bad in @[@(-1), @19, @100, @(INT64_MAX)]) {
            xpc_dictionary_set_int64(msg, "target", bad.longLongValue);
            assert(!rocDecode(msg, &decoded));
        }
        xpc_dictionary_set_int64(msg, "target", 20);
        xpc_dictionary_set_int64(msg, "mode", 1);
        assert(!rocDecode(msg, &decoded));
        xpc_dictionary_set_int64(msg, "expected", 75);
        assert(rocDecode(msg, &decoded));
        xpc_dictionary_set_string(msg, "command", "forbidden");
        assert(!rocDecode(msg, &decoded));

        FakeClient *client = [FakeClient new];
        client.limit = 100;
        client.prefs = @{};
        assert([client apply:75 from:100 mode:0] == ROCSaved && client.limit == 75);
        assert([client apply:73 from:75 mode:1] == ROCSaved && client.limit == 73);
        assert([client apply:72 from:75 mode:1] == ROCChanged);
        assert([client apply:90 from:73 mode:1] == ROCUnsupported);
        assert(client.writes == 2);
        client.failWrite = YES;
        assert([client apply:72 from:73 mode:1] == ROCFailed && client.limit == 73 && client.writes == 4);
        [client temporarilyDisableMCL:NULL];
        client.failWrite = YES;
        assert([client apply:73 from:100 mode:3] == ROCFailed && client.mode == 3 && client.limit == 100);
        assert([client apply:73 from:100 mode:3] == ROCSaved && client.limit == 73);
        client.externalChange = client.failWrite = YES;
        assert([client apply:72 from:73 mode:1] == ROCChanged);
        assert([client.prefs[@"mclLimitValue"] intValue] == 90 && client.writes == 8);
        assert([client apply:70 from:73 mode:1] == ROCChanged && client.writes == 8);
    }
}

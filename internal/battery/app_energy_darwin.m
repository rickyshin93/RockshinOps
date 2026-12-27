#import <AppKit/AppKit.h>
#include <dlfcn.h>

// This private SystemStats entry point is optional. Keep an unavailable
// report distinct from a successful query with no matching applications.
char *roc_app_energy(int seconds, int groups, double minimum) {
    @autoreleasepool {
        static id (*top)(uint64_t, uint64_t, double);
        static dispatch_once_t once;
        dispatch_once(&once, ^{
            void *lib = dlopen("/usr/lib/libsystemstats.dylib", RTLD_LAZY | RTLD_LOCAL);
            if (lib) top = dlsym(lib, "systemstats_get_top_coalitions");
        });
        if (!top) return NULL;
        NSDictionary *report = top(seconds, groups, minimum);
        if (![report isKindOfClass:NSDictionary.class]) return NULL;
        NSNumber *duration = report[@"report_duration"];
        NSArray *ids = report[@"bundle_identifiers"];
        NSArray *scores = report[@"energy_impacts"];
        if (![duration isKindOfClass:NSNumber.class] || duration.doubleValue != seconds ||
            ![ids isKindOfClass:NSArray.class] || ![scores isKindOfClass:NSArray.class] ||
            ids.count != scores.count) return NULL;

        NSMutableArray *apps = [NSMutableArray array];
        for (NSUInteger i = 0; i < ids.count; i++) {
            NSString *identifier = ids[i];
            NSNumber *impact = scores[i];
            if (![identifier isKindOfClass:NSString.class] || ![impact isKindOfClass:NSNumber.class] ||
                !isfinite(impact.doubleValue)) return NULL;
            if (!identifier.length || impact.doubleValue <= minimum) continue;
            for (NSRunningApplication *app in [NSRunningApplication runningApplicationsWithBundleIdentifier:identifier]) {
                if (app.terminated || app.activationPolicy != NSApplicationActivationPolicyRegular) continue;
                NSString *path = app.bundleURL.path;
                NSString *name = app.localizedName;
                if (![path.pathExtension.lowercaseString isEqualToString:@"app"] || !name.length) continue;
                [apps addObject:@{@"name": name, @"path": path, @"impact": impact}];
                break;
            }
        }
        NSData *json = [NSJSONSerialization dataWithJSONObject:apps options:0 error:NULL];
        return json ? strndup(json.bytes, json.length) : NULL;
    }
}

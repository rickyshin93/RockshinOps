#import "native/charge-helper/PowerUI.h"
#import "native/charge-helper/SMC.h"
#import <IOKit/ps/IOPowerSources.h>
#include <notify.h>

extern void rockshin_power_source_changed(void);

uint32_t roc_watch_power_source(int *token) {
    return notify_register_dispatch(kIOPSNotifyPowerSource, token,
        dispatch_get_global_queue(QOS_CLASS_USER_INITIATED, 0), ^(int unused) {
            rockshin_power_source_changed();
        });
}

static char *chargeError(NSError *error) {
    return strdup((error.localizedDescription ?: @"PowerUI").UTF8String);
}

int roc_smc_probe(int *limit, int *inhibited) {
    io_connect_t conn = 0;
    if (!rocSMCOpen(&conn)) return ROCSMCNone;
    ROCSMCOps ops = rocSMCIOKitOps(&conn);
    ROCSMCBackend backend = rocSMCDetect(ops);
    if (backend == ROCSMCFirmware) {
        if (!rocSMCReadFirmware(ops, limit)) backend = ROCSMCNone;
    } else if (backend == ROCSMCInhibitCHTE || backend == ROCSMCInhibitCH0B) {
        if (!rocSMCReadInhibit(ops, backend, inhibited)) backend = ROCSMCNone;
    }
    rocSMCClose(conn);
    return (int)backend;
}

int roc_custom_charge_supported(void) {
    @autoreleasepool {
        return NSProcessInfo.processInfo.operatingSystemVersion.majorVersion == 27 &&
            [chargeClient() respondsToSelector:@selector(enableMCL:)];
    }
}

// pmset -g battlimit prints an OpenStep property list. A different policy
// (e.g. optimized charging at 80%) cannot confirm the user's manual limit.
int roc_limit_registered(const char *body, int limit, int *optimized) {
    @autoreleasepool {
        NSData *data = [NSData dataWithBytes:body length:strlen(body)];
        id rows = [NSPropertyListSerialization propertyListWithData:data options:0 format:NULL error:NULL];
        if (![rows isKindOfClass:NSArray.class]) return 0;
        BOOL matched = NO;
        for (id row in rows) {
            if (![row isKindOfClass:NSDictionary.class]) return 0;
            if ([row[@"Terminated"] isEqual:@"1"]) continue;
            if ([row[@"chargeSocLimitReason"] isEqual:@"optimizedBatteryCharging"]) {
                id raw = row[@"chargeSocLimitSoc"];
                int value = [raw isKindOfClass:NSString.class] ? [raw intValue] : 0;
                if ([row[@"Terminated"] isEqual:@"0"] && value > 0 && value < 100 &&
                    [raw isEqual:@(value).stringValue] && (!*optimized || value < *optimized)) {
                    *optimized = value;
                }
                continue;
            }
            if (![row[@"chargeSocLimitReason"] isEqual:@"manualChargeLimit"]) continue;
            if (![row[@"Terminated"] isEqual:@"0"] ||
                ![row[@"chargeSocLimitSoc"] isEqual:@(limit).stringValue]) return 0;
            matched = YES;
        }
        return matched;
    }
}

char *roc_read_charge(int *limit, int *mode, int *levels) {
    @autoreleasepool {
        id<ROCChargeClient> client = chargeClient();
        if (![client isMCLSupported]) return NULL;
        NSError *error = nil;
        NSArray *choices = [client availableChargeLimitsWithError:&error];
        if (error) return chargeError(error);
        for (NSNumber *n in choices) {
            NSInteger level = n.integerValue;
            if (level >= 80 && level <= 100) levels[level - 80] = 1;
        }
        *mode = (int)[client isMCLCurrentlyEnabled:&error];
        if (error) return chargeError(error);
        *limit = [client getMCLLimitWithError:&error];
        return error ? chargeError(error) : NULL;
    }
}

char *roc_write_charge(int limit, int temporary) {
    @autoreleasepool {
        id<ROCChargeClient> client = chargeClient();
        NSError *error = nil;
        BOOL ok;
        if (temporary) ok = [client temporarilyDisableMCL:&error];
        else if (limit == 100) ok = [client disableMCL:&error];
        else ok = [client setMCLLimit:(unsigned char)limit error:&error];
        return ok && !error ? NULL : chargeError(error);
    }
}

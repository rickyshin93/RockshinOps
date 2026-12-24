#import <Foundation/Foundation.h>
#import "Result.h"

// pmset uses powermode (automatic/low/high) on Macs with High Power Mode,
// and lowpowermode (off/on) on the others. Never use the adapter's value.
static int rocBatteryMode(NSString *settings, NSString **key) {
    BOOL battery = NO, hasSettings = NO;
    for (NSString *row in [settings componentsSeparatedByString:@"\n"]) {
        NSString *line = [row stringByTrimmingCharactersInSet:NSCharacterSet.whitespaceAndNewlineCharacterSet];
        if ([line hasSuffix:@":"]) {
            battery = [line isEqualToString:@"Battery Power:"];
            continue;
        }
        if (!battery || !line.length) continue;
        NSScanner *scanner = [NSScanner scannerWithString:line];
        NSString *name;
        int mode;
        if (![scanner scanUpToCharactersFromSet:NSCharacterSet.whitespaceCharacterSet intoString:&name]) continue;
        BOOL three = [name isEqualToString:@"powermode"];
        if (!three && ![name isEqualToString:@"lowpowermode"]) {
            if ([scanner scanInt:&mode] && scanner.isAtEnd) hasSettings = YES;
            continue;
        }
        if (![scanner scanInt:&mode] || !scanner.isAtEnd || mode < ROCModeAutomatic ||
            mode > (three ? ROCModeHigh : ROCModeLow)) return ROCModeReadFailed;
        if (key) *key = name;
        return mode;
    }
    return hasSettings ? ROCModeUnsupported : ROCModeReadFailed;
}

// Both the app and the daemon serialize access to power settings. A hung
// pmset must not stall subsequent charging actions or the app's quit path.
static BOOL rocRunPowerTask(NSTask *task, NSDate *deadline) {
    if (deadline.timeIntervalSinceNow <= 0) return NO;
    NSConditionLock *done = [NSConditionLock new];
    task.terminationHandler = ^(NSTask *finished) {
        (void)finished;
        [done lock];
        [done unlockWithCondition:1];
    };
    BOOL success = NO;
    if ([task launchAndReturnError:NULL]) {
        if ([done lockWhenCondition:1 beforeDate:deadline]) {
            success = task.terminationReason == NSTaskTerminationReasonExit && task.terminationStatus == 0;
            [done unlock];
        } else if (task.running) {
            [task terminate];
        }
    }
#if !__has_feature(objc_arc)
    [done release];
#endif
    return success;
}

static NSString *rocPMSet(NSArray<NSString *> *arguments, NSDate *deadline) {
    NSPipe *pipe = [NSPipe pipe];
    NSTask *task = [NSTask new];
    task.executableURL = [NSURL fileURLWithPath:@"/usr/bin/pmset"];
    task.arguments = arguments;
    task.standardOutput = pipe;
    NSData *output = rocRunPowerTask(task, deadline) ? [pipe.fileHandleForReading readDataToEndOfFile] : nil;
    NSString *result = output ? [[NSString alloc] initWithData:output encoding:NSUTF8StringEncoding] : nil;
#if !__has_feature(objc_arc)
    [task release];
    [result autorelease];
#endif
    return result;
}

typedef NSString *(^ROCPMSet)(NSArray<NSString *> *);

static inline ROCChargeResult rocSetBatteryMode(int target, int expected, ROCPMSet run, BOOL (^onBattery)(void)) {
    NSArray *query = @[@"-g", @"custom"];
    NSString *key;
    int mode = rocBatteryMode(run(query), &key);
    if (mode == ROCModeReadFailed) return ROCFailed;
    if (mode == ROCModeUnsupported || (target == ROCModeHigh && ![key isEqualToString:@"powermode"])) return ROCUnsupported;
    if (mode != expected || !onBattery()) return ROCChanged;
    if (!run(@[@"-b", key, @(target).stringValue])) return ROCFailed;
    return rocBatteryMode(run(query), NULL) == target ? ROCSaved : ROCFailed;
}

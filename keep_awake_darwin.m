#import <AppKit/AppKit.h>
#include <stdbool.h>

bool rockshin_awake_app_running(const char *bundle) {
    @autoreleasepool {
        return [NSRunningApplication runningApplicationsWithBundleIdentifier:@(bundle)].count > 0;
    }
}

static NSStackView *row(NSArray<NSView *> *views) {
    NSStackView *stack = [NSStackView stackViewWithViews:views];
    stack.orientation = NSUserInterfaceLayoutOrientationHorizontal;
    stack.alignment = NSLayoutAttributeCenterY;
    stack.spacing = 8;
    return stack;
}

static NSDatePicker *clockPicker(NSNumber *minute, NSString *label) {
    NSDatePicker *picker = [[[NSDatePicker alloc] init] autorelease];
    picker.datePickerStyle = NSDatePickerStyleTextFieldAndStepper;
    picker.datePickerElements = NSDatePickerElementFlagHourMinute;
    picker.accessibilityLabel = label;
    // Store a wall-clock time without applying today's daylight saving offset.
    picker.timeZone = [NSTimeZone timeZoneForSecondsFromGMT:0];
    picker.dateValue = [NSDate dateWithTimeIntervalSinceReferenceDate:minute.integerValue * 60];
    return picker;
}

static NSNumber *minuteOfDay(NSDatePicker *picker) {
    NSInteger minutes = (NSInteger)picker.dateValue.timeIntervalSinceReferenceDate / 60;
    return @((minutes % 1440 + 1440) % 1440);
}

static NSPopUpButton *applicationPicker(NSDictionary *labels, NSDictionary *rules) {
    NSPopUpButton *picker = [[[NSPopUpButton alloc] initWithFrame:NSZeroRect pullsDown:NO] autorelease];
    [picker.widthAnchor constraintEqualToConstant:218].active = YES;
    picker.accessibilityLabel = labels[@"app"];
    [picker addItemWithTitle:labels[@"choose"]];
    NSMutableDictionary *names = [NSMutableDictionary dictionary];
    NSString *selected = rules[@"bundleId"];
    if (selected.length) names[selected] = rules[@"appName"];
    for (NSRunningApplication *app in NSWorkspace.sharedWorkspace.runningApplications) {
        if (app.activationPolicy == NSApplicationActivationPolicyRegular && app.bundleIdentifier.length &&
            app.localizedName.length && app.processIdentifier != NSProcessInfo.processInfo.processIdentifier) {
            names[app.bundleIdentifier] = app.localizedName;
        }
    }
    for (NSString *bundle in [names keysSortedByValueUsingSelector:@selector(localizedStandardCompare:)]) {
        NSMenuItem *item = [[[NSMenuItem alloc] initWithTitle:names[bundle] action:nil keyEquivalent:@""] autorelease];
        item.representedObject = bundle;
        item.toolTip = bundle;
        [picker.menu addItem:item];
        if ([bundle isEqualToString:selected]) [picker selectItem:item];
    }
    return picker;
}

@interface RockshinAwakeForm : NSObject <NSTextFieldDelegate> {
    NSButton *accept, *daily, *power, *app, *display, *duration, *until;
    NSButton *applyAll;
    NSPopUpButton *apps;
    NSDatePicker *from, *to, *end;
    NSTextField *minutes;
}
- (NSDictionary *)run:(NSDictionary *)labels;
@end

@implementation RockshinAwakeForm
- (NSButton *)option:(NSString *)label value:(NSNumber *)value {
    NSButton *option = [NSButton checkboxWithTitle:label target:self action:@selector(update:)];
    option.state = value.boolValue ? NSControlStateValueOn : NSControlStateValueOff;
    return option;
}

- (void)controlTextDidChange:(NSNotification *)note { [self update:note.object]; }

- (void)update:(id)sender {
    if (daily) {
        from.enabled = to.enabled = daily.state;
        apps.enabled = app.state;
        BOOL validTime = !daily.state || ![minuteOfDay(from) isEqual:minuteOfDay(to)];
        accept.enabled = validTime && (!app.state || apps.selectedItem.representedObject);
        applyAll.enabled = daily.state + power.state + app.state > 1;
        display.enabled = daily.state || power.state || app.state;
    } else {
        if (sender == until) duration.state = NSControlStateValueOff;
        if (sender == duration) until.state = NSControlStateValueOff;
        minutes.enabled = duration.state;
        end.enabled = until.state;
        NSString *text = minutes.stringValue;
        BOOL valid = [text rangeOfCharacterFromSet:NSCharacterSet.decimalDigitCharacterSet.invertedSet].location == NSNotFound &&
            text.integerValue >= 1 && text.integerValue <= 1440;
        accept.enabled = duration.state ? valid : end.dateValue.timeIntervalSinceNow > 0;
    }
}

- (NSDictionary *)run:(NSDictionary *)labels {
    NSAlert *alert = [[[NSAlert alloc] init] autorelease];
    alert.messageText = labels[@"title"];
    alert.informativeText = labels[@"help"];
    accept = [alert addButtonWithTitle:labels[@"accept"]];
    [alert addButtonWithTitle:labels[@"cancel"]];
    NSDictionary *r = labels[@"rules"];
    NSArray *rows;
    if (r) {
        daily = [self option:labels[@"daily"] value:r[@"daily"]];
        from = clockPicker(r[@"from"], labels[@"from"]);
        to = clockPicker(r[@"to"], labels[@"to"]);
        from.target = to.target = self;
        from.action = to.action = @selector(update:);
        BOOL hasBattery = [labels[@"hasBattery"] boolValue];
        power = [self option:labels[hasBattery ? @"power" : @"noBattery"] value:r[@"onPower"]];
        power.enabled = hasBattery || power.state;
        app = [self option:labels[@"app"] value:r[@"whileApp"]];
        apps = applicationPicker(labels, r);
        apps.target = self;
        apps.action = @selector(update:);
        applyAll = [self option:labels[@"all"] value:r[@"requireAll"]];
        display = [self option:labels[@"display"] value:r[@"display"]];
        NSBox *line = [[[NSBox alloc] init] autorelease];
        line.boxType = NSBoxSeparator;
        NSTextField *note = [NSTextField wrappingLabelWithString:labels[@"note"]];
        note.textColor = NSColor.secondaryLabelColor;
        note.font = [NSFont systemFontOfSize:NSFont.smallSystemFontSize];
        note.preferredMaxLayoutWidth = 344;
        [line.widthAnchor constraintEqualToConstant:344].active = YES;
        rows = @[row(@[daily, from, [NSTextField labelWithString:@"–"], to]), row(@[app, apps]),
                 power, applyAll, line, display, note];
    } else {
        duration = [NSButton radioButtonWithTitle:labels[@"duration"] target:self action:@selector(update:)];
        until = [NSButton radioButtonWithTitle:labels[@"until"] target:self action:@selector(update:)];
        duration.state = NSControlStateValueOn;
        minutes = [NSTextField textFieldWithString:[labels[@"minutes"] stringValue]];
        [minutes.widthAnchor constraintEqualToConstant:62].active = YES;
        minutes.delegate = self;
        minutes.accessibilityLabel = labels[@"unit"];
        end = clockPicker(@0, labels[@"until"]);
        end.timeZone = NSTimeZone.localTimeZone;
        end.datePickerElements = NSDatePickerElementFlagYearMonthDay | NSDatePickerElementFlagHourMinute;
        end.dateValue = [NSDate dateWithTimeIntervalSince1970:floor(NSDate.date.timeIntervalSince1970 / 60 + [labels[@"minutes"] intValue]) * 60];
        end.target = self;
        end.action = @selector(update:);
        rows = @[row(@[duration, minutes, [NSTextField labelWithString:labels[@"unit"]]]), row(@[until, end])];
    }
    NSStackView *content = [NSStackView stackViewWithViews:rows];
    content.orientation = NSUserInterfaceLayoutOrientationVertical;
    content.alignment = NSLayoutAttributeLeading;
    content.spacing = 12;
    [self update:nil];
    [content setFrameSize:content.fittingSize];
    alert.accessoryView = content;
    alert.window.initialFirstResponder = r ? daily : minutes;
    [NSApp activateIgnoringOtherApps:YES];
    if ([alert runModal] != NSAlertFirstButtonReturn) return nil;
    if (!r) {
        return duration.state ? @{@"minutes": @(minutes.integerValue)} : @{@"until": @((long long)end.dateValue.timeIntervalSince1970)};
    }
    return @{@"daily": [NSNumber numberWithBool:daily.state], @"from": minuteOfDay(from), @"to": minuteOfDay(to),
             @"onPower": [NSNumber numberWithBool:power.state], @"whileApp": [NSNumber numberWithBool:app.state],
             @"bundleId": apps.selectedItem.representedObject ?: @"", @"appName": apps.indexOfSelectedItem ? apps.titleOfSelectedItem : @"",
             @"requireAll": [NSNumber numberWithBool:applyAll.state], @"display": [NSNumber numberWithBool:display.state]};
}
@end

char *rockshin_awake_dialog(const char *input) {
    @autoreleasepool {
        NSData *data = [NSData dataWithBytes:input length:strlen(input)];
        NSDictionary *labels = [NSJSONSerialization JSONObjectWithData:data options:0 error:NULL];
        NSDictionary *result = [[[[RockshinAwakeForm alloc] init] autorelease] run:labels];
        if (!result) return NULL;
        NSData *json = [NSJSONSerialization dataWithJSONObject:result options:0 error:NULL];
        return strdup([[[NSString alloc] initWithData:json encoding:NSUTF8StringEncoding] autorelease].UTF8String);
    }
}

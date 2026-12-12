#import <Cocoa/Cocoa.h>
#import <CoreAudio/CoreAudio.h>
#import <IOKit/IOKitLib.h>
#import <IOKit/i2c/IOI2CInterface.h>
#import <dlfcn.h>
#import <unistd.h>

// Resolve private APIs at runtime. A missing hardware interface leaves sliders unavailable.
static NSDictionary *displayInfo(CGDirectDisplayID number) {
    CFDictionaryRef (*copy)(CGDirectDisplayID) = dlsym(RTLD_DEFAULT, "CoreDisplay_DisplayCreateInfoDictionary");
    return copy ? CFBridgingRelease(copy(number)) : nil;
}

static uint64_t entryID(io_service_t service) {
    uint64_t result = 0;
    IORegistryEntryGetRegistryEntryID(service, &result);
    return result;
}

#if defined(__arm64__)
static uint64_t displayPort(CGDirectDisplayID number, NSDictionary *info) {
    // Pair /dispext0@…/IOMobileFramebufferShim with dispext0:dcpav-service-epic:…
    // on the same controller. Never pick an arbitrary first external proxy.
    NSString *location = info[@"IODisplayLocation"];
    NSString *controller = [[location.stringByDeletingLastPathComponent.lastPathComponent
                             componentsSeparatedByString:@"@"] firstObject];
    if (![controller hasPrefix:@"disp"]) return 0;
    NSString *prefix = [controller stringByAppendingString:@":dcpav-service-epic:"];
    io_iterator_t iter;
    if (IOServiceGetMatchingServices(kIOMainPortDefault, IOServiceMatching("DCPAVServiceProxy"), &iter)) return 0;
    uint64_t result = 0;
    io_service_t proxy;
    while ((proxy = IOIteratorNext(iter))) {
        io_registry_entry_t parent;
        if (!IORegistryEntryGetParentEntry(proxy, kIOServicePlane, &parent)) {
            io_name_t name;
            NSString *type = CFBridgingRelease(IORegistryEntryCreateCFProperty(proxy, CFSTR("Location"), NULL, 0));
            BOOL matches = [type isEqual:@"External"] && !IORegistryEntryGetName(parent, name) &&
                           [@(name) hasPrefix:prefix];
            IOObjectRelease(parent);
            if (matches && result) {
                IOObjectRelease(proxy);
                result = 0;
                break;
            }
            if (matches) result = entryID(proxy);
        }
        IOObjectRelease(proxy);
    }
    IOObjectRelease(iter);
    return result;
}

static bool exchange(io_service_t proxy, uint8_t *packet, int length, uint8_t *reply, uint32_t replyLength) {
    CFTypeRef (*create)(CFAllocatorRef, io_service_t) = dlsym(RTLD_DEFAULT, "IOAVServiceCreateWithService");
    typedef IOReturn (*I2C)(CFTypeRef, uint32_t, uint32_t, void *, uint32_t);
    I2C write = dlsym(RTLD_DEFAULT,"IOAVServiceWriteI2C");
    I2C read = dlsym(RTLD_DEFAULT,"IOAVServiceReadI2C");
    if (!create || !write || !read) return false;
    CFTypeRef av = create(kCFAllocatorDefault, proxy);
    if (!av) return false;
    uint32_t address = 0x37;
    io_registry_entry_t parent;
    if (!IORegistryEntryGetParentEntry(proxy, kIOServicePlane, &parent)) {
        NSString *provider = CFBridgingRelease(IORegistryEntryCreateCFProperty(parent, CFSTR("EPICProviderClass"), NULL, 0));
        if ([provider isEqual:@"AppleDCPMCDP29XX"]) address = 0xb7;
        IOObjectRelease(parent);
    }
    // IOAVService sends the DDC host byte as the subaddress.
    IOReturn status = write(av, address, packet[0], packet + 1, length - 1);
    if (!status) {
        usleep(50000); // DDC/CI requires at least 40 ms before fetching a reply.
        if (reply) status = read(av, address, 0, reply, replyLength);
    }
    CFRelease(av);
    return status == kIOReturnSuccess;
}
#else
static uint64_t displayPort(CGDirectDisplayID number, NSDictionary *info) {
    CGError (*lookup)(CGDirectDisplayID, io_service_t *) = dlsym(RTLD_DEFAULT, "CGSServiceForDisplayNumber");
    io_service_t framebuffer = 0;
    if (lookup) lookup(number, &framebuffer);
    if (!framebuffer) return 0;
    uint64_t result = entryID(framebuffer);
    IOObjectRelease(framebuffer);
    return result;
}

static bool exchange(io_service_t framebuffer, uint8_t *packet, int length, uint8_t *reply, uint32_t replyLength) {
    IOItemCount count;
    if (IOFBGetI2CInterfaceCount(framebuffer, &count)) return false;
    for (IOOptionBits bus = 0; bus < count; bus++) {
        io_service_t interface;
        if (IOFBCopyI2CInterfaceForBus(framebuffer, bus, &interface)) continue;
        NSNumber *types = CFBridgingRelease(IORegistryEntryCreateCFProperty(interface, CFSTR(kIOI2CTransactionTypesKey), NULL, 0));
        IOI2CConnectRef connection;
        IOReturn status = IOI2CInterfaceOpen(interface, 0, &connection);
        IOObjectRelease(interface);
        if (status) continue;
        IOI2CRequest request = {0};
        request.sendAddress = 0x6e;
        request.sendTransactionType = kIOI2CSimpleTransactionType;
        request.sendBuffer = (vm_address_t)packet;
        request.sendBytes = length;
        if (reply) {
            request.replyAddress = 0x6f;
            request.replySubAddress = 0x51;
            request.replyTransactionType = (types.unsignedIntValue & (1 << kIOI2CDDCciReplyTransactionType))
                ? kIOI2CDDCciReplyTransactionType : kIOI2CSimpleTransactionType;
            request.replyBuffer = (vm_address_t)reply;
            request.replyBytes = replyLength;
            request.minReplyDelay = 50000000; // Intel mach absolute time is in ns.
        }
        status = IOI2CSendRequest(connection, 0, &request);
        IOI2CInterfaceClose(connection, 0);
        if (!status && !request.result) {
            if (!reply) usleep(50000);
            return true;
        }
    }
    return false;
}
#endif

static NSString *identity(CGDirectDisplayID number, uint64_t port) {
    CFUUIDRef uuid = CGDisplayCreateUUIDFromDisplayID(number);
    if (!uuid) return nil;
    NSString *token = CFBridgingRelease(CFUUIDCreateString(NULL, uuid));
    CFRelease(uuid);
    return [NSString stringWithFormat:@"%u-%@-%llu", number, token, port];
}

static NSString *displayAudioName(NSString **uid) {
    AudioObjectPropertyAddress property = {kAudioHardwarePropertyDefaultOutputDevice,
        kAudioObjectPropertyScopeGlobal, kAudioObjectPropertyElementMain};
    AudioDeviceID device;
    UInt32 size = sizeof(device);
    if (AudioObjectGetPropertyData(kAudioObjectSystemObject, &property, 0, NULL, &size, &device)) return nil;
    UInt32 transport;
    property.mSelector = kAudioDevicePropertyTransportType;
    if (AudioObjectGetPropertyData(device, &property, 0, NULL, &size, &transport) ||
        (transport != kAudioDeviceTransportTypeDisplayPort && transport != kAudioDeviceTransportTypeHDMI)) return nil;
    CFStringRef deviceUID = NULL;
    property.mSelector = kAudioDevicePropertyDeviceUID;
    size = sizeof(deviceUID);
    if (AudioObjectGetPropertyData(device, &property, 0, NULL, &size, &deviceUID)) return nil;
    *uid = CFBridgingRelease(deviceUID);
    CFStringRef name = NULL;
    property.mSelector = kAudioObjectPropertyName;
    size = sizeof(name);
    if (AudioObjectGetPropertyData(device, &property, 0, NULL, &size, &name)) return nil;
    return CFBridgingRelease(name);
}

char *display_list(void) {
    @autoreleasepool {
        CGDirectDisplayID numbers[32];
        uint32_t count = 0;
        if (CGGetActiveDisplayList(32, numbers, &count)) return NULL;
        NSMutableArray *rows = [NSMutableArray array];
        for (uint32_t i = 0; i < count; i++) {
            CGDirectDisplayID number = numbers[i];
            if (CGDisplayIsBuiltin(number)) continue;
            NSDictionary *info = displayInfo(number);
            if ([info[@"kCGDisplayIsVirtualDevice"] boolValue] || [info[@"kCGDisplayIsAirPlay"] boolValue]) continue;
            uint64_t port = displayPort(number, info);
            NSDictionary *names = info[@"DisplayProductName"];
            NSString *name = names[@"en_US"] ?: names.allValues.firstObject;
            NSString *token = identity(number, port);
            if (!token) return NULL;
            [rows addObject:[@{@"Number":@(number), @"ID":token, @"Port":@(port),
                @"Name":name ?: [NSString stringWithFormat:@"#%u", number]} mutableCopy]];
        }
        if (rows.count) {
            NSString *uid = nil;
            NSString *output = displayAudioName(&uid);
            NSMutableDictionary *match = nil;
            for (NSMutableDictionary *row in rows) {
                if (!output || (rows.count > 1 && [output caseInsensitiveCompare:row[@"Name"]] != NSOrderedSame)) continue;
                if (match) { match = nil; break; }
                match = row;
            }
            if (uid.length) match[@"AudioOutput"] = uid;
        }
        NSData *data = [NSJSONSerialization dataWithJSONObject:rows options:0 error:nil];
        if (!data) return NULL;
        return strndup(data.bytes, data.length);
    }
}

int display_transfer(uint32_t number, uint64_t port, const char *id, uint8_t *packet, int length, uint8_t *reply, uint32_t replyLength) {
    @autoreleasepool {
        if (!CGDisplayIsActive(number) || CGDisplayIsBuiltin(number) || ![identity(number, port) isEqual:@(id)] ||
            displayPort(number, displayInfo(number)) != port) return -1;
        io_service_t service = IOServiceGetMatchingService(kIOMainPortDefault, IORegistryEntryIDMatching(port));
        if (!service) return -1;
        bool ok = exchange(service, packet, length, reply, replyLength);
        IOObjectRelease(service);
        return ok ? 0 : 1;
    }
}

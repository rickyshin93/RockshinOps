#include "native_darwin.h"
#include <CoreFoundation/CoreFoundation.h>
#include <IOKit/IOKitLib.h>
#include <IOKit/ps/IOPowerSources.h>
#include <IOKit/ps/IOPSKeys.h>
#include <mach/mach.h>
#include <mach/mach_time.h>
#include <mach/processor_info.h>
#include <libproc.h>
#include <sys/proc_info.h>
#include <sys/resource.h>
#include <sys/sysctl.h>
#include <sys/time.h>
#include <net/if.h>
#include <net/if_dl.h>
#include <net/route.h>
#include <sys/socket.h>
#include <os/lock.h>
#include <errno.h>
#include <stdlib.h>
#include <stdio.h>
#include <string.h>

void lo_free(void *ptr) { free(ptr); }

int lo_sysctl_string(const char *name, char *out, size_t size) {
    return sysctlbyname(name, out, &size, NULL, 0);
}
uint64_t lo_sysctl_number(const char *name) {
    uint64_t value = 0;
    size_t size = sizeof(value);
    if (sysctlbyname(name, &value, &size, NULL, 0) != 0) return 0;
    return value;
}

lo_machine_identity lo_read_machine_identity(void) {
    lo_machine_identity identity = {0};
    io_registry_entry_t product = IORegistryEntryFromPath(kIOMainPortDefault, "IODeviceTree:/product");
    if (product) {
        CFTypeRef name = IORegistryEntryCreateCFProperty(product, CFSTR("product-name"), kCFAllocatorDefault, 0);
        if (name && CFGetTypeID(name) == CFDataGetTypeID()) {
            CFIndex length = CFDataGetLength(name);
            if (length > 0 && length < sizeof(identity.name))
                memcpy(identity.name, CFDataGetBytePtr(name), length);
        }
        if (name) CFRelease(name);
        IOObjectRelease(product);
    }
    io_service_t platform = IOServiceGetMatchingService(kIOMainPortDefault, IOServiceMatching("IOPlatformExpertDevice"));
    if (platform) {
        CFTypeRef serial = IORegistryEntryCreateCFProperty(platform, CFSTR(kIOPlatformSerialNumberKey), kCFAllocatorDefault, 0);
        if (serial && CFGetTypeID(serial) == CFStringGetTypeID())
            CFStringGetCString(serial, identity.serial, sizeof(identity.serial), kCFStringEncodingUTF8);
        if (serial) CFRelease(serial);
        IOObjectRelease(platform);
    }
    io_iterator_t iterator;
    if (IOServiceGetMatchingServices(kIOMainPortDefault, IOServiceMatching("IOAccelerator"), &iterator) == KERN_SUCCESS) {
        io_object_t service;
        while ((service = IOIteratorNext(iterator))) {
            CFTypeRef cores = IORegistryEntryCreateCFProperty(service, CFSTR("gpu-core-count"), kCFAllocatorDefault, 0);
            if (cores) {
                int64_t val = 0;
                if (CFGetTypeID(cores) == CFNumberGetTypeID() && CFNumberGetValue(cores, kCFNumberSInt64Type, &val) && val > 0) {
                    identity.gpu_cores = (int)val;
                }
                CFRelease(cores);
            }
            IOObjectRelease(service);
            if (identity.gpu_cores > 0) break;
        }
        IOObjectRelease(iterator);
    }
    return identity;
}

int lo_read_cpu(lo_cpu **out, int *count) {
    natural_t cores = 0;
    processor_info_array_t info;
    mach_msg_type_number_t length = 0;
    mach_port_t host = mach_host_self();
    kern_return_t result = host_processor_info(host, PROCESSOR_CPU_LOAD_INFO, &cores, &info, &length);
    mach_port_deallocate(mach_task_self(), host);
    if (result != KERN_SUCCESS) return result;
    lo_cpu *items = calloc(cores, sizeof(lo_cpu));
    if (!items) { vm_deallocate(mach_task_self(), (vm_address_t)info, length * sizeof(integer_t)); return ENOMEM; }
    for (unsigned int i = 0; i < cores; i++) {
        items[i] = (lo_cpu){info[i * CPU_STATE_MAX + CPU_STATE_USER], info[i * CPU_STATE_MAX + CPU_STATE_SYSTEM],
                           info[i * CPU_STATE_MAX + CPU_STATE_IDLE], info[i * CPU_STATE_MAX + CPU_STATE_NICE]};
    }
    vm_deallocate(mach_task_self(), (vm_address_t)info, length * sizeof(integer_t));
    *out = items; *count = cores;
    return 0;
}

static uint64_t cached_memsize = 0;
static os_unfair_lock mib_lock = OS_UNFAIR_LOCK_INIT;
static int mib_initialized = 0;
static int swap_mib[4]; size_t swap_mib_len = 0;
static int pressure_mib[4]; size_t pressure_mib_len = 0;
static int boottime_mib[2] = {CTL_KERN, KERN_BOOTTIME};

static void ensure_mibs(void) {
    if (mib_initialized) return;
    os_unfair_lock_lock(&mib_lock);
    if (!mib_initialized) {
        size_t len = 4;
        if (sysctlnametomib("vm.swapusage", swap_mib, &len) == 0) swap_mib_len = len;
        len = 4;
        if (sysctlnametomib("kern.memorystatus_vm_pressure_level", pressure_mib, &len) == 0) pressure_mib_len = len;
        if (!cached_memsize) cached_memsize = lo_sysctl_number("hw.memsize");
        mib_initialized = 1;
    }
    os_unfair_lock_unlock(&mib_lock);
}

static int read_cpu_into(lo_cpu *out, int cap, int *count) {
    natural_t cores = 0;
    processor_info_array_t info;
    mach_msg_type_number_t length = 0;
    mach_port_t host = mach_host_self();
    kern_return_t result = host_processor_info(host, PROCESSOR_CPU_LOAD_INFO, &cores, &info, &length);
    mach_port_deallocate(mach_task_self(), host);
    if (result != KERN_SUCCESS) return result;
    int n = (int)cores;
    if (n > cap) n = cap;
    for (int i = 0; i < n; i++) {
        out[i] = (lo_cpu){info[i * CPU_STATE_MAX + CPU_STATE_USER], info[i * CPU_STATE_MAX + CPU_STATE_SYSTEM],
                          info[i * CPU_STATE_MAX + CPU_STATE_IDLE], info[i * CPU_STATE_MAX + CPU_STATE_NICE]};
    }
    vm_deallocate(mach_task_self(), (vm_address_t)info, length * sizeof(integer_t));
    *count = n;
    return 0;
}

lo_memory lo_read_memory(void) {
    ensure_mibs();
    lo_memory m = {0};
    vm_statistics64_data_t v;
    mach_msg_type_number_t count = HOST_VM_INFO64_COUNT;
    mach_port_t host = mach_host_self();
    m.error = host_statistics64(host, HOST_VM_INFO64, (host_info64_t)&v, &count);
    mach_port_deallocate(mach_task_self(), host);
    if (m.error) return m;
    m.total = cached_memsize;
    if (!m.total) { m.error = EINVAL; return m; }
    uint64_t page = vm_kernel_page_size;
    m.active = v.active_count * page; m.inactive = v.inactive_count * page;
    m.speculative = v.speculative_count * page; m.wired = v.wire_count * page;
    m.compressed = v.compressor_page_count * page; m.purgeable = v.purgeable_count * page;
    m.external = v.external_page_count * page;
    struct xsw_usage swap;
    size_t size = sizeof(swap);
    int swap_res = swap_mib_len
        ? sysctl(swap_mib, (u_int)swap_mib_len, &swap, &size, NULL, 0)
        : sysctlbyname("vm.swapusage", &swap, &size, NULL, 0);
    if (swap_res == 0) {
        m.swap_used = swap.xsu_used; m.swap_total = swap.xsu_total;
    } else { m.swap_error = errno; }
    size = sizeof(m.pressure);
    int press_res = pressure_mib_len
        ? sysctl(pressure_mib, (u_int)pressure_mib_len, &m.pressure, &size, NULL, 0)
        : sysctlbyname("kern.memorystatus_vm_pressure_level", &m.pressure, &size, NULL, 0);
    if (press_res) m.pressure = 0;
    return m;
}

static int number(CFDictionaryRef dictionary, CFStringRef key, int64_t *value) {
    if (!dictionary || CFGetTypeID(dictionary) != CFDictionaryGetTypeID()) return 0;
    CFTypeRef field = CFDictionaryGetValue(dictionary, key);
    return field && CFGetTypeID(field) == CFNumberGetTypeID() && CFNumberGetValue(field, kCFNumberSInt64Type, value);
}
static int boolean(CFDictionaryRef dictionary, CFStringRef key) {
    return dictionary && CFDictionaryGetValue(dictionary, key) == kCFBooleanTrue;
}

static os_unfair_lock gpu_lock = OS_UNFAIR_LOCK_INIT;
static io_object_t cached_gpu_service = 0;
static char cached_gpu_model[128] = {0};

static int read_gpu_from_service(io_object_t service, lo_gpu *gpu) {
    CFTypeRef stats = IORegistryEntryCreateCFProperty(service, CFSTR("PerformanceStatistics"), kCFAllocatorDefault, 0);
    if (!stats) return 0;
    int ok = 0;
    int64_t utilization, memory;
    if (number(stats, CFSTR("Device Utilization %"), &utilization) && utilization >= 0 && utilization <= 100 &&
        number(stats, CFSTR("In use system memory"), &memory) && memory >= 0) {
        gpu->usage = utilization; gpu->memory = memory; gpu->available = 1;
        ok = 1;
    }
    CFRelease(stats);
    return ok;
}

lo_gpu lo_read_gpu(void) {
    lo_gpu gpu = {0};
    os_unfair_lock_lock(&gpu_lock);
    if (cached_gpu_service && read_gpu_from_service(cached_gpu_service, &gpu)) {
        memcpy(gpu.name, cached_gpu_model, sizeof(gpu.name));
        os_unfair_lock_unlock(&gpu_lock);
        return gpu;
    }
    if (cached_gpu_service) {
        IOObjectRelease(cached_gpu_service);
        cached_gpu_service = 0;
        cached_gpu_model[0] = 0;
    }
    io_iterator_t iterator;
    if (IOServiceGetMatchingServices(kIOMainPortDefault, IOServiceMatching("IOAccelerator"), &iterator) == KERN_SUCCESS) {
        io_object_t service;
        while ((service = IOIteratorNext(iterator))) {
            if (read_gpu_from_service(service, &gpu)) {
                CFTypeRef model = IORegistryEntryCreateCFProperty(service, CFSTR("model"), kCFAllocatorDefault, 0);
                if (model && CFGetTypeID(model) == CFStringGetTypeID()) {
                    CFStringGetCString(model, cached_gpu_model, sizeof(cached_gpu_model), kCFStringEncodingUTF8);
                }
                if (model) CFRelease(model);
                memcpy(gpu.name, cached_gpu_model, sizeof(gpu.name));
                cached_gpu_service = service;
                break;
            }
            IOObjectRelease(service);
        }
        IOObjectRelease(iterator);
    }
    os_unfair_lock_unlock(&gpu_lock);
    return gpu;
}

static os_unfair_lock disk_lock = OS_UNFAIR_LOCK_INIT;
static io_object_t cached_disk_services[LO_MAX_DISKS];
static char cached_disk_ids[LO_MAX_DISKS][128];
static int cached_disk_count = 0;
static uint64_t cached_disk_tick = 0;

static void release_cached_disks(void) {
    for (int i = 0; i < cached_disk_count; i++) IOObjectRelease(cached_disk_services[i]);
    cached_disk_count = 0;
}

static int read_disk_from_cache(lo_io *out, int cap, int *count) {
    if (cached_disk_count <= 0) return 0;
    int n = 0;
    for (int i = 0; i < cached_disk_count && n < cap; i++) {
        CFTypeRef stats = IORegistryEntryCreateCFProperty(cached_disk_services[i], CFSTR("Statistics"), kCFAllocatorDefault, 0);
        int64_t read = 0, write = 0;
        if (!stats || !number(stats, CFSTR("Bytes (Read)"), &read) || !number(stats, CFSTR("Bytes (Write)"), &write)) {
            if (stats) CFRelease(stats);
            return 0;
        }
        CFRelease(stats);
        out[n] = (lo_io){.read = read, .write = write, .up = 1};
        memcpy(out[n].id, cached_disk_ids[i], sizeof(out[n].id));
        n++;
    }
    *count = n;
    return n > 0;
}

static int read_disk_into(lo_io *out, int cap, int *count) {
    os_unfair_lock_lock(&disk_lock);
    // Re-enumerate block storage drivers periodically to catch hot-plugged external drives.
    if (cached_disk_count > 0 && (++cached_disk_tick % 15) != 0 && read_disk_from_cache(out, cap, count)) {
        os_unfair_lock_unlock(&disk_lock);
        return 0;
    }
    release_cached_disks();
    io_iterator_t iterator;
    int result = IOServiceGetMatchingServices(kIOMainPortDefault, IOServiceMatching("IOBlockStorageDriver"), &iterator);
    if (result) {
        os_unfair_lock_unlock(&disk_lock);
        return result;
    }
    int n = 0;
    io_object_t service;
    while ((service = IOIteratorNext(iterator))) {
        CFTypeRef stats = IORegistryEntryCreateCFProperty(service, CFSTR("Statistics"), kCFAllocatorDefault, 0);
        int64_t read = 0, write = 0;
        if (stats && number(stats, CFSTR("Bytes (Read)"), &read) && number(stats, CFSTR("Bytes (Write)"), &write) && n < cap) {
            uint64_t id = 0;
            IORegistryEntryGetRegistryEntryID(service, &id);
            out[n] = (lo_io){.read = read, .write = write, .up = 1};
            snprintf(out[n].id, sizeof(out[n].id), "%llu", id);
            if (cached_disk_count < LO_MAX_DISKS) {
                cached_disk_services[cached_disk_count] = service;
                memcpy(cached_disk_ids[cached_disk_count], out[n].id, sizeof(out[n].id));
                cached_disk_count++;
                service = 0;
            }
            n++;
        }
        if (stats) CFRelease(stats);
        if (service) IOObjectRelease(service);
    }
    IOObjectRelease(iterator);
    os_unfair_lock_unlock(&disk_lock);
    *count = n;
    return n ? 0 : ENODEV;
}

int lo_read_disk(lo_io **out, int *count) {
    lo_io *items = malloc(LO_MAX_DISKS * sizeof(lo_io));
    if (!items) return ENOMEM;
    int n = 0;
    int err = read_disk_into(items, LO_MAX_DISKS, &n);
    if (err) { free(items); *out = NULL; *count = 0; return err; }
    *out = items; *count = n;
    return 0;
}

static os_unfair_lock net_lock = OS_UNFAIR_LOCK_INIT;
static char *net_scratch = NULL;
static size_t net_scratch_cap = 0;

static int read_network_into(lo_io *out, int cap, int *count) {
    int mib[] = {CTL_NET, PF_ROUTE, 0, 0, NET_RT_IFLIST2, 0};
    os_unfair_lock_lock(&net_lock);
    size_t length = net_scratch_cap;
    if (length == 0 || sysctl(mib, 6, net_scratch, &length, NULL, 0) != 0) {
        if (length != 0 && errno != ENOMEM) {
            int err = errno;
            os_unfair_lock_unlock(&net_lock);
            return err;
        }
        if (sysctl(mib, 6, NULL, &length, NULL, 0)) {
            int err = errno;
            os_unfair_lock_unlock(&net_lock);
            return err;
        }
        size_t alloc_size = length + length / 4 + 4096;
        char *grown = realloc(net_scratch, alloc_size);
        if (!grown) {
            os_unfair_lock_unlock(&net_lock);
            return ENOMEM;
        }
        net_scratch = grown;
        net_scratch_cap = alloc_size;
        length = alloc_size;
        if (sysctl(mib, 6, net_scratch, &length, NULL, 0)) {
            int err = errno;
            os_unfair_lock_unlock(&net_lock);
            return err;
        }
    }
    int n = 0;
    for (char *cursor = net_scratch; cursor < net_scratch + length;) {
        struct if_msghdr *header = (struct if_msghdr *)cursor;
        if (!header->ifm_msglen || cursor + header->ifm_msglen > net_scratch + length) {
            os_unfair_lock_unlock(&net_lock);
            return EINVAL;
        }
        if (header->ifm_type == RTM_IFINFO2 && n < cap) {
            struct if_msghdr2 *info = (struct if_msghdr2 *)cursor;
            if (!(info->ifm_flags & IFF_LOOPBACK)) {
                int named = 0;
                if ((info->ifm_addrs & RTA_IFP) && header->ifm_msglen >= sizeof(struct if_msghdr2) + sizeof(struct sockaddr_dl)) {
                    const struct sockaddr_dl *sdl = (const struct sockaddr_dl *)(info + 1);
                    const char *end = cursor + header->ifm_msglen;
                    if (sdl->sdl_family == AF_LINK && sdl->sdl_nlen > 0 && sdl->sdl_nlen < sizeof(out[n].id) &&
                        sdl->sdl_data + sdl->sdl_nlen <= end) {
                        memcpy(out[n].id, sdl->sdl_data, sdl->sdl_nlen);
                        out[n].id[sdl->sdl_nlen] = '\0';
                        named = 1;
                    }
                }
                if (!named) {
                    if_indextoname(info->ifm_index, out[n].id);
                }
                out[n].read = info->ifm_data.ifi_ibytes;
                out[n].write = info->ifm_data.ifi_obytes;
                out[n].up = !!(info->ifm_flags & IFF_UP);
                n++;
            }
        }
        cursor += header->ifm_msglen;
    }
    os_unfair_lock_unlock(&net_lock);
    *count = n;
    return 0;
}

int lo_read_network(lo_io **out, int *count) {
    lo_io *items = calloc(LO_MAX_NETWORKS, sizeof(lo_io));
    if (!items) return ENOMEM;
    int n = 0;
    int err = read_network_into(items, LO_MAX_NETWORKS, &n);
    if (err) { free(items); *out = NULL; *count = 0; return err; }
    *out = items; *count = n;
    return 0;
}

static os_unfair_lock battery_lock = OS_UNFAIR_LOCK_INIT;
static io_service_t cached_battery_service = 0;
static int64_t cached_design_capacity = 0;

static int read_service_int64(io_service_t service, CFStringRef key, int64_t *value) {
    CFTypeRef prop = IORegistryEntryCreateCFProperty(service, key, kCFAllocatorDefault, 0);
    if (!prop) return 0;
    int ok = CFGetTypeID(prop) == CFNumberGetTypeID() && CFNumberGetValue(prop, kCFNumberSInt64Type, value);
    CFRelease(prop);
    return ok;
}

static int read_battery_props(io_service_t service, lo_battery *b) {
    int64_t maximum = 0, design = cached_design_capacity, value = 0, voltage = 0, current = 0;
    int any = 0;
    if (design <= 0 && read_service_int64(service, CFSTR("DesignCapacity"), &design) && design > 0) {
        cached_design_capacity = design;
        any = 1;
    }
    if (design > 0 && read_service_int64(service, CFSTR("AppleRawMaxCapacity"), &maximum)) {
        b->health_valid = 1; b->health = (double)maximum / design * 100;
        any = 1;
    }
    if (read_service_int64(service, CFSTR("CycleCount"), &value)) { b->cycles_valid = 1; b->cycles = value; any = 1; }
    if (read_service_int64(service, CFSTR("Voltage"), &voltage) && read_service_int64(service, CFSTR("InstantAmperage"), &current)) {
        b->volts = (double)voltage / 1000;
        b->amps = (double)(int32_t)current / 1000;
        b->watts_valid = 1; b->watts = b->volts * b->amps;
        any = 1;
    }
    if (read_service_int64(service, CFSTR("Temperature"), &value)) { b->temperature_valid = 1; b->temperature = (double)value / 100; any = 1; }
    if (b->external) {
        CFTypeRef adapter = IORegistryEntryCreateCFProperty(service, CFSTR("AdapterDetails"), kCFAllocatorDefault, 0);
        if (adapter) {
            if (number(adapter, CFSTR("Watts"), &value) && value > 0) {
                b->adapter_watts = (double)value;
                any = 1;
            }
            CFRelease(adapter);
        }
    }
    CFTypeRef telemetry = IORegistryEntryCreateCFProperty(service, CFSTR("PowerTelemetryData"), kCFAllocatorDefault, 0);
    if (telemetry) {
        if (number(telemetry, CFSTR("SystemLoad"), &value) && value >= 0) { b->system_watts_valid = 1; b->system_watts = (double)value / 1000; any = 1; }
        if (b->external && number(telemetry, CFSTR("SystemPowerIn"), &value) && value >= 0) {
            b->input_watts = (double)value / 1000;
            any = 1;
        }
        CFRelease(telemetry);
    }
    return any;
}

lo_battery lo_read_battery(void) {
    lo_battery b = {.minutes = -1, .input_watts = -1};
    CFTypeRef sources = IOPSCopyPowerSourcesInfo();
    if (!sources) { b.error = EIO; return b; }
    CFArrayRef list = IOPSCopyPowerSourcesList(sources);
    if (!list) { CFRelease(sources); b.error = EIO; return b; }
    for (CFIndex i = 0; i < CFArrayGetCount(list); i++) {
        CFDictionaryRef info = IOPSGetPowerSourceDescription(sources, CFArrayGetValueAtIndex(list, i));
        CFTypeRef type = info ? CFDictionaryGetValue(info, CFSTR(kIOPSTypeKey)) : NULL;
        if (!type || !CFEqual(type, CFSTR(kIOPSInternalBatteryType)) || !boolean(info, CFSTR(kIOPSIsPresentKey))) continue;
        int64_t current = 0, maximum = 0, minutes = -1;
        b.present = 1;
        if (!number(info, CFSTR(kIOPSCurrentCapacityKey), &current) || !number(info, CFSTR(kIOPSMaxCapacityKey), &maximum) || maximum <= 0) {
            b.error = EINVAL; break;
        }
        b.percent = (double)current / maximum * 100;
        CFTypeRef power = CFDictionaryGetValue(info, CFSTR(kIOPSPowerSourceStateKey));
        b.external = power && CFEqual(power, CFSTR(kIOPSACPowerValue));
        b.charging = b.external && boolean(info, CFSTR(kIOPSIsChargingKey));
        number(info, b.charging ? CFSTR(kIOPSTimeToFullChargeKey) : CFSTR(kIOPSTimeToEmptyKey), &minutes);
        b.minutes = minutes;
        break;
    }
    CFRelease(list); CFRelease(sources);
    if (!b.present || b.error) return b;
    os_unfair_lock_lock(&battery_lock);
    if (cached_battery_service && read_battery_props(cached_battery_service, &b)) {
        os_unfair_lock_unlock(&battery_lock);
    } else {
        if (cached_battery_service) {
            IOObjectRelease(cached_battery_service);
            cached_battery_service = 0;
            cached_design_capacity = 0;
        }
        io_service_t service = IOServiceGetMatchingService(kIOMainPortDefault, IOServiceMatching("AppleSmartBattery"));
        if (service) {
            if (read_battery_props(service, &b)) {
                cached_battery_service = service;
            } else {
                IOObjectRelease(service);
            }
        }
        os_unfair_lock_unlock(&battery_lock);
    }
    // Fall back to powerd XPC only when AppleSmartBattery did not expose AdapterDetails.Watts.
    if (b.external && b.adapter_watts <= 0) {
        CFDictionaryRef adapter = IOPSCopyExternalPowerAdapterDetails();
        if (adapter) {
            int64_t watts;
            if (number(adapter, CFSTR(kIOPSPowerAdapterWattsKey), &watts) && watts > 0) b.adapter_watts = watts;
            CFRelease(adapter);
        }
    }
    return b;
}

static mach_timebase_info_data_t cached_timebase = {0, 0};

static os_unfair_lock pids_lock = OS_UNFAIR_LOCK_INIT;
static int *pids_scratch = NULL;
static int pids_scratch_cap = 0;

int lo_read_processes_into(lo_process_stat *out, int cap, int *count, int *total) {
    if (!cached_timebase.denom) {
        mach_timebase_info_data_t tb;
        kern_return_t timing = mach_timebase_info(&tb);
        if (timing != KERN_SUCCESS) return timing;
        cached_timebase = tb;
    }
    int estimate = proc_listallpids(NULL, 0);
    if (estimate <= 0) return errno ? errno : EIO;
    int need = estimate * 2;
    os_unfair_lock_lock(&pids_lock);
    if (need > pids_scratch_cap) {
        int *grown = realloc(pids_scratch, (size_t)need * sizeof(int));
        if (!grown) { os_unfair_lock_unlock(&pids_lock); return ENOMEM; }
        pids_scratch = grown;
        pids_scratch_cap = need;
    }
    int length = proc_listallpids(pids_scratch, pids_scratch_cap * (int)sizeof(int));
    if (length <= 0) {
        int err = errno ? errno : EIO;
        os_unfair_lock_unlock(&pids_lock);
        return err;
    }
    if (length > cap) {
        os_unfair_lock_unlock(&pids_lock);
        *total = length;
        return ENOBUFS;
    }
    int n = 0;
    *total = 0;
    uint32_t numer = cached_timebase.numer, denom = cached_timebase.denom;
    for (int i = 0; i < length; i++) {
        int pid = pids_scratch[i];
        if (pid <= 0) continue;
        (*total)++;
        struct rusage_info_v2 usage;
        struct proc_taskallinfo info;
        if (proc_pid_rusage(pid, RUSAGE_INFO_V2, (rusage_info_t *)&usage) != 0 ||
            proc_pidinfo(pid, PROC_PIDTASKALLINFO, 0, &info, sizeof(info)) != sizeof(info)) continue;
        lo_process_stat *p = &out[n++];
        p->pid = pid; p->uid = info.pbsd.pbi_uid; p->threads = info.ptinfo.pti_threadnum;
        p->start = usage.ri_proc_start_abstime;
        // proc_pid_rusage CPU counters are Mach absolute ticks on Apple Silicon.
        p->cpu_time = (uint64_t)(((__uint128_t)usage.ri_user_time + usage.ri_system_time) * numer / denom);
        p->memory = usage.ri_phys_footprint; p->read = usage.ri_diskio_bytesread; p->write = usage.ri_diskio_byteswritten;
        const char *src = info.pbsd.pbi_name[0] ? info.pbsd.pbi_name : info.pbsd.pbi_comm;
        size_t slen = strnlen(src, sizeof(p->comm) - 1);
        memcpy(p->comm, src, slen);
        memset(p->comm + slen, 0, sizeof(p->comm) - slen);
    }
    os_unfair_lock_unlock(&pids_lock);
    *count = n;
    return 0;
}

int lo_read_processes(lo_process_stat **out, int *count, int *total) {
    int cap = 1024;
    for (;;) {
        lo_process_stat *items = malloc((size_t)cap * sizeof(lo_process_stat));
        if (!items) return ENOMEM;
        int err = lo_read_processes_into(items, cap, count, total);
        if (err == ENOBUFS) {
            free(items);
            cap = (*total > cap ? *total : cap) * 2;
            continue;
        }
        if (err) { free(items); return err; }
        *out = items;
        return 0;
    }
}

void lo_read_process_identity(int pid, char *name, size_t name_len, char *path, size_t path_len) {
    if (name && name_len > 0) {
        name[0] = 0;
        proc_name(pid, name, (uint32_t)name_len);
    }
    if (path && path_len > 0) {
        path[0] = 0;
        proc_pidpath(pid, path, (uint32_t)path_len);
    }
}

double lo_uptime(void) {
    struct timeval boot, now;
    size_t length = sizeof(boot);
    if (sysctl(boottime_mib, 2, &boot, &length, NULL, 0) || gettimeofday(&now, NULL)) return -1;
    return (double)(now.tv_sec - boot.tv_sec) + (double)(now.tv_usec - boot.tv_usec) / 1000000;
}

void lo_read_hardware(lo_hardware *hw) {
    memset(hw, 0, sizeof(*hw));
    hw->cpu_error = read_cpu_into(hw->cpus, LO_MAX_CPUS, &hw->cpu_count);
    hw->memory = lo_read_memory();
    hw->gpu = lo_read_gpu();
    hw->disk_error = read_disk_into(hw->disks, LO_MAX_DISKS, &hw->disk_count);
    hw->network_error = read_network_into(hw->networks, LO_MAX_NETWORKS, &hw->network_count);
    hw->battery = lo_read_battery();
    hw->uptime = lo_uptime();
}

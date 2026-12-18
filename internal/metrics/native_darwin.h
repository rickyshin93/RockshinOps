#ifndef ROCKSHINOPS_NATIVE_H
#define ROCKSHINOPS_NATIVE_H
#include <stdint.h>
#include <stddef.h>

typedef struct { uint32_t user, system, idle, nice; } lo_cpu;
typedef struct {
    uint64_t total, active, inactive, speculative, wired, compressed, purgeable, external;
    uint64_t swap_used, swap_total;
    int pressure, error, swap_error;
} lo_memory;
typedef struct { char id[128]; uint64_t read, write; int up; } lo_io;
typedef struct { char name[128]; double usage; uint64_t memory; int available; } lo_gpu;
typedef struct {
    int present, charging, external, minutes, health_valid, cycles_valid, watts_valid, system_watts_valid, temperature_valid, error;
    double percent, health, watts, system_watts, temperature, adapter_watts, input_watts, volts, amps;
    int cycles;
} lo_battery;
typedef struct {
    int pid, threads; uint32_t uid;
    uint64_t start, cpu_time, memory, read, write;
    char comm[32];
} lo_process_stat;

#define LO_MAX_CPUS 256
#define LO_MAX_DISKS 64
#define LO_MAX_NETWORKS 128

typedef struct {
    lo_cpu cpus[LO_MAX_CPUS];
    int cpu_count, cpu_error;
    lo_memory memory;
    lo_gpu gpu;
    lo_io disks[LO_MAX_DISKS];
    int disk_count, disk_error;
    lo_io networks[LO_MAX_NETWORKS];
    int network_count, network_error;
    lo_battery battery;
    double uptime;
} lo_hardware;

void lo_read_hardware(lo_hardware *hw);
int lo_read_cpu(lo_cpu **out, int *count);
lo_memory lo_read_memory(void);
lo_gpu lo_read_gpu(void);
typedef struct { char name[256], serial[128]; int gpu_cores; } lo_machine_identity;
lo_machine_identity lo_read_machine_identity(void);
int lo_read_disk(lo_io **out, int *count);
int lo_read_network(lo_io **out, int *count);
lo_battery lo_read_battery(void);
int lo_read_processes(lo_process_stat **out, int *count, int *total);
int lo_read_processes_into(lo_process_stat *out, int cap, int *count, int *total);
void lo_read_process_identity(int pid, char *name, size_t name_len, char *path, size_t path_len);
double lo_uptime(void);
int lo_sysctl_string(const char *name, char *out, size_t size);
uint64_t lo_sysctl_number(const char *name);
void lo_free(void *ptr);
#endif

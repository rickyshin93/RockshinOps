#pragma once
#include "Result.h"
#include <IOKit/IOKitLib.h>
#include <stdbool.h>
#include <stdint.h>
#include <string.h>

typedef enum {
    ROCSMCNone = 0,
    ROCSMCFirmware = 1,
    ROCSMCInhibitCHTE = 2,
    ROCSMCInhibitCH0B = 3,
} ROCSMCBackend;

enum {
    ROC_SMC_OK = 0,
    ROC_SMC_ERROR = -1,
    ROC_SMC_UNSUPPORTED = -2,
    ROC_SMC_PREWRITE_ERROR = -3,
};

typedef struct {
    void *ctx;
    int (*read)(void *ctx, uint32_t key, uint32_t size, uint8_t *out);
    int (*write)(void *ctx, uint32_t key, uint32_t size, const uint8_t *in);
} ROCSMCOps;

typedef struct {
    uint32_t key;
    struct { uint8_t major, minor, build, reserved; uint16_t release; } version;
    struct { uint16_t version, length; uint32_t cpu, gpu, memory; } limits;
    struct { uint32_t size, type; uint8_t attributes; } info;
    uint8_t result, status, command;
    uint32_t index;
    uint8_t bytes[32];
} roc_smc_param;
_Static_assert(sizeof(roc_smc_param) == 80, "AppleSMC parameter layout");

enum {
    ROC_SMC_CALL = 2,
    ROC_SMC_READ_BYTES = 5,
    ROC_SMC_WRITE_BYTES = 6,
    ROC_SMC_READ_INFO = 9,
};

static inline uint32_t rocSMCKey(const char k[4]) {
    return ((uint32_t)(uint8_t)k[0] << 24) | ((uint32_t)(uint8_t)k[1] << 16) |
           ((uint32_t)(uint8_t)k[2] << 8) | (uint32_t)(uint8_t)k[3];
}

static inline uint32_t rocReadLE32(const uint8_t b[4]) {
    return (uint32_t)b[0] | ((uint32_t)b[1] << 8) | ((uint32_t)b[2] << 16) | ((uint32_t)b[3] << 24);
}

static inline void rocWriteLE32(uint8_t b[4], uint32_t v) {
    b[0] = (uint8_t)(v & 0xff);
    b[1] = (uint8_t)((v >> 8) & 0xff);
    b[2] = (uint8_t)((v >> 16) & 0xff);
    b[3] = (uint8_t)((v >> 24) & 0xff);
}

static inline bool rocSMCOpen(io_connect_t *conn) {
    *conn = 0;
    io_service_t service = IOServiceGetMatchingService(kIOMainPortDefault, IOServiceMatching("AppleSMC"));
    if (!service) return false;
    kern_return_t kr = IOServiceOpen(service, mach_task_self(), 0, conn);
    IOObjectRelease(service);
    if (kr != KERN_SUCCESS) {
        *conn = 0;
        return false;
    }
    return true;
}

static inline void rocSMCClose(io_connect_t conn) {
    if (conn) IOServiceClose(conn);
}

static inline int rocSMCCall(io_connect_t conn, const roc_smc_param *input, roc_smc_param *output) {
    size_t size = sizeof(*output);
    memset(output, 0, size);
    kern_return_t kr = IOConnectCallStructMethod(conn, ROC_SMC_CALL, input, sizeof(*input), output, &size);
    if (kr == kIOReturnNotPrivileged || kr == kIOReturnUnsupported) return ROC_SMC_UNSUPPORTED;
    // AppleSMC kSMCKeyNotFound (0x84) means the key does not exist on this hardware; distinct from I/O errors.
    if (kr == KERN_SUCCESS && output->result == 0x84) return ROC_SMC_UNSUPPORTED;
    if (kr != KERN_SUCCESS || output->result != 0) return ROC_SMC_ERROR;
    return ROC_SMC_OK;
}

static int rocSMCIOKitRead(void *ctx, uint32_t key, uint32_t size, uint8_t *out) {
    if (size == 0 || size > 32) return ROC_SMC_ERROR;
    io_connect_t conn = *(io_connect_t *)ctx;
    roc_smc_param input = {0}, info = {0}, output = {0};
    input.key = key;
    input.command = ROC_SMC_READ_INFO;
    int rc = rocSMCCall(conn, &input, &info);
    if (rc != ROC_SMC_OK) return rc;
    if (info.info.size != size) return ROC_SMC_ERROR;
    memset(&input, 0, sizeof(input));
    input.key = key;
    input.info.size = size;
    input.command = ROC_SMC_READ_BYTES;
    rc = rocSMCCall(conn, &input, &output);
    if (rc != ROC_SMC_OK) return rc;
    memcpy(out, output.bytes, size);
    return ROC_SMC_OK;
}

static int rocSMCIOKitWrite(void *ctx, uint32_t key, uint32_t size, const uint8_t *in) {
    if (size == 0 || size > 32) return ROC_SMC_PREWRITE_ERROR;
    io_connect_t conn = *(io_connect_t *)ctx;
    roc_smc_param input = {0}, info = {0}, output = {0};
    input.key = key;
    input.command = ROC_SMC_READ_INFO;
    int rc = rocSMCCall(conn, &input, &info);
    if (rc != ROC_SMC_OK) return rc == ROC_SMC_UNSUPPORTED ? ROC_SMC_UNSUPPORTED : ROC_SMC_PREWRITE_ERROR;
    if (info.info.size != size) return ROC_SMC_PREWRITE_ERROR;
    memset(&input, 0, sizeof(input));
    input.key = key;
    input.info.size = size;
    input.info.type = info.info.type;
    input.command = ROC_SMC_WRITE_BYTES;
    memcpy(input.bytes, in, size);
    return rocSMCCall(conn, &input, &output);
}

static inline ROCSMCOps rocSMCIOKitOps(io_connect_t *conn) {
    return (ROCSMCOps){.ctx = conn, .read = rocSMCIOKitRead, .write = rocSMCIOKitWrite};
}

static inline ROCSMCBackend rocSMCDetect(ROCSMCOps ops) {
    uint8_t b1[1], b4[4];
    if (ops.read(ops.ctx, rocSMCKey("bfF0"), 1, b1) == ROC_SMC_OK &&
        ops.read(ops.ctx, rocSMCKey("bfD0"), 4, b4) == ROC_SMC_OK &&
        ops.read(ops.ctx, rocSMCKey("bfE0"), 4, b4) == ROC_SMC_OK) {
        return ROCSMCFirmware;
    }
    int rc = ops.read(ops.ctx, rocSMCKey("CHTE"), 4, b4);
    if (rc == ROC_SMC_OK) return ROCSMCInhibitCHTE;
    // A transient failure must not redirect a CHTE write to another controller's keys.
    if (rc != ROC_SMC_UNSUPPORTED) return ROCSMCNone;
    if (ops.read(ops.ctx, rocSMCKey("CH0B"), 1, b1) == ROC_SMC_OK ||
        ops.read(ops.ctx, rocSMCKey("CH0C"), 1, b1) == ROC_SMC_OK) {
        return ROCSMCInhibitCH0B;
    }
    return ROCSMCNone;
}

static inline bool rocSMCReadFirmware(ROCSMCOps ops, int *limit) {
    uint8_t mode = 0, upper[4] = {0};
    if (ops.read(ops.ctx, rocSMCKey("bfF0"), 1, &mode) != ROC_SMC_OK) return false;
    if (mode == 0) {
        *limit = 100;
        return true;
    }
    if (mode != 2) return false;
    if (ops.read(ops.ctx, rocSMCKey("bfD0"), 4, upper) != ROC_SMC_OK) return false;
    uint32_t value = rocReadLE32(upper);
    if (value < 1 || value >= 100) return false;
    *limit = (int)value;
    return true;
}

static inline bool rocSMCReadSwitches(ROCSMCOps ops, ROCSMCBackend backend, int *inhibited, int *external) {
    if (external) *external = 0;
    if (backend == ROCSMCInhibitCHTE) {
        uint8_t raw[4] = {0};
        if (ops.read(ops.ctx, rocSMCKey("CHTE"), 4, raw) != ROC_SMC_OK) return false;
        *inhibited = (raw[0] | raw[1] | raw[2] | raw[3]) != 0 ? 1 : 0;
        // CH0B/CH0C may independently stop charging. Never fold them into CHTE ownership.
        if (!external) return true;
    } else if (backend != ROCSMCInhibitCH0B) {
        return false;
    }
    uint8_t b = 0, c = 0;
    int rcB = ops.read(ops.ctx, rocSMCKey("CH0B"), 1, &b);
    int rcC = ops.read(ops.ctx, rocSMCKey("CH0C"), 1, &c);
    if ((rcB != ROC_SMC_OK && rcB != ROC_SMC_UNSUPPORTED) ||
        (rcC != ROC_SMC_OK && rcC != ROC_SMC_UNSUPPORTED)) return false;
    if (rcB != ROC_SMC_OK && rcC != ROC_SMC_OK) return backend == ROCSMCInhibitCHTE;
    int *legacy = backend == ROCSMCInhibitCHTE ? external : inhibited;
    *legacy = (rcB == ROC_SMC_OK && b != 0) || (rcC == ROC_SMC_OK && c != 0);
    return true;
}

static inline bool rocSMCReadInhibit(ROCSMCOps ops, ROCSMCBackend backend, int *inhibited) {
    return rocSMCReadSwitches(ops, backend, inhibited, NULL);
}

static inline ROCChargeResult rocSMCWriteFirmware(ROCSMCOps ops, int target, int expected, int minCharge) {
    if (!(target == 100 || (target >= minCharge && target < 100))) return ROCUnsupported;
    uint8_t oldMode = 0, oldUpper[4] = {0}, oldLower[4] = {0};
    if (ops.read(ops.ctx, rocSMCKey("bfF0"), 1, &oldMode) != ROC_SMC_OK ||
        ops.read(ops.ctx, rocSMCKey("bfD0"), 4, oldUpper) != ROC_SMC_OK ||
        ops.read(ops.ctx, rocSMCKey("bfE0"), 4, oldLower) != ROC_SMC_OK) {
        return ROCPreconditionFailed;
    }
    int current = 0;
    if (oldMode == 0) {
        current = 100;
    } else if (oldMode == 2) {
        uint32_t v = rocReadLE32(oldUpper);
        if (v < 1 || v >= 100) return ROCPreconditionFailed;
        current = (int)v;
    } else {
        return ROCPreconditionFailed;
    }
    if (current != expected) return ROCChanged;

    uint8_t off = 0, on = 2;
    if (target == 100) {
        int rc = ops.write(ops.ctx, rocSMCKey("bfF0"), 1, &off);
        if (rc == ROC_SMC_UNSUPPORTED) return ROCUnsupported;
        if (rc == ROC_SMC_PREWRITE_ERROR) return ROCPreconditionFailed;
        if (rc != ROC_SMC_OK) return ROCFailed;
        uint8_t check = 0xff;
        return (ops.read(ops.ctx, rocSMCKey("bfF0"), 1, &check) == ROC_SMC_OK && check == 0) ? ROCSaved : ROCFailed;
    }

    int lower = target > 2 ? target - 2 : 1;
    uint8_t upperBytes[4], lowerBytes[4];
    rocWriteLE32(upperBytes, (uint32_t)target);
    rocWriteLE32(lowerBytes, (uint32_t)lower);

    bool mutated = false;
    int rc = ops.write(ops.ctx, rocSMCKey("bfF0"), 1, &off);
    if (rc == ROC_SMC_UNSUPPORTED) return ROCUnsupported;
    if (rc == ROC_SMC_PREWRITE_ERROR) return ROCPreconditionFailed;
    if (rc != ROC_SMC_PREWRITE_ERROR && rc != ROC_SMC_UNSUPPORTED) mutated = true;
    if (rc == ROC_SMC_OK) {
        rc = ops.write(ops.ctx, rocSMCKey("bfD0"), 4, upperBytes);
    }
    if (rc == ROC_SMC_OK) rc = ops.write(ops.ctx, rocSMCKey("bfE0"), 4, lowerBytes);
    if (rc == ROC_SMC_OK) rc = ops.write(ops.ctx, rocSMCKey("bfF0"), 1, &on);
    if (rc == ROC_SMC_OK) {
        uint8_t checkMode = 0, checkUpper[4] = {0}, checkLower[4] = {0};
        if (ops.read(ops.ctx, rocSMCKey("bfF0"), 1, &checkMode) == ROC_SMC_OK &&
            ops.read(ops.ctx, rocSMCKey("bfD0"), 4, checkUpper) == ROC_SMC_OK &&
            ops.read(ops.ctx, rocSMCKey("bfE0"), 4, checkLower) == ROC_SMC_OK &&
            checkMode == 2 && rocReadLE32(checkUpper) == (uint32_t)target &&
            rocReadLE32(checkLower) == (uint32_t)lower) {
            return ROCSaved;
        }
    }

    // R8-P1-06: Before issuing mutating rollback writes, check if hardware is already untouched at the original snapshot.
    uint8_t curMode = 0xff, curUpper[4] = {0}, curLower[4] = {0};
    bool alreadyIntact = ops.read(ops.ctx, rocSMCKey("bfF0"), 1, &curMode) == ROC_SMC_OK && curMode == oldMode &&
        (oldMode != 2 || (ops.read(ops.ctx, rocSMCKey("bfD0"), 4, curUpper) == ROC_SMC_OK &&
                          ops.read(ops.ctx, rocSMCKey("bfE0"), 4, curLower) == ROC_SMC_OK &&
                          memcmp(curUpper, oldUpper, 4) == 0 && memcmp(curLower, oldLower, 4) == 0));
    if (alreadyIntact) {
        return rc == ROC_SMC_UNSUPPORTED ? ROCUnsupported : ROCPreconditionFailed;
    }

    // Track mutations across BOTH forward writes and rollback writes so a failed rollback that mutated hardware
    // ALWAYS reports ROCPartialWrite (never ROCFailed).
    int rbRC = ops.write(ops.ctx, rocSMCKey("bfF0"), 1, &off);
    if (rbRC != ROC_SMC_PREWRITE_ERROR && rbRC != ROC_SMC_UNSUPPORTED) mutated = true;
    bool rolledBack = (rbRC == ROC_SMC_OK);
    if (rolledBack && oldMode == 2) {
        int r1 = ops.write(ops.ctx, rocSMCKey("bfD0"), 4, oldUpper);
        if (r1 != ROC_SMC_PREWRITE_ERROR && r1 != ROC_SMC_UNSUPPORTED) mutated = true;
        int r2 = (r1 == ROC_SMC_OK) ? ops.write(ops.ctx, rocSMCKey("bfE0"), 4, oldLower) : ROC_SMC_PREWRITE_ERROR;
        if (r2 != ROC_SMC_PREWRITE_ERROR && r2 != ROC_SMC_UNSUPPORTED) mutated = true;
        int r3 = (r2 == ROC_SMC_OK) ? ops.write(ops.ctx, rocSMCKey("bfF0"), 1, &on) : ROC_SMC_PREWRITE_ERROR;
        if (r3 != ROC_SMC_PREWRITE_ERROR && r3 != ROC_SMC_UNSUPPORTED) mutated = true;
        rolledBack = (r1 == ROC_SMC_OK && r2 == ROC_SMC_OK && r3 == ROC_SMC_OK);
    }
    if (rolledBack) {
        uint8_t rbMode = 0xff, rbUpper[4] = {0}, rbLower[4] = {0};
        rolledBack = ops.read(ops.ctx, rocSMCKey("bfF0"), 1, &rbMode) == ROC_SMC_OK && rbMode == oldMode;
        if (rolledBack && oldMode == 2) {
            rolledBack = ops.read(ops.ctx, rocSMCKey("bfD0"), 4, rbUpper) == ROC_SMC_OK &&
                         ops.read(ops.ctx, rocSMCKey("bfE0"), 4, rbLower) == ROC_SMC_OK &&
                         memcmp(rbUpper, oldUpper, 4) == 0 && memcmp(rbLower, oldLower, 4) == 0;
        }
    }
    if (rolledBack) {
        return rc == ROC_SMC_UNSUPPORTED ? ROCUnsupported : ROCPreconditionFailed;
    }
    return mutated ? ROCPartialWrite : ROCFailed;
}

static inline ROCChargeResult rocSMCWriteInhibit(ROCSMCOps ops, ROCSMCBackend backend, int inhibit, int expected) {
    if (inhibit != 0 && inhibit != 1) return ROCUnsupported;

    if (backend == ROCSMCInhibitCHTE) {
        int current = 0;
        if (!rocSMCReadInhibit(ops, backend, &current)) return ROCPreconditionFailed;
        if (expected >= 0 && current != expected) return ROCChanged;
        uint8_t val[4] = {(uint8_t)(inhibit ? 1 : 0), 0, 0, 0};
        int rc = ops.write(ops.ctx, rocSMCKey("CHTE"), 4, val);
        if (rc == ROC_SMC_UNSUPPORTED) return ROCUnsupported;
        if (rc == ROC_SMC_PREWRITE_ERROR) return ROCPreconditionFailed;
        if (rc != ROC_SMC_OK) return ROCFailed;
        int after = -1;
        return (rocSMCReadInhibit(ops, backend, &after) && after == inhibit) ? ROCSaved : ROCFailed;
    }

    if (backend == ROCSMCInhibitCH0B) {
        // R8-P1-08 & N-P1-05: Read CH0B/CH0C ONCE, distinguishing absent register (ROC_SMC_UNSUPPORTED)
        // from read errors (ROC_SMC_ERROR), and use that exact snapshot for expected-value and rollback.
        uint8_t oldB = 0, oldC = 0;
        int rcB = ops.read(ops.ctx, rocSMCKey("CH0B"), 1, &oldB);
        int rcC = ops.read(ops.ctx, rocSMCKey("CH0C"), 1, &oldC);
        if ((rcB != ROC_SMC_OK && rcB != ROC_SMC_UNSUPPORTED) ||
            (rcC != ROC_SMC_OK && rcC != ROC_SMC_UNSUPPORTED)) {
            return ROCPreconditionFailed;
        }
        bool hasB = (rcB == ROC_SMC_OK);
        bool hasC = (rcC == ROC_SMC_OK);
        if (!hasB && !hasC) return ROCPreconditionFailed;
        int current = ((hasB && oldB != 0) || (hasC && oldC != 0)) ? 1 : 0;
        if (expected >= 0 && current != expected) return ROCChanged;

        uint8_t val = inhibit ? 0x02 : 0x00;
        int rc = ROC_SMC_OK;
        bool attemptedB = false, attemptedC = false;
        bool wroteB = false, wroteC = false;
        if (hasB) {
            rc = ops.write(ops.ctx, rocSMCKey("CH0B"), 1, &val);
            if (rc != ROC_SMC_PREWRITE_ERROR && rc != ROC_SMC_UNSUPPORTED) attemptedB = true;
            wroteB = (rc == ROC_SMC_OK);
        }
        if (rc == ROC_SMC_OK && hasC) {
            rc = ops.write(ops.ctx, rocSMCKey("CH0C"), 1, &val);
            if (rc != ROC_SMC_PREWRITE_ERROR && rc != ROC_SMC_UNSUPPORTED) attemptedC = true;
            wroteC = (rc == ROC_SMC_OK);
        }
        if (rc == ROC_SMC_OK) {
            int after = -1;
            if (rocSMCReadInhibit(ops, backend, &after) && after == inhibit) return ROCSaved;
        }
        if (!attemptedB && !attemptedC) {
            return rc == ROC_SMC_UNSUPPORTED ? ROCUnsupported : ROCPreconditionFailed;
        }
        bool mutated = wroteB || wroteC;
        bool rolledBack = true;
        // N-P1-05: Independently verify/roll back EVERY register where a write was attempted,
        // even when another register already wrote or rolled back.
        if (attemptedB) {
            uint8_t rb = 0xff;
            bool bIntact = !wroteB && ops.read(ops.ctx, rocSMCKey("CH0B"), 1, &rb) == ROC_SMC_OK && rb == oldB;
            if (!bIntact) {
                int r = ops.write(ops.ctx, rocSMCKey("CH0B"), 1, &oldB);
                if (r != ROC_SMC_PREWRITE_ERROR && r != ROC_SMC_UNSUPPORTED) mutated = true;
                if (r != ROC_SMC_OK || ops.read(ops.ctx, rocSMCKey("CH0B"), 1, &rb) != ROC_SMC_OK || rb != oldB) {
                    rolledBack = false;
                }
            }
        }
        if (attemptedC) {
            uint8_t rcByte = 0xff;
            bool cIntact = !wroteC && ops.read(ops.ctx, rocSMCKey("CH0C"), 1, &rcByte) == ROC_SMC_OK && rcByte == oldC;
            if (!cIntact) {
                int r = ops.write(ops.ctx, rocSMCKey("CH0C"), 1, &oldC);
                if (r != ROC_SMC_PREWRITE_ERROR && r != ROC_SMC_UNSUPPORTED) mutated = true;
                if (r != ROC_SMC_OK || ops.read(ops.ctx, rocSMCKey("CH0C"), 1, &rcByte) != ROC_SMC_OK || rcByte != oldC) {
                    rolledBack = false;
                }
            }
        }
        // Final invariant verification across all existing registers.
        if (rolledBack && hasB) {
            uint8_t rb = 0xff;
            if (ops.read(ops.ctx, rocSMCKey("CH0B"), 1, &rb) != ROC_SMC_OK || rb != oldB) rolledBack = false;
        }
        if (rolledBack && hasC) {
            uint8_t rcByte = 0xff;
            if (ops.read(ops.ctx, rocSMCKey("CH0C"), 1, &rcByte) != ROC_SMC_OK || rcByte != oldC) rolledBack = false;
        }
        if (rolledBack) {
            return rc == ROC_SMC_UNSUPPORTED ? ROCUnsupported : ROCPreconditionFailed;
        }
        return (mutated || attemptedB || attemptedC) ? ROCPartialWrite : ROCFailed;
    }

    return ROCUnsupported;
}

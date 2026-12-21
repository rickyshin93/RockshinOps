#pragma once
typedef enum {
    ROCInvalid = 0, ROCSaved, ROCChanged, ROCConflict, ROCUnsupported, ROCFailed, ROCOffline, ROCReady
} ROCChargeResult;

typedef enum {
    ROCOpPowerUI = 0, ROCOpSMCFirmware = 1, ROCOpSMCInhibit = 2, ROCOpProbe = 3
} ROCChargeOp;

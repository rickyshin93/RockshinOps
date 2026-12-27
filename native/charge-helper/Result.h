#pragma once
typedef enum {
    ROCInvalid = 0, ROCSaved, ROCChanged, ROCConflict, ROCUnsupported, ROCFailed, ROCOffline, ROCReady,
    ROCPreconditionFailed, ROCPartialWrite
} ROCChargeResult;

typedef enum {
    ROCOpPowerUI = 0, ROCOpSMCFirmware = 1, ROCOpSMCInhibit = 2, ROCOpProbe = 3, ROCOpBatteryMode = 4
} ROCChargeOp;

typedef enum {
    ROCModeReadFailed = -2, ROCModeUnsupported = -1,
    ROCModeAutomatic = 0, ROCModeLow = 1, ROCModeHigh = 2
} ROCBatteryMode;

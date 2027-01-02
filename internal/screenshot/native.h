#pragma once
#include <stdbool.h>
#include <stdint.h>
#include <stddef.h>

bool shotShiftPressed(void);
bool shotPermission(bool request, bool declined);
void shotNotice(const char *text);
void shotStart(uint64_t owner, uintptr_t launcher, const char *config);
void shotDismiss(uint64_t owner);
void shotClosePins(void);
void shotLocalizePins(const char *labels);
void *shotEncode(void *image, bool jpeg, size_t *size);

bool goShotReady(uint64_t owner);
void goShotDenied(uint64_t owner);
bool goShotCanStart(uint64_t owner);
void goShotEnd(uint64_t owner);
uint64_t goShotReserve(uint64_t owner, int64_t stride, int64_t height);
bool goShotCommitPin(uint64_t owner);
void goShotClose(uint64_t owner, bool release);
char *goShotSave(uint64_t owner, void *image);

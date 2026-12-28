#ifndef ARADGATE_MEMORY_PATCH_H
#define ARADGATE_MEMORY_PATCH_H

#include <stddef.h>
#include <stdint.h>

#include "config_ini.h"

#define ARADGATE_PATCH_MAX_BYTES 16

typedef struct {
    uint32_t address;
    size_t size;
    uint8_t expected[ARADGATE_PATCH_MAX_BYTES];
    uint8_t replacement[ARADGATE_PATCH_MAX_BYTES];
    uint8_t original[ARADGATE_PATCH_MAX_BYTES];
    int applied;
} AradGatePatch;

int aradgate_memory_readable(uint32_t address, size_t size);
int aradgate_memory_writable(uint32_t address, size_t size);
int aradgate_memory_executable(uint32_t address, size_t size);

int aradgate_read_u32(uint32_t address, uint32_t *out);

int aradgate_patch_apply(AradGatePatch *patch);
int aradgate_patch_restore(AradGatePatch *patch);

int aradgate_code_matches(uint32_t address, const char *signature);

typedef struct {
    int is_0725;
    uint32_t image_size;
    uint32_t image_timestamp;
    const char *mismatch;
} AradGateClientInfo;

void aradgate_client_identify(const AradGateConfig *config, AradGateClientInfo *info);

#endif

#include "memory_patch.h"

#include <string.h>
#include <windows.h>

#define PROTECT_WRITE \
    (PAGE_READWRITE | PAGE_WRITECOPY | PAGE_EXECUTE_READWRITE | PAGE_EXECUTE_WRITECOPY)
#define PROTECT_EXECUTE \
    (PAGE_EXECUTE | PAGE_EXECUTE_READ | PAGE_EXECUTE_READWRITE | PAGE_EXECUTE_WRITECOPY)
#define PROTECT_READ (PROTECT_WRITE | PAGE_READONLY | PAGE_EXECUTE_READ)

/* Not IsBadReadPtr: that trips guard pages and raises faults. */
static int range_has(uint32_t address, size_t size, DWORD protections) {
    uint64_t at = address;
    const uint64_t end = at + size;
    if (!address || !size || end > UINT32_MAX) return 0;
    while (at < end) {
        MEMORY_BASIC_INFORMATION info;
        if (!VirtualQuery((const void *)(uintptr_t)at, &info, sizeof info)) return 0;
        if (info.State != MEM_COMMIT || (info.Protect & PAGE_GUARD) ||
            !(info.Protect & protections)) {
            return 0;
        }
        at = (uint64_t)(uintptr_t)info.BaseAddress + info.RegionSize;
    }
    return 1;
}

int aradgate_memory_readable(uint32_t address, size_t size) {
    return range_has(address, size, PROTECT_READ);
}

int aradgate_memory_writable(uint32_t address, size_t size) {
    return range_has(address, size, PROTECT_WRITE);
}

int aradgate_memory_executable(uint32_t address, size_t size) {
    return range_has(address, size, PROTECT_EXECUTE);
}

int aradgate_read_u32(uint32_t address, uint32_t *out) {
    if (!aradgate_memory_readable(address, sizeof *out)) return 0;
    memcpy(out, (const void *)(uintptr_t)address, sizeof *out);
    return 1;
}

static int write_code(uint32_t address, const uint8_t *bytes, size_t size) {
    void *target = (void *)(uintptr_t)address;
    DWORD old, ignored;
    if (!VirtualProtect(target, size, PAGE_EXECUTE_READWRITE, &old)) return 0;
    memcpy(target, bytes, size);
    VirtualProtect(target, size, old, &ignored);
    FlushInstructionCache(GetCurrentProcess(), target, size);
    return 1;
}

int aradgate_patch_apply(AradGatePatch *patch) {
    const void *target = (const void *)(uintptr_t)patch->address;
    if (patch->applied) return 1;
    if (!patch->size || patch->size > ARADGATE_PATCH_MAX_BYTES ||
        !aradgate_memory_readable(patch->address, patch->size) ||
        memcmp(target, patch->expected, patch->size) != 0) {
        return 0;
    }
    memcpy(patch->original, target, patch->size);
    patch->applied = write_code(patch->address, patch->replacement, patch->size);
    return patch->applied;
}

int aradgate_patch_restore(AradGatePatch *patch) {
    if (!patch->applied) return 1;
    if (!aradgate_memory_readable(patch->address, patch->size) ||
        memcmp((const void *)(uintptr_t)patch->address, patch->replacement, patch->size) != 0 ||
        !write_code(patch->address, patch->original, patch->size)) {
        return 0;
    }
    patch->applied = 0;
    return 1;
}

int aradgate_code_matches(uint32_t address, const char *signature) {
    size_t size = aradgate_signature_size(signature);
    return aradgate_memory_readable(address, size) && aradgate_memory_executable(address, size) &&
           aradgate_signature_matches((const uint8_t *)(uintptr_t)address, size, signature);
}

void aradgate_client_identify(const AradGateConfig *config, AradGateClientInfo *info) {
    const uint8_t *image = (const uint8_t *)GetModuleHandleW(NULL);
    const IMAGE_DOS_HEADER *dos = (const IMAGE_DOS_HEADER *)image;
    const IMAGE_NT_HEADERS32 *nt = (const IMAGE_NT_HEADERS32 *)(image + dos->e_lfanew);

    memset(info, 0, sizeof *info);
    info->image_size = nt->OptionalHeader.SizeOfImage;
    info->image_timestamp = nt->FileHeader.TimeDateStamp;

    if ((uintptr_t)image != ARADGATE_IMAGE_BASE) {
        info->mismatch = "image base";
    } else if (!config->skip_signature_check) {
        /* Three unrelated functions that no known 0725 repack touches. */
        if (!aradgate_code_matches(config->offsets.packet_send, ARADGATE_SIG_PACKET_SEND)) {
            info->mismatch = "packet_send";
        } else if (!aradgate_code_matches(config->offsets.decode_int, ARADGATE_SIG_DECODE_INT)) {
            info->mismatch = "decode_int";
        } else if (!aradgate_code_matches(config->offsets.cursor_mode_set,
                                          ARADGATE_SIG_CURSOR_MODE_SET)) {
            info->mismatch = "cursor_mode_set";
        }
    }
    info->is_0725 = info->mismatch == NULL;
}

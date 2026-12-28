#include "iat_hook.h"

#ifdef _WIN32

#include <stdint.h>
#include <string.h>

static const void *image_at(const uint8_t *image, DWORD image_size, ULONG_PTR rva) {
    return rva && rva < image_size ? image + rva : NULL;
}

static int replace_import(ULONG_PTR *slot, AradGateHook *hook) {
    DWORD protection, ignored;
    if (*slot == hook->replacement) return 1;
    if (!VirtualProtect(slot, sizeof *slot, PAGE_READWRITE, &protection)) return 0;
    /* Windows compatibility shims may have redirected the EXE already: chain to them. */
    if (!hook->chained) {
        memcpy(hook->chain, slot, sizeof *slot);
        hook->chained = 1;
    }
    InterlockedExchangePointer((PVOID volatile *)slot, (PVOID)hook->replacement);
    VirtualProtect(slot, sizeof *slot, protection, &ignored);
    return 1;
}

int aradgate_hook_imports(HMODULE module, AradGateModuleFilter imports_from, AradGateHook *hooks,
                          size_t hook_count) {
    const uint8_t *image = (const uint8_t *)module;
    const IMAGE_DOS_HEADER *dos = (const IMAGE_DOS_HEADER *)image;
    const IMAGE_NT_HEADERS *nt;
    const IMAGE_IMPORT_DESCRIPTOR *import;
    DWORD size;
    int replaced = 0;

    if (!module || dos->e_magic != IMAGE_DOS_SIGNATURE) return 0;
    nt = (const IMAGE_NT_HEADERS *)(image + dos->e_lfanew);
    if (nt->Signature != IMAGE_NT_SIGNATURE) return 0;
    size = nt->OptionalHeader.SizeOfImage;
    import = image_at(image, size,
                      nt->OptionalHeader.DataDirectory[IMAGE_DIRECTORY_ENTRY_IMPORT].VirtualAddress);
    if (!import) return 0;

    for (; import->Name && import->FirstThunk; import++) {
        const char *name = image_at(image, size, import->Name);
        /* OriginalFirstThunk is missing in files made by some old linkers and packers. */
        const IMAGE_THUNK_DATA *lookup = image_at(image, size, import->OriginalFirstThunk);
        IMAGE_THUNK_DATA *thunk = (IMAGE_THUNK_DATA *)image_at(image, size, import->FirstThunk);
        size_t i;
        if (!name || !thunk || !imports_from(name)) continue;
        for (; thunk->u1.Function && (!lookup || lookup->u1.AddressOfData); thunk++) {
            const IMAGE_IMPORT_BY_NAME *entry = NULL;
            WORD ordinal = 0;
            if (lookup) {
                if (IMAGE_SNAP_BY_ORDINAL(lookup->u1.Ordinal)) {
                    ordinal = IMAGE_ORDINAL(lookup->u1.Ordinal);
                } else {
                    entry = image_at(image, size, lookup->u1.AddressOfData);
                }
                lookup++;
            }
            for (i = 0; i < hook_count; i++) {
                if ((entry && strcmp((const char *)entry->Name, hooks[i].name) == 0) ||
                    (ordinal && ordinal == hooks[i].ordinal) ||
                    thunk->u1.Function == hooks[i].original) {
                    replaced += replace_import((ULONG_PTR *)&thunk->u1.Function, &hooks[i]);
                    break;
                }
            }
        }
    }
    return replaced;
}

#endif

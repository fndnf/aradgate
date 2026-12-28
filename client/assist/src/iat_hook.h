#ifndef ARADGATE_IAT_HOOK_H
#define ARADGATE_IAT_HOOK_H

#ifdef _WIN32

#include <stddef.h>
#include <windows.h>

typedef struct {
    const char *name;
    ULONG_PTR original;
    ULONG_PTR replacement;
    PVOID chain; /* address of the function pointer that calls the original */
    WORD ordinal;
    int chained;
} AradGateHook;

typedef int (*AradGateModuleFilter)(const char *module);

/* Safe under the loader lock. Returns the number of import slots that are now hooked. */
int aradgate_hook_imports(HMODULE module, AradGateModuleFilter imports_from, AradGateHook *hooks,
                          size_t hook_count);

#endif

#endif

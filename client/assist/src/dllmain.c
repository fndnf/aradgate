#include <windows.h>

#include "features_0725.h"
#include "host_redirect.h"
#include "pvf_crypto.h"

extern const volatile char ARADGATE_PROXY_MARKER[];
const volatile char ARADGATE_PROXY_MARKER[] = "ARADGATE_IJL15_PROXY";

void aradgate_wine_compat_init(void);

static HMODULE g_module;
static PVOID volatile g_original;

#define IJL_FAILURE (-1)

typedef struct {
    int major;
    int minor;
    int build;
    const char *name;
    const char *version;
    const char *internal_version;
    const char *build_date;
    const char *calling_convention;
} IjlLibVersion;

/* LoadLibrary is forbidden under the loader lock, so never call this from DllMain. */
static HMODULE original(void) {
    static const WCHAR name[] = L"ijl15_orig.dll";
    HMODULE library = (HMODULE)g_original;
    WCHAR path[MAX_PATH];
    DWORD length;

    if (library) return library;
    length = GetModuleFileNameW(g_module, path, MAX_PATH);
    if (length && length < MAX_PATH) {
        while (length && path[length - 1] != L'\\') length--;
        if (length + sizeof name / sizeof name[0] <= MAX_PATH) {
            lstrcpyW(path + length, name);
            library = LoadLibraryW(path);
        }
    }
    if (!library) library = LoadLibraryA("ijl15_orig.dll");
    /* A copy of this DLL named ijl15_orig.dll would forward to itself forever. */
    if (library == g_module) return NULL;
    if (library && InterlockedCompareExchangePointer(&g_original, (PVOID)library, NULL)) {
        FreeLibrary(library);
        library = (HMODULE)g_original;
    }
    return library;
}

static FARPROC resolve(PVOID volatile *cache, const char *name) {
    FARPROC function = (FARPROC)*cache;
    if (!function) {
        HMODULE library = original();
        function = library ? GetProcAddress(library, name) : NULL;
        InterlockedExchangePointer(cache, (PVOID)function);
    }
    return function;
}

#define FORWARD(type, name) \
    static PVOID volatile cache; \
    type function = (type)(void (*)(void))resolve(&cache, name)

const IjlLibVersion *__stdcall ijlGetLibVersion(void) {
    static const IjlLibVersion missing = {1, 5, 0, "ijl15.dll", "1.5", "1.5", "", "DLL"};
    typedef const IjlLibVersion *(__stdcall * Function)(void);
    FORWARD(Function, "ijlGetLibVersion");
    return function ? function() : &missing;
}

int __stdcall ijlInit(void *properties) {
    typedef int(__stdcall * Function)(void *);
    FORWARD(Function, "ijlInit");
    return function ? function(properties) : IJL_FAILURE;
}

int __stdcall ijlFree(void *properties) {
    typedef int(__stdcall * Function)(void *);
    FORWARD(Function, "ijlFree");
    return function ? function(properties) : IJL_FAILURE;
}

int __stdcall ijlRead(void *properties, int type) {
    typedef int(__stdcall * Function)(void *, int);
    FORWARD(Function, "ijlRead");
    return function ? function(properties, type) : IJL_FAILURE;
}

int __stdcall ijlWrite(void *properties, int type) {
    typedef int(__stdcall * Function)(void *, int);
    FORWARD(Function, "ijlWrite");
    return function ? function(properties, type) : IJL_FAILURE;
}

const char *__stdcall ijlErrorStr(int code) {
    typedef const char *(__stdcall * Function)(int);
    FORWARD(Function, "ijlErrorStr");
    return function ? function(code) : "ijl15_orig.dll is missing";
}

static int assist_is_off(void) {
    char value[8];
    const DWORD length = GetEnvironmentVariableA("ARADGATE_ASSIST", value, sizeof value);
    return length && length < sizeof value && lstrcmpiA(value, "off") == 0;
}

BOOL WINAPI DllMain(HINSTANCE module, DWORD reason, LPVOID reserved) {
    (void)reserved;
    if (reason == DLL_PROCESS_ATTACH) {
        HMODULE pinned;
        HANDLE thread;
        int stays;
        g_module = module;
        (void)ARADGATE_PROXY_MARKER[0]; /* volatile read: else the linker may drop it */
        DisableThreadLibraryCalls(module);
        stays = GetModuleHandleExW(
            GET_MODULE_HANDLE_EX_FLAG_FROM_ADDRESS | GET_MODULE_HANDLE_EX_FLAG_PIN,
            (LPCWSTR)(void *)module, &pinned);
        /* DNF.exe may open Script.pvf as soon as DllMain has returned. */
        aradgate_pvf_crypto_init(stays);
        if (stays) {
            aradgate_host_redirect_init(module);
            aradgate_wine_compat_init();
            /* Safe under the loader lock: a new thread only starts after DllMain returns. */
            thread = CreateThread(NULL, 0, assist_is_off() ? aradgate_log_worker : aradgate_worker,
                                  module, 0, NULL);
            if (thread) CloseHandle(thread);
        }
    } else if (reason == DLL_PROCESS_DETACH) {
        /* Windows has already killed all other threads, perhaps holding locks: take none. */
        aradgate_features_detach();
        aradgate_pvf_crypto_detach();
    }
    return TRUE;
}

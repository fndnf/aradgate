#include "pvf_crypto.h"

#include <string.h>

static uint32_t load32(const uint8_t *p) {
    return (uint32_t)p[0] | (uint32_t)p[1] << 8 | (uint32_t)p[2] << 16 | (uint32_t)p[3] << 24;
}

static uint32_t rotate(uint32_t value, int bits) {
    return value << bits | value >> (32 - bits);
}

#define QUARTER(a, b, c, d)                                                              \
    do {                                                                                 \
        a += b, d = rotate(d ^ a, 16);                                                   \
        c += d, b = rotate(b ^ c, 12);                                                   \
        a += b, d = rotate(d ^ a, 8);                                                    \
        c += d, b = rotate(b ^ c, 7);                                                    \
    } while (0)

void aradgate_chacha20_block(const AradGatePvfKey *key, uint32_t counter, uint8_t out[64]) {
    uint32_t state[16] = {0x61707865, 0x3320646E, 0x79622D32, 0x6B206574};
    uint32_t x[16];
    int i;
    for (i = 0; i < 8; i++) state[4 + i] = load32(key->key + 4 * i);
    state[12] = counter;
    for (i = 0; i < 3; i++) state[13 + i] = load32(key->nonce + 4 * i);

    memcpy(x, state, sizeof x);
    for (i = 0; i < 10; i++) {
        QUARTER(x[0], x[4], x[8], x[12]);
        QUARTER(x[1], x[5], x[9], x[13]);
        QUARTER(x[2], x[6], x[10], x[14]);
        QUARTER(x[3], x[7], x[11], x[15]);
        QUARTER(x[0], x[5], x[10], x[15]);
        QUARTER(x[1], x[6], x[11], x[12]);
        QUARTER(x[2], x[7], x[8], x[13]);
        QUARTER(x[3], x[4], x[9], x[14]);
    }
    for (i = 0; i < 16; i++) {
        const uint32_t word = x[i] + state[i];
        out[4 * i] = (uint8_t)word;
        out[4 * i + 1] = (uint8_t)(word >> 8);
        out[4 * i + 2] = (uint8_t)(word >> 16);
        out[4 * i + 3] = (uint8_t)(word >> 24);
    }
}

void aradgate_chacha20_xor(const AradGatePvfKey *key, uint64_t offset, uint8_t *data,
                           size_t length) {
    uint8_t block[64];
    while (length) {
        const size_t skip = (size_t)(offset % 64);
        size_t i, n = 64 - skip;
        if (n > length) n = length;
        aradgate_chacha20_block(key, (uint32_t)(offset / 64), block);
        for (i = 0; i < n; i++) data[i] ^= block[skip + i];
        data += n;
        offset += n;
        length -= n;
    }
}

static int hex_digit(char c) {
    if (c >= '0' && c <= '9') return c - '0';
    if (c >= 'a' && c <= 'f') return c - 'a' + 10;
    if (c >= 'A' && c <= 'F') return c - 'A' + 10;
    return -1;
}

static int parse_hex(const char *text, uint8_t *out, size_t size) {
    size_t i;
    for (i = 0; i < size; i++) {
        const int high = hex_digit(text[2 * i]), low = hex_digit(text[2 * i + 1]);
        if (high < 0 || low < 0) return 0;
        out[i] = (uint8_t)(high << 4 | low);
    }
    return 1;
}

int aradgate_pvf_key_parse(const char *text, AradGatePvfKey *out) {
    if (text && strlen(text) == ARADGATE_PVF_KEY_TEXT_LENGTH && text[64] == ':' &&
        parse_hex(text, out->key, sizeof out->key) &&
        parse_hex(text + 65, out->nonce, sizeof out->nonce)) {
        return 1;
    }
    memset(out, 0, sizeof *out);
    return 0;
}

AradGatePvfKind aradgate_pvf_detect(const AradGatePvfKey *key, const uint8_t header[4]) {
    /* A plaintext PVF starts with the length of its GUID text: 36, little endian. */
    static const uint8_t magic[4] = {0x24, 0, 0, 0};
    uint8_t decrypted[4];
    if (memcmp(header, magic, sizeof magic) == 0) return ARADGATE_PVF_PLAIN;
    memcpy(decrypted, header, sizeof decrypted);
    aradgate_chacha20_xor(key, 0, decrypted, sizeof decrypted);
    return memcmp(decrypted, magic, sizeof magic) == 0 ? ARADGATE_PVF_ENCRYPTED
                                                       : ARADGATE_PVF_UNKNOWN;
}

/* In a DBCS path a '\\' byte may be half of a character; harmless, as only the separator
 * directly before the name decides. */
#define DEFINE_IS_SCRIPT_PVF(function, type)                                             \
    int function(const type *path) {                                                     \
        static const char name[] = "script.pvf";                                         \
        const type *base = path;                                                         \
        size_t i;                                                                        \
        if (!path) return 0;                                                             \
        for (; *path; path++) {                                                          \
            if (*path == '\\' || *path == '/' || *path == ':') base = path + 1;          \
        }                                                                                \
        for (i = 0; i < sizeof name; i++) {                                              \
            const type c = base[i];                                                      \
            if ((c >= 'A' && c <= 'Z' ? c - 'A' + 'a' : c) != name[i]) return 0;         \
        }                                                                                \
        return 1;                                                                        \
    }

DEFINE_IS_SCRIPT_PVF(aradgate_is_script_pvf_a, char)
DEFINE_IS_SCRIPT_PVF(aradgate_is_script_pvf_w, uint16_t)

#ifdef _WIN32

#include <windows.h>

#define MAX_TRACKED 16
/* FILE_FLAG_NO_BUFFERING handles only accept sector-aligned reads. */
#define PEEK_BYTES 4096

typedef HANDLE(WINAPI *CreateFileAFn)(LPCSTR, DWORD, DWORD, LPSECURITY_ATTRIBUTES, DWORD, DWORD,
                                      HANDLE);
typedef HANDLE(WINAPI *CreateFileWFn)(LPCWSTR, DWORD, DWORD, LPSECURITY_ATTRIBUTES, DWORD, DWORD,
                                      HANDLE);
typedef BOOL(WINAPI *ReadFileFn)(HANDLE, LPVOID, DWORD, LPDWORD, LPOVERLAPPED);
typedef BOOL(WINAPI *CloseHandleFn)(HANDLE);

static CreateFileAFn g_create_a;
static CreateFileWFn g_create_w;
static ReadFileFn g_read;
static CloseHandleFn g_close;

static AradGatePvfKey g_key;
static LONG volatile g_active;
static LONG volatile g_status;

static CRITICAL_SECTION g_lock;
static HANDLE g_tracked[MAX_TRACKED];
static LONG volatile g_tracked_count;

static void report(LONG status) {
    if (!(g_status & status)) InterlockedOr(&g_status, status);
}

unsigned aradgate_pvf_crypto_status(void) {
    return (unsigned)g_status;
}

static int is_tracked(HANDLE file) {
    int i, found = 0;
    if (!g_tracked_count) return 0;
    EnterCriticalSection(&g_lock);
    for (i = 0; i < MAX_TRACKED; i++) found |= g_tracked[i] == file;
    LeaveCriticalSection(&g_lock);
    return found;
}

static int track(HANDLE file) {
    int i;
    EnterCriticalSection(&g_lock);
    for (i = 0; i < MAX_TRACKED && g_tracked[i]; i++) {
    }
    if (i < MAX_TRACKED) {
        g_tracked[i] = file;
        InterlockedIncrement(&g_tracked_count);
    }
    LeaveCriticalSection(&g_lock);
    return i < MAX_TRACKED;
}

static void untrack(HANDLE file) {
    int i;
    if (!file || !g_tracked_count) return;
    EnterCriticalSection(&g_lock);
    for (i = 0; i < MAX_TRACKED; i++) {
        if (g_tracked[i] == file) {
            g_tracked[i] = NULL;
            InterlockedDecrement(&g_tracked_count);
        }
    }
    LeaveCriticalSection(&g_lock);
}

static int read_header(HANDLE file, uint8_t header[4]) {
    uint8_t raw[2 * PEEK_BYTES];
    uint8_t *aligned = raw + (PEEK_BYTES - (uintptr_t)raw % PEEK_BYTES) % PEEK_BYTES;
    LARGE_INTEGER start;
    OVERLAPPED at; /* mandatory for FILE_FLAG_OVERLAPPED handles */
    DWORD length = 0;
    BOOL ok;
    memset(&start, 0, sizeof start);
    memset(&at, 0, sizeof at);
    ok = g_read(file, aligned, PEEK_BYTES, &length, &at);
    if (!ok && GetLastError() == ERROR_IO_PENDING) {
        ok = GetOverlappedResult(file, &at, &length, TRUE);
    }
    SetFilePointerEx(file, start, NULL, FILE_BEGIN);
    if (!ok || length < 4) return 0;
    memcpy(header, aligned, 4);
    return 1;
}

static void file_opened(HANDLE file, int is_script_pvf) {
    const DWORD error = GetLastError(); /* callers may check for ERROR_ALREADY_EXISTS */
    uint8_t header[4];
    untrack(file); /* Windows reuses handle values, also of files closed elsewhere */
    if (is_script_pvf && g_active && read_header(file, header)) {
        switch (aradgate_pvf_detect(&g_key, header)) {
        case ARADGATE_PVF_PLAIN:
            report(ARADGATE_PVF_STATUS_OPEN_PLAIN);
            break;
        case ARADGATE_PVF_ENCRYPTED:
            report(track(file) ? ARADGATE_PVF_STATUS_OPEN_ENCRYPTED : ARADGATE_PVF_STATUS_FULL);
            break;
        case ARADGATE_PVF_UNKNOWN:
            report(ARADGATE_PVF_STATUS_OPEN_MISMATCH);
            break;
        }
    }
    SetLastError(error);
}

static HANDLE WINAPI hook_create_a(LPCSTR path, DWORD access, DWORD share,
                                   LPSECURITY_ATTRIBUTES security, DWORD disposition, DWORD flags,
                                   HANDLE template_file) {
    HANDLE file = g_create_a(path, access, share, security, disposition, flags, template_file);
    if (file != INVALID_HANDLE_VALUE) file_opened(file, aradgate_is_script_pvf_a(path));
    return file;
}

static HANDLE WINAPI hook_create_w(LPCWSTR path, DWORD access, DWORD share,
                                   LPSECURITY_ATTRIBUTES security, DWORD disposition, DWORD flags,
                                   HANDLE template_file) {
    HANDLE file = g_create_w(path, access, share, security, disposition, flags, template_file);
    if (file != INVALID_HANDLE_VALUE) file_opened(file, aradgate_is_script_pvf_w(path));
    return file;
}

static BOOL WINAPI hook_read(HANDLE file, LPVOID buffer, DWORD size, LPDWORD read,
                             LPOVERLAPPED overlapped) {
    LARGE_INTEGER zero, position;
    uint64_t offset;
    DWORD length = 0, error;
    BOOL ok;

    if (!is_tracked(file)) return g_read(file, buffer, size, read, overlapped);

    if (overlapped) {
        offset = (uint64_t)overlapped->OffsetHigh << 32 | overlapped->Offset;
    } else {
        memset(&zero, 0, sizeof zero);
        if (!SetFilePointerEx(file, zero, &position, FILE_CURRENT)) return FALSE;
        offset = (uint64_t)position.QuadPart;
    }

    ok = g_read(file, buffer, size, &length, overlapped);
    if (!ok && overlapped && GetLastError() == ERROR_IO_PENDING) {
        /* The caller must not see undecrypted data, so wait. Completing at once is a normal
         * outcome of asynchronous I/O. */
        ok = GetOverlappedResult(file, overlapped, &length, TRUE);
        error = GetLastError();
        if (overlapped->hEvent) SetEvent(overlapped->hEvent); /* our wait resets auto-reset events */
        SetLastError(error);
    }
    if (ok && length && g_active) aradgate_chacha20_xor(&g_key, offset, buffer, length);
    if (read) *read = length;
    return ok;
}

static BOOL WINAPI hook_close(HANDLE handle) {
    untrack(handle);
    return g_close(handle);
}

typedef struct {
    const char *name;
    ULONG_PTR original;
    ULONG_PTR replacement;
    PVOID chain;
    int chained;
} Hook;

static const void *image_at(const uint8_t *image, DWORD image_size, ULONG_PTR rva) {
    return rva && rva < image_size ? image + rva : NULL;
}

/* The CRTs import the kernel32 file functions through API set DLLs. */
static int exports_file_functions(const char *module) {
    static const char *const prefixes[] = {
        "kernel32.dll", "kernelbase.dll", "api-ms-win-core-file-", "api-ms-win-core-handle-",
    };
    size_t i;
    for (i = 0; i < sizeof prefixes / sizeof prefixes[0]; i++) {
        if (_strnicmp(module, prefixes[i], strlen(prefixes[i])) == 0) return 1;
    }
    return 0;
}

static int replace_import(ULONG_PTR *slot, Hook *hook) {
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

static int hook_module(HMODULE module, Hook *hooks, size_t hook_count) {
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
        if (!name || !thunk || !exports_file_functions(name)) continue;
        for (; thunk->u1.Function && (!lookup || lookup->u1.AddressOfData); thunk++) {
            const IMAGE_IMPORT_BY_NAME *entry = NULL;
            if (lookup) {
                if (!IMAGE_SNAP_BY_ORDINAL(lookup->u1.Ordinal)) {
                    entry = image_at(image, size, lookup->u1.AddressOfData);
                }
                lookup++;
            }
            for (i = 0; i < hook_count; i++) {
                if (entry ? strcmp((const char *)entry->Name, hooks[i].name) == 0
                          : thunk->u1.Function == hooks[i].original) {
                    replaced += replace_import((ULONG_PTR *)&thunk->u1.Function, &hooks[i]);
                    break;
                }
            }
        }
    }
    return replaced;
}

static void install_hooks(void) {
    /* Static imports of the EXE are all mapped before the first DllMain runs, so only CRTs
     * that are already loaded matter. */
    static const char *const runtimes[] = {
        "msvcrt.dll",   "msvcr70.dll",  "msvcr71.dll",  "msvcr80.dll",  "msvcr90.dll",
        "msvcr100.dll", "msvcr110.dll", "msvcr120.dll", "ucrtbase.dll",
    };
    Hook hooks[] = {
        {"CreateFileA", (ULONG_PTR)CreateFileA, (ULONG_PTR)hook_create_a, &g_create_a, 0},
        {"CreateFileW", (ULONG_PTR)CreateFileW, (ULONG_PTR)hook_create_w, &g_create_w, 0},
        {"ReadFile", (ULONG_PTR)ReadFile, (ULONG_PTR)hook_read, &g_read, 0},
        {"CloseHandle", (ULONG_PTR)CloseHandle, (ULONG_PTR)hook_close, &g_close, 0},
    };
    const size_t count = sizeof hooks / sizeof hooks[0];
    size_t i;
    int replaced;

    g_create_a = CreateFileA;
    g_create_w = CreateFileW;
    g_read = ReadFile;
    g_close = CloseHandle;
    replaced = hook_module(GetModuleHandleW(NULL), hooks, count);
    for (i = 0; i < sizeof runtimes / sizeof runtimes[0]; i++) {
        replaced += hook_module(GetModuleHandleA(runtimes[i]), hooks, count);
    }
    report(replaced ? ARADGATE_PVF_STATUS_HOOKED : ARADGATE_PVF_STATUS_NOT_HOOKED);
}

void aradgate_pvf_crypto_init(int may_hook) {
    char text[ARADGATE_PVF_KEY_TEXT_LENGTH + 2];
    const DWORD length = GetEnvironmentVariableA(ARADGATE_PVF_KEY_ENV, text, sizeof text);
    int valid;
    if (!length) {
        SetEnvironmentVariableA(ARADGATE_PVF_KEY_ENV, NULL);
        return;
    }
    valid = length < sizeof text && aradgate_pvf_key_parse(text, &g_key);
    if (valid) {
        /* Windows overwrites a value of the same length in place, which wipes the key. */
        memset(text, '0', length);
        SetEnvironmentVariableA(ARADGATE_PVF_KEY_ENV, text);
    }
    SetEnvironmentVariableA(ARADGATE_PVF_KEY_ENV, NULL);
    SecureZeroMemory(text, sizeof text);

    report(valid ? ARADGATE_PVF_STATUS_KEY : ARADGATE_PVF_STATUS_BAD_KEY);
    if (!valid) return;
    if (!may_hook) {
        SecureZeroMemory(&g_key, sizeof g_key);
        report(ARADGATE_PVF_STATUS_NOT_HOOKED);
        return;
    }
    InitializeCriticalSection(&g_lock);
    InterlockedExchange(&g_active, 1);
    install_hooks();
}

void aradgate_pvf_crypto_detach(void) {
    InterlockedExchange(&g_active, 0);
    SecureZeroMemory(&g_key, sizeof g_key);
}

#endif

#include "host_redirect.h"

#include <stddef.h>
#include <string.h>

static int is_digit(char c) {
    return c >= '0' && c <= '9';
}

static int is_alphanumeric(char c) {
    return is_digit(c) || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z');
}

static int is_ipv4(const char *text) {
    int part;
    for (part = 0; part < 4; part++) {
        const char *begin = text;
        int value = 0;
        while (is_digit(*text) && text - begin < 3) value = value * 10 + (*text++ - '0');
        /* inet_addr() reads a leading zero as octal. */
        if (text == begin || value > 255 || (*begin == '0' && text - begin > 1)) return 0;
        if (*text != (part < 3 ? '.' : '\0')) return 0;
        text++;
    }
    return 1;
}

int aradgate_host_valid(const char *host) {
    const char *label = host, *p;
    int numeric = 1;
    if (!host || aradgate_host_should_redirect(host)) return 0;
    for (p = host;; p++) {
        if (p - host > 253) return 0;
        if (is_alphanumeric(*p) || *p == '-') {
            numeric &= is_digit(*p);
            continue;
        }
        if (*p != '.' && *p != '\0') return 0;
        if (p == label || p - label > 63 || *label == '-' || p[-1] == '-') return 0;
        if (*p == '\0') return !numeric || is_ipv4(host);
        label = p + 1;
        numeric = 1;
    }
}

int aradgate_host_should_redirect(const char *name) {
    static const char original[] = ARADGATE_ORIGINAL_HOST;
    size_t i;
    if (!name) return 0;
    for (i = 0; i < sizeof original - 1; i++) {
        const char c = name[i];
        if ((c >= 'A' && c <= 'Z' ? c - 'A' + 'a' : c) != original[i]) return 0;
    }
    return name[i] == '\0' || (name[i] == '.' && name[i + 1] == '\0');
}

const char *aradgate_host_rewrite(const char *name, const char *target) {
    return aradgate_host_should_redirect(name) && aradgate_host_valid(target) ? target : name;
}

#ifdef _WIN32

#include "config_ini.h"
#include "features_0725.h"
#include "iat_hook.h"

/* Opaque types instead of winsock2.h: this DLL must not import ws2_32.dll itself. */
typedef void *(__stdcall *fn_gethostbyname)(const char *);
typedef int(__stdcall *fn_getaddrinfo)(const char *, const char *, const void *, void **);

#define GETHOSTBYNAME_ORDINAL 52 /* in both ws2_32.dll and wsock32.dll */

static char g_target_host[ARADGATE_GAME_HOST_SIZE];
static int g_hooked;
static LONG volatile g_used;
static ULONG_PTR find_export(const char *name);
static fn_gethostbyname g_gethostbyname;
static fn_getaddrinfo g_getaddrinfo;

/* DNF.exe looks the server up while no WSAStartup() is in effect. On Windows some system
 * component keeps Winsock running; under Wine nothing does and the lookup fails. */
static void keep_winsock_running(void) {
    typedef int(__stdcall * fn_startup)(WORD, void *);
    static LONG volatile started;
    static ULONG_PTR data[128]; /* WSADATA */
    fn_startup startup;
    if (InterlockedExchange(&started, 1)) return;
    startup = (fn_startup)find_export("WSAStartup");
    if (startup) startup(0x0202, data);
}

static const char *redirect(const char *name) {
    const char *result = aradgate_host_rewrite(name, g_target_host);
    if (result != name) InterlockedExchange(&g_used, 1);
    return result;
}

static void *__stdcall hook_gethostbyname(const char *name) {
    keep_winsock_running();
    return g_gethostbyname(redirect(name));
}

static int __stdcall hook_getaddrinfo(const char *node, const char *service, const void *hints,
                                      void **res) {
    keep_winsock_running();
    return g_getaddrinfo(redirect(node), service, hints, res);
}

static int is_winsock(const char *module) {
    return lstrcmpiA(module, "ws2_32.dll") == 0 || lstrcmpiA(module, "wsock32.dll") == 0;
}

static ULONG_PTR find_export(const char *name) {
    static const char *const modules[] = {"ws2_32.dll", "wsock32.dll"};
    size_t i;
    for (i = 0; i < sizeof modules / sizeof modules[0]; i++) {
        const HMODULE module = GetModuleHandleA(modules[i]);
        const FARPROC function = module ? GetProcAddress(module, name) : NULL;
        if (function) return (ULONG_PTR)function;
    }
    return 0;
}

static void read_target(HMODULE self) {
    static AradGateConfig config;
    const DWORD length =
        GetEnvironmentVariableA(ARADGATE_GAME_HOST_ENV, g_target_host, sizeof g_target_host);
    if (length >= sizeof g_target_host) {
        g_target_host[0] = '\0';
    } else if (!length && aradgate_config_load(self, &config)) {
        memcpy(g_target_host, config.game_host, sizeof g_target_host);
    }
    if (!aradgate_host_valid(g_target_host)) g_target_host[0] = '\0';
}

void aradgate_host_redirect_init(HMODULE self) {
    AradGateHook hooks[] = {
        {"gethostbyname", find_export("gethostbyname"), (ULONG_PTR)hook_gethostbyname,
         &g_gethostbyname, GETHOSTBYNAME_ORDINAL, 0},
        {"getaddrinfo", find_export("getaddrinfo"), (ULONG_PTR)hook_getaddrinfo, &g_getaddrinfo, 0,
         0},
    };
    read_target(self);
    if (!g_target_host[0]) return;
    g_hooked = aradgate_hook_imports(GetModuleHandleW(NULL), is_winsock, hooks,
                                     sizeof hooks / sizeof hooks[0]);
}

const char *aradgate_host_redirect_target(void) {
    return g_target_host[0] ? g_target_host : NULL;
}

int aradgate_host_redirect_hooked(void) {
    return g_hooked;
}

int aradgate_host_redirect_used(void) {
    return g_used != 0;
}

#endif

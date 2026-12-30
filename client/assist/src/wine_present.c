#ifdef _WIN32
#include <string.h>

#define COBJMACROS
#include <windows.h>
#include <d3d9.h>

/* The game draws two windows with one device: the main window and, through
 * hDestWindowOverride, the chat panel beside it. For a NULL destination rectangle Wine uses
 * the client area of the window presented before, so each window gets the size of the other
 * one. Always pass the rectangle of the window that is really the target. */
typedef HRESULT(WINAPI *Present)(IDirect3DDevice9 *, const RECT *, const RECT *, HWND,
                                 const RGNDATA *);
typedef HRESULT(WINAPI *CreateDevice)(IDirect3D9 *, UINT, D3DDEVTYPE, HWND, DWORD,
                                      D3DPRESENT_PARAMETERS *, IDirect3DDevice9 **);
typedef IDirect3D9 *(WINAPI *Create9)(UINT);

static Present g_present;
static CreateDevice g_create_device;
static Create9 g_create9;

static HWND device_window(IDirect3DDevice9 *device) {
    D3DPRESENT_PARAMETERS parameters;
    IDirect3DSwapChain9 *chain;
    HRESULT result;
    if (FAILED(IDirect3DDevice9_GetSwapChain(device, 0, &chain))) return NULL;
    result = IDirect3DSwapChain9_GetPresentParameters(chain, &parameters);
    IDirect3DSwapChain9_Release(chain);
    return SUCCEEDED(result) ? parameters.hDeviceWindow : NULL;
}

static HRESULT WINAPI hook_present(IDirect3DDevice9 *device, const RECT *source,
                                   const RECT *target, HWND window, const RGNDATA *dirty) {
    RECT client;
    if (!target) {
        const HWND shown = window ? window : device_window(device);
        if (shown && GetClientRect(shown, &client) && !IsRectEmpty(&client)) target = &client;
    }
    return g_present(device, source, target, window, dirty);
}

static void replace_method(void *slot, const void *replacement, void *original) {
    DWORD protection, ignored;
    if (memcmp(slot, &replacement, sizeof replacement) == 0) return;
    if (!VirtualProtect(slot, sizeof replacement, PAGE_READWRITE, &protection)) return;
    memcpy(original, slot, sizeof replacement);
    memcpy(slot, &replacement, sizeof replacement);
    VirtualProtect(slot, sizeof replacement, protection, &ignored);
}

static HRESULT WINAPI hook_create_device(IDirect3D9 *d3d, UINT adapter, D3DDEVTYPE type,
                                         HWND focus, DWORD flags,
                                         D3DPRESENT_PARAMETERS *parameters,
                                         IDirect3DDevice9 **device) {
    const HRESULT result = g_create_device(d3d, adapter, type, focus, flags, parameters, device);
    if (SUCCEEDED(result) && device && *device) {
        replace_method((void *)&(*device)->lpVtbl->Present, (const void *)hook_present,
                       &g_present);
    }
    return result;
}

static IDirect3D9 *WINAPI hook_create9(UINT version) {
    IDirect3D9 *d3d = g_create9(version);
    if (d3d) {
        replace_method((void *)&d3d->lpVtbl->CreateDevice, (const void *)hook_create_device,
                       &g_create_device);
    }
    return d3d;
}

/* The protected game calls d3d9.dll without its import table, so hook the function itself.
 * Wine's Direct3DCreate9 starts with the five bytes reserved for hot patching. */
static int hook_entry(FARPROC function, const void *replacement, void *original) {
    static const BYTE prologue[] = {0x8b, 0xff, 0x55, 0x8b, 0xec};
    BYTE jump[sizeof prologue] = {0xe9};
    BYTE *entry, *trampoline;
    DWORD protection, ignored;
    LONG offset;

    memcpy(&entry, &function, sizeof entry);
    if (memcmp(entry, prologue, sizeof prologue) != 0) return 0;
    trampoline = VirtualAlloc(NULL, 2 * sizeof prologue, MEM_COMMIT | MEM_RESERVE,
                              PAGE_EXECUTE_READWRITE);
    if (!trampoline) return 0;
    memcpy(trampoline, prologue, sizeof prologue);
    /* entry + 5, relative to the end of the jump at trampoline + 10 */
    offset = (LONG)(entry - (trampoline + sizeof prologue));
    trampoline[sizeof prologue] = 0xe9;
    memcpy(trampoline + sizeof prologue + 1, &offset, sizeof offset);
    memcpy(original, &trampoline, sizeof trampoline);

    offset = (LONG)((const BYTE *)replacement - (entry + sizeof jump));
    memcpy(jump + 1, &offset, sizeof offset);
    if (!VirtualProtect(entry, sizeof jump, PAGE_EXECUTE_READWRITE, &protection)) return 0;
    memcpy(entry, jump, sizeof jump);
    VirtualProtect(entry, sizeof jump, protection, &ignored);
    FlushInstructionCache(GetCurrentProcess(), entry, sizeof jump);
    return 1;
}

/* Safe under the loader lock: the game imports d3d9.dll, so it is mapped already. */
int aradgate_wine_present_init(void) {
    const HMODULE d3d9 = GetModuleHandleA("d3d9.dll");
    const FARPROC create = d3d9 ? GetProcAddress(d3d9, "Direct3DCreate9") : NULL;
    return create ? hook_entry(create, (const void *)hook_create9, &g_create9) : 0;
}
#endif

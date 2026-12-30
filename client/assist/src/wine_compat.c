#ifdef _WIN32
#include <windows.h>

int aradgate_wine_present_init(void);

/* At startup DNF.exe asks the taskbar to minimize all windows. Wine's taskbar opens its
 * start menu instead and answers only once that menu is closed, so the game hangs.
 * The protected code does not call SendMessage through the import table, so it cannot be
 * hooked there: close the menu instead. */
#define STARTUP_MS 60000
#define POLL_MS 50

static DWORD WINAPI close_start_menu(LPVOID unused) {
    const DWORD begin = GetTickCount();
    (void)unused;
    while (GetTickCount() - begin < STARTUP_MS) {
        const HWND tray = FindWindowW(L"Shell_TrayWnd", NULL);
        const HWND menu = tray ? FindWindowW(L"#32768", NULL) : NULL;
        if (menu && IsWindowVisible(menu) &&
            GetWindowThreadProcessId(menu, NULL) == GetWindowThreadProcessId(tray, NULL)) {
            PostMessageW(menu, WM_KEYDOWN, VK_ESCAPE, 0);
        }
        Sleep(POLL_MS);
    }
    return 0;
}

/* Safe under the loader lock: the thread only starts after DllMain returns. */
void aradgate_wine_compat_init(void) {
    const HMODULE ntdll = GetModuleHandleA("ntdll.dll");
    HANDLE thread;
    if (!ntdll || !GetProcAddress(ntdll, "wine_get_version")) return;
    aradgate_wine_present_init();
    thread = CreateThread(NULL, 0, close_start_menu, NULL, 0, NULL);
    if (thread) CloseHandle(thread);
}
#endif

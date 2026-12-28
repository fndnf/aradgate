#include "features_0725.h"

#include <stdarg.h>
#include <stdio.h>
#include <string.h>

#include "config_ini.h"
#include "extension.h"
#include "host_redirect.h"
#include "memory_patch.h"
#include "pvf_crypto.h"

#define POLL_MS 15
#define TICK_MS 600
#define ATTACH_RETRY_MS 1000
#define ITEM_ACTION_COOLDOWN_MS 2000
#define PICK_UP_PER_TICK 8
#define MAX_MAP_OBJECTS 4096
#define MAX_LOG_BYTES (1024 * 1024)
#define STYLE_POINTS_SSS 1e22f

#define COUNT_OF(a) (sizeof(a) / sizeof((a)[0]))

static WCHAR g_directory[MAX_PATH];
static WCHAR g_log_path[MAX_PATH];
static CRITICAL_SECTION g_log_lock;

static int find_directory(HMODULE module) {
    const DWORD length = GetModuleFileNameW(module, g_directory, MAX_PATH);
    WCHAR *end;
    if (!length || length >= MAX_PATH) return 0;
    for (end = g_directory + length; end > g_directory && end[-1] != L'\\'; end--) {
    }
    *end = L'\0';
    return 1;
}

static int file_path(WCHAR *out, const char *relative) {
    WCHAR *end = out + lstrlenW(g_directory);
    if ((size_t)(end - out) + strlen(relative) >= MAX_PATH) return 0;
    lstrcpyW(out, g_directory);
    do *end++ = (WCHAR)*relative;
    while (*relative++);
    return 1;
}

static int probe(const char *relative, int directory, void *context) {
    WCHAR path[MAX_PATH];
    DWORD attributes;
    (void)context;
    if (!file_path(path, relative)) return 0;
    attributes = GetFileAttributesW(path);
    return attributes != INVALID_FILE_ATTRIBUTES &&
           !(attributes & FILE_ATTRIBUTE_DIRECTORY) == !directory;
}

static int config_path(WCHAR *out) {
    return file_path(out, aradgate_config_location(probe, NULL));
}

#if defined(__GNUC__)
__attribute__((format(printf, 2, 3)))
#endif
static void
log_line(const char *level, const char *format, ...) {
    char line[512];
    SYSTEMTIME t;
    HANDLE file;
    DWORD written;
    va_list args;
    int n, m;

    GetLocalTime(&t);
    n = snprintf(line, sizeof line, "%04u-%02u-%02u %02u:%02u:%02u.%03u [%s] ", t.wYear, t.wMonth,
                 t.wDay, t.wHour, t.wMinute, t.wSecond, t.wMilliseconds, level);
    va_start(args, format);
    m = vsnprintf(line + n, sizeof line - (size_t)n - 2, format, args);
    va_end(args);
    if (m > 0) n += m;
    if (n > (int)sizeof line - 3) n = (int)sizeof line - 3;
    line[n++] = '\r';
    line[n++] = '\n';

    EnterCriticalSection(&g_log_lock);
    file = CreateFileW(g_log_path, FILE_APPEND_DATA, FILE_SHARE_READ | FILE_SHARE_WRITE | FILE_SHARE_DELETE,
                       NULL, OPEN_ALWAYS, FILE_ATTRIBUTE_NORMAL, NULL);
    if (file != INVALID_HANDLE_VALUE) {
        if (GetFileSize(file, NULL) < MAX_LOG_BYTES) WriteFile(file, line, (DWORD)n, &written, NULL);
        CloseHandle(file);
    }
    LeaveCriticalSection(&g_log_lock);
}

static int load_config(AradGateConfig *config) {
    static char text[ARADGATE_CONFIG_MAX_BYTES];
    WCHAR path[MAX_PATH];
    DWORD length = 0;
    HANDLE file;
    BOOL ok;

    if (!config_path(path)) return -1;
    file = CreateFileW(path, GENERIC_READ, FILE_SHARE_READ | FILE_SHARE_WRITE | FILE_SHARE_DELETE,
                       NULL, OPEN_EXISTING, FILE_ATTRIBUTE_NORMAL, NULL);
    if (file == INVALID_HANDLE_VALUE) return GetLastError() == ERROR_FILE_NOT_FOUND ? 0 : -1;
    ok = ReadFile(file, text, sizeof text, &length, NULL);
    CloseHandle(file);
    if (!ok) return -1;
    aradgate_config_parse(config, text, length);
    return 1;
}

int aradgate_config_load(HMODULE module, AradGateConfig *config) {
    return find_directory(module) && load_config(config) > 0;
}

static void write_default_config(const AradGateConfig *config) {
    static char text[8192];
    WCHAR path[MAX_PATH];
    DWORD written;
    HANDLE file;
    size_t length = aradgate_config_write(config, text, sizeof text);
    if (length >= sizeof text || !config_path(path)) return;
    file = CreateFileW(path, GENERIC_WRITE, 0, NULL, CREATE_NEW, FILE_ATTRIBUTE_NORMAL, NULL);
    if (file == INVALID_HANDLE_VALUE) return;
    WriteFile(file, text, (DWORD)length, &written, NULL);
    CloseHandle(file);
}

static int config_stamp(FILETIME *time) {
    WCHAR path[MAX_PATH];
    WIN32_FILE_ATTRIBUTE_DATA data;
    memset(time, 0, sizeof *time);
    if (!config_path(path) || !GetFileAttributesExW(path, GetFileExInfoStandard, &data)) {
        return 0;
    }
    *time = data.ftLastWriteTime;
    return 1;
}

static CRITICAL_SECTION g_config_lock;
static AradGateConfig g_new_config;

enum { MESSAGE_ACTION, MESSAGE_CONFIG, MESSAGE_TICK };
static UINT g_message;
static LONG g_tick_pending;

static HWND g_window;
static LONG g_attached;
static WNDPROC g_original_proc;

static AradGateConfig g_config;
static AradGateExtensionContext g_context;
static int g_ready[ARADGATE_ACTION_COUNT];
static int g_sss_ready, g_epic_ready;
static int g_pickup_on;
static AradGatePatch g_epic_patch;
static struct {
    uint32_t address;
    float original;
} g_style;

#define GAME_THISCALL __attribute__((thiscall))
#define GAME_CDECL __attribute__((cdecl))
#define GAME_FUNCTION(type, name) ((type)(uintptr_t)g_config.offsets.name)

typedef int(GAME_THISCALL *PacketBegin)(void *sender, uint32_t command);
typedef int(GAME_THISCALL *PacketWrite)(void *sender, uint32_t value);
typedef int(GAME_THISCALL *PacketSend)(void *sender);
typedef void(GAME_THISCALL *DecodeInt)(const void *key, const void *stored, uint32_t *out);
typedef uint32_t(GAME_THISCALL *OpenWindow)(void *ui, uint32_t window, void *argument, uint32_t flag);
typedef uint32_t(GAME_CDECL *CursorModeGet)(void);
typedef void(GAME_CDECL *CursorModeSet)(uint32_t mode);
typedef void(GAME_THISCALL *RoomMove)(void *room, uint32_t direction, uint32_t a, uint32_t b, uint32_t c,
                                 uint32_t d, uint32_t e, int32_t f, int32_t g);

static void *pointer(uint32_t address) {
    return (void *)(uintptr_t)address;
}

static int follow(uint32_t address, uint32_t *out) {
    return aradgate_read_u32(address, out) && *out;
}

static int decode_int(uint32_t address, uint32_t *out) {
    if (!aradgate_memory_readable(address, ARADGATE_OBFUSCATED_VALUE + 4)) return 0;
    GAME_FUNCTION(DecodeInt, decode_int)
    (pointer(address), pointer(address + ARADGATE_OBFUSCATED_VALUE), out);
    return 1;
}

static int in_session(void) {
    uint32_t player;
    return follow(g_config.offsets.player, &player);
}

static int in_dungeon(void) {
    uint32_t dungeon;
    return in_session() && follow(g_config.offsets.dungeon_id, &dungeon);
}

typedef struct {
    uint32_t value;
    uint8_t size;
} Field;

static int send_packet(uint32_t command, const Field *fields, size_t count) {
    uint32_t sender;
    size_t i;
    if (!follow(g_config.offsets.packet_sender, &sender) ||
        !aradgate_memory_readable(sender + ARADGATE_SENDER_CONNECTED, 1) ||
        !*(const uint8_t *)pointer(sender + ARADGATE_SENDER_CONNECTED)) {
        return 0;
    }
    GAME_FUNCTION(PacketBegin, packet_begin)(pointer(sender), command);
    for (i = 0; i < count; i++) {
        PacketWrite write = fields[i].size == 1   ? GAME_FUNCTION(PacketWrite, packet_write_u8)
                            : fields[i].size == 2 ? GAME_FUNCTION(PacketWrite, packet_write_u16)
                                                  : GAME_FUNCTION(PacketWrite, packet_write_u32);
        write(pointer(sender), fields[i].value);
    }
    GAME_FUNCTION(PacketSend, packet_send)(pointer(sender));
    return 1;
}

static int open_warehouse(void) {
    uint32_t ui;
    if (!in_session() || !follow(g_config.offsets.ui_manager, &ui)) return 0;
    GAME_FUNCTION(OpenWindow, open_window)(pointer(ui), ARADGATE_WINDOW_WAREHOUSE, NULL, 0);
    return 1;
}

static int repair_all(void) {
    int active;
    if (!in_session()) return 0;
    active = GAME_FUNCTION(CursorModeGet, cursor_mode_get)() == ARADGATE_CURSOR_REPAIR;
    GAME_FUNCTION(CursorModeSet, cursor_mode_set)
    (active ? ARADGATE_CURSOR_NORMAL : ARADGATE_CURSOR_REPAIR);
    return 1;
}

static int repair_equipped(void) {
    static const Field fields[] = {{0, 1}, {0xFFFF, 2}, {0xFFFF, 2}};
    return in_session() && send_packet(ARADGATE_CMD_REPAIR, fields, COUNT_OF(fields));
}

static int is_expendable(uint32_t item, uint32_t max_rarity, int for_disassembly) {
    uint32_t rarity, lock, seal;
    if (!item || !aradgate_read_u32(item + ARADGATE_ITEM_RARITY, &rarity) || rarity > max_rarity ||
        !decode_int(item + ARADGATE_ITEM_LOCK, &lock) || lock != 0) {
        return 0;
    }
    return !for_disassembly || (aradgate_read_u32(item + ARADGATE_ITEM_SEAL, &seal) &&
                                seal != ARADGATE_ITEM_SEALED);
}

static int consume_equipment(int disassemble) {
    const uint32_t max_rarity = disassemble ? g_config.rules.disassemble_max_rarity
                                            : g_config.rules.sell_max_rarity;
    static DWORD last_run;
    static int ran;
    uint32_t inventory, begin, end, slot, item;
    unsigned sent = 0;

    /* The client lists consumed items until the server has answered. */
    if (ran && GetTickCount() - last_run < ITEM_ACTION_COOLDOWN_MS) return 0;
    if (!in_session() || !follow(g_config.offsets.inventory, &inventory) ||
        !follow(inventory + ARADGATE_INVENTORY_BEGIN, &begin) ||
        !follow(inventory + ARADGATE_INVENTORY_END, &end) || end < begin) {
        return 0;
    }
    ran = 1;
    last_run = GetTickCount();
    for (slot = ARADGATE_EQUIP_SLOT_FIRST;
         slot < ARADGATE_EQUIP_SLOT_FIRST + ARADGATE_EQUIP_SLOT_COUNT && slot < (end - begin) / 4;
         slot++) {
        if (!aradgate_read_u32(begin + slot * 4, &item) ||
            !is_expendable(item, max_rarity, disassemble)) {
            continue;
        }
        if (disassemble) {
            const Field fields[] = {{slot, 2}, {0, 1}, {0xFFFF, 2}, {319, 4}};
            sent += (unsigned)send_packet(ARADGATE_CMD_DISASSEMBLE, fields, COUNT_OF(fields));
        } else {
            /* 0725 layout: container, slot, count, 0, slot + count, 0 */
            const Field fields[] = {{0, 1}, {slot, 2}, {1, 2}, {0, 4}, {slot + 1, 4}, {0, 4}};
            sent += (unsigned)send_packet(ARADGATE_CMD_SELL, fields, COUNT_OF(fields));
        }
    }
    log_line("info", "%s: %u item(s), rarity <= %lu", disassemble ? "disassemble" : "sell", sent,
             (unsigned long)max_rarity);
    return 1;
}

static int move_room(uint32_t direction) {
    uint32_t manager, stage, room;
    if (!in_dungeon() || !follow(g_config.offsets.stage_manager, &manager) ||
        !follow(manager + ARADGATE_STAGE_CURRENT, &stage) ||
        !follow(stage + ARADGATE_STAGE_ROOM, &room)) {
        return 0;
    }
    GAME_FUNCTION(RoomMove, room_move)(pointer(room), direction, 0, 0, 0, 0, 0, -1, -1);
    return 1;
}

static const char *const ACTION_NAMES[ARADGATE_ACTION_COUNT] = {
    "open_warehouse", "repair_all", "repair_equipped", "disassemble", "sell", "auto_pickup",
    "skip_room",      "skip_room",  "skip_room",       "skip_room",
};

static int action_enabled(const AradGateConfig *config, int action) {
    if (!config->enabled || !config->allow_hotkeys) return 0;
    switch (action) {
        case ARADGATE_ACTION_OPEN_WAREHOUSE: return config->open_warehouse;
        case ARADGATE_ACTION_REPAIR_ALL: return config->repair_all;
        case ARADGATE_ACTION_REPAIR_EQUIPPED: return config->repair_equipped;
        case ARADGATE_ACTION_DISASSEMBLE: return config->disassemble;
        case ARADGATE_ACTION_SELL: return config->sell;
        case ARADGATE_ACTION_AUTO_PICKUP_TOGGLE: return config->auto_pickup;
        default: return config->skip_room;
    }
}

static void run_action(int action) {
    int done;
    if (action < 0 || action >= ARADGATE_ACTION_COUNT || !g_ready[action] ||
        !action_enabled(&g_config, action)) {
        return;
    }
    switch (action) {
        case ARADGATE_ACTION_OPEN_WAREHOUSE: done = open_warehouse(); break;
        case ARADGATE_ACTION_REPAIR_ALL: done = repair_all(); break;
        case ARADGATE_ACTION_REPAIR_EQUIPPED: done = repair_equipped(); break;
        case ARADGATE_ACTION_DISASSEMBLE: done = consume_equipment(1); break;
        case ARADGATE_ACTION_SELL: done = consume_equipment(0); break;
        case ARADGATE_ACTION_AUTO_PICKUP_TOGGLE:
            g_pickup_on = !g_pickup_on;
            log_line("info", "auto_pickup: %s by hotkey", g_pickup_on ? "on" : "off");
            return;
        default: done = move_room((uint32_t)(action - ARADGATE_ACTION_ROOM_LEFT)); break;
    }
    log_line("info", "action %s: %s", ACTION_NAMES[action], done ? "done" : "not possible now");
}

static void pick_up_items(void) {
    uint32_t player, map, at, end, object, type, id;
    unsigned sent = 0;
    if (!in_dungeon() || !follow(g_config.offsets.player, &player) ||
        !follow(player + ARADGATE_PLAYER_MAP, &map) ||
        !follow(map + ARADGATE_MAP_OBJECTS_BEGIN, &at) ||
        !follow(map + ARADGATE_MAP_OBJECTS_END, &end) || end < at ||
        (end - at) / 4 > MAX_MAP_OBJECTS) {
        return;
    }
    for (; at < end && sent < PICK_UP_PER_TICK; at += 4) {
        if (follow(at, &object) && aradgate_read_u32(object + ARADGATE_OBJECT_TYPE, &type) &&
            type == ARADGATE_OBJECT_TYPE_ITEM && decode_int(object + ARADGATE_OBJECT_ID, &id)) {
            const Field fields[] = {{id & 0xFFFF, 2}, {0, 1}, {0, 1}, {0, 2}, {0, 2},
                                    {0, 2},           {0, 2}, {0, 2}, {0, 2}};
            if (!send_packet(ARADGATE_CMD_PICK_UP, fields, COUNT_OF(fields))) return;
            sent++;
        }
    }
}

static void raise_rating(void) {
    const float target = STYLE_POINTS_SSS;
    uint32_t score, address;
    if (!in_dungeon() || !follow(g_config.offsets.stage_score, &score)) return;
    address = score + ARADGATE_SCORE_STYLE;
    if (!aradgate_memory_writable(address, sizeof target) ||
        memcmp(pointer(address), &target, sizeof target) == 0) {
        return;
    }
    g_style.address = address;
    memcpy(&g_style.original, pointer(address), sizeof target);
    memcpy(pointer(address), &target, sizeof target);
}

static void restore_rating(void) {
    const float target = STYLE_POINTS_SSS;
    if (g_style.address && aradgate_memory_writable(g_style.address, sizeof target) &&
        memcmp(pointer(g_style.address), &target, sizeof target) == 0) {
        memcpy(pointer(g_style.address), &g_style.original, sizeof target);
    }
    g_style.address = 0;
}

static void tick(void) {
    if (!g_config.enabled) return;
    if (g_config.auto_pickup && g_pickup_on && g_ready[ARADGATE_ACTION_AUTO_PICKUP_TOGGLE]) {
        pick_up_items();
    }
    if (g_config.sss_rating && g_sss_ready) raise_rating();
    aradgate_extensions_tick(&g_context);
}

typedef struct {
    const char *name;
    uint32_t address;
    const char *signature;
} Requirement;

static int armed(const char *feature, const Requirement *needs, size_t count) {
    size_t i;
    for (i = 0; i < count; i++) {
        int ok = g_config.skip_signature_check
                     ? aradgate_memory_executable(needs[i].address, 1)
                     : aradgate_code_matches(needs[i].address, needs[i].signature);
        if (!ok) {
            log_line("warn", "feature %s: unavailable, %s does not match at 0x%08lX", feature,
                     needs[i].name, (unsigned long)needs[i].address);
            return 0;
        }
    }
    log_line("info", "feature %s: available", feature);
    return 1;
}

static void arm_features(void) {
    const AradGateOffsets *o = &g_config.offsets;
#define NEED(name, SIG) {#name, o->name, ARADGATE_SIG_##SIG}
#define NEED_PACKETS                                                                     \
    NEED(packet_begin, PACKET_BEGIN), NEED(packet_write_u8, PACKET_WRITE_U8),            \
        NEED(packet_write_u16, PACKET_WRITE_U16), NEED(packet_write_u32, PACKET_WRITE_U32), \
        NEED(packet_send, PACKET_SEND)
#define ARMED(feature, ...)                                                              \
    armed(feature, (const Requirement[]){__VA_ARGS__},                                   \
          COUNT_OF(((const Requirement[]){__VA_ARGS__})))
    AradGateClientInfo info;
    int i;

    memset(g_ready, 0, sizeof g_ready);
    g_sss_ready = g_epic_ready = 0;
    aradgate_client_identify(&g_config, &info);
    log_line("info", "client: timestamp=0x%08lX image_size=0x%lX 0725=%s",
             (unsigned long)info.image_timestamp, (unsigned long)info.image_size,
             info.is_0725 ? "yes" : "no");
    if (!info.is_0725) {
        log_line("warn", "not a known 0725 client (%s), all features stay off", info.mismatch);
        return;
    }

    g_ready[ARADGATE_ACTION_OPEN_WAREHOUSE] =
        ARMED("open_warehouse", NEED(open_window, OPEN_WINDOW));
    g_ready[ARADGATE_ACTION_REPAIR_ALL] = ARMED(
        "repair_all", NEED(cursor_mode_get, CURSOR_MODE_GET), NEED(cursor_mode_set, CURSOR_MODE_SET));
    g_ready[ARADGATE_ACTION_REPAIR_EQUIPPED] = ARMED("repair_equipped", NEED_PACKETS);
    g_ready[ARADGATE_ACTION_DISASSEMBLE] =
        ARMED("disassemble", NEED(decode_int, DECODE_INT), NEED_PACKETS);
    g_ready[ARADGATE_ACTION_SELL] = ARMED("sell", NEED(decode_int, DECODE_INT), NEED_PACKETS);
    g_ready[ARADGATE_ACTION_AUTO_PICKUP_TOGGLE] =
        ARMED("auto_pickup", NEED(decode_int, DECODE_INT), NEED_PACKETS);
    i = ARMED("skip_room", NEED(room_move, ROOM_MOVE));
    g_ready[ARADGATE_ACTION_ROOM_LEFT] = g_ready[ARADGATE_ACTION_ROOM_RIGHT] = i;
    g_ready[ARADGATE_ACTION_ROOM_UP] = g_ready[ARADGATE_ACTION_ROOM_DOWN] = i;
    g_epic_ready = ARMED("epic_no_confirm", NEED(epic_accept_test, EPIC_ACCEPT_TEST));
    g_sss_ready = 1;
    log_line("info", "feature sss_rating: available");
}

static void apply_patches(void) {
    const int epic = g_config.enabled && g_config.epic_no_confirm && g_epic_ready;
    if (epic && !g_epic_patch.applied) {
        static const uint8_t expected[] = {0x74, 0x34}, replacement[] = {0x90, 0x90};
        g_epic_patch.address = g_config.offsets.epic_accept_test + ARADGATE_EPIC_ACCEPT_JE_OFFSET;
        g_epic_patch.size = sizeof expected;
        memcpy(g_epic_patch.expected, expected, sizeof expected);
        memcpy(g_epic_patch.replacement, replacement, sizeof replacement);
        log_line("info", "epic_no_confirm: %s",
                 aradgate_patch_apply(&g_epic_patch) ? "on" : "could not be patched");
    } else if (!epic && g_epic_patch.applied) {
        log_line("info", "epic_no_confirm: %s",
                 aradgate_patch_restore(&g_epic_patch) ? "off" : "could not be restored");
    }
    if (!g_config.enabled || !g_config.sss_rating) restore_rating();
}

static void register_extensions(void) {
}

static void take_config(int starting) {
    AradGateConfig next;
    EnterCriticalSection(&g_config_lock);
    next = g_new_config;
    LeaveCriticalSection(&g_config_lock);

    if (starting || next.auto_pickup != g_config.auto_pickup) g_pickup_on = next.auto_pickup;
    if (starting || next.skip_signature_check != g_config.skip_signature_check ||
        memcmp(&next.offsets, &g_config.offsets, sizeof next.offsets) != 0) {
        aradgate_patch_restore(&g_epic_patch);
        restore_rating();
        g_config = next;
        arm_features();
    }
    g_config = next;
    apply_patches();
}

static void stop_features(void) {
    aradgate_extensions_shutdown(&g_context);
    aradgate_patch_restore(&g_epic_patch);
    restore_rating();
}

static LRESULT call_original(HWND window, UINT message, WPARAM wparam, LPARAM lparam) {
    return (IsWindowUnicode(window) ? CallWindowProcW : CallWindowProcA)(g_original_proc, window,
                                                                         message, wparam, lparam);
}

static LRESULT CALLBACK window_hook(HWND window, UINT message, WPARAM wparam, LPARAM lparam) {
    static int started;
    if (message == g_message) {
        if (!started) {
            started = 1;
            g_context.config = &g_config;
            g_context.game_window = window;
            g_context.log = log_line;
            take_config(1);
            aradgate_extensions_init(&g_context);
        } else if (wparam == MESSAGE_CONFIG) {
            take_config(0);
        }
        if (wparam == MESSAGE_ACTION) run_action((int)lparam);
        if (wparam == MESSAGE_TICK) {
            tick();
            InterlockedExchange(&g_tick_pending, 0);
        }
        return 0;
    }
    if (message == WM_NCDESTROY) {
        LRESULT result;
        if (started) stop_features();
        started = 0;
        result = call_original(window, message, wparam, lparam);
        InterlockedExchange(&g_tick_pending, 0);
        InterlockedExchange(&g_attached, 0);
        return result;
    }
    return call_original(window, message, wparam, lparam);
}

static BOOL CALLBACK find_window(HWND window, LPARAM result) {
    DWORD process;
    RECT client;
    GetWindowThreadProcessId(window, &process);
    if (process != GetCurrentProcessId() || !IsWindowVisible(window) || GetWindow(window, GW_OWNER) ||
        !GetClientRect(window, &client) || client.right < 640 || client.bottom < 480) {
        return TRUE;
    }
    *(HWND *)result = window;
    return FALSE;
}

static int attach(void) {
    HWND window = NULL;
    LONG_PTR previous;
    EnumWindows(find_window, (LPARAM)&window);
    if (!window) return 0;
    /* The hook may run before SetWindowLongPtr returns, so the original comes first. */
    g_original_proc = (WNDPROC)(IsWindowUnicode(window) ? GetWindowLongPtrW(window, GWLP_WNDPROC)
                                                        : GetWindowLongPtrA(window, GWLP_WNDPROC));
    if (!g_original_proc) return 0;
    InterlockedExchange(&g_attached, 1);
    previous = IsWindowUnicode(window)
                   ? SetWindowLongPtrW(window, GWLP_WNDPROC, (LONG_PTR)window_hook)
                   : SetWindowLongPtrA(window, GWLP_WNDPROC, (LONG_PTR)window_hook);
    if (!previous) {
        InterlockedExchange(&g_attached, 0);
        return 0;
    }
    g_window = window;
    return 1;
}

static int is_down(int vk) {
    return vk && (GetAsyncKeyState(vk) & 0x8000) != 0;
}

static void post_action(int action) {
    PostMessageW(g_window, g_message, MESSAGE_ACTION, action);
}

static void poll_keys(const AradGateConfig *config) {
    static uint8_t was_down[ARADGATE_ACTION_COUNT];
    static const int arrows[] = {VK_LEFT, VK_RIGHT, VK_UP, VK_DOWN};
    const uint8_t keys[] = {
#define X(key, vk) config->hotkeys.key,
        ARADGATE_HOTKEY_LIST(X)
#undef X
    };
    const int focused = GetForegroundWindow() == g_window;
    const int alt = is_down(VK_MENU), ctrl = is_down(VK_CONTROL);
    int i;

    for (i = 0; i < ARADGATE_ACTION_COUNT; i++) {
        const int is_arrow = i >= ARADGATE_ACTION_ROOM_LEFT;
        const int down = is_arrow ? is_down(arrows[i - ARADGATE_ACTION_ROOM_LEFT]) : is_down(keys[i]);
        const int modifiers = is_arrow ? alt && !ctrl : !alt && !ctrl;
        if (aradgate_key_edge(&was_down[i], down) && focused && modifiers &&
            action_enabled(config, i)) {
            post_action(i);
        }
    }
}

static void publish_config(const AradGateConfig *config) {
    EnterCriticalSection(&g_config_lock);
    g_new_config = *config;
    LeaveCriticalSection(&g_config_lock);
}

static int start_log(LPVOID module) {
    InitializeCriticalSection(&g_log_lock);
    if (!find_directory((HMODULE)module) || !file_path(g_log_path, aradgate_log_location(probe, NULL))) {
        return 0;
    }
    DeleteFileW(g_log_path);
    log_line("info", "AradGate assist started");
    return 1;
}

static void log_pvf_status(void) {
    static const struct {
        unsigned status;
        const char *level, *message;
    } messages[] = {
        {ARADGATE_PVF_STATUS_KEY, "info", "key received"},
        {ARADGATE_PVF_STATUS_BAD_KEY, "warn", "the key from the launcher is malformed"},
        {ARADGATE_PVF_STATUS_HOOKED, "info", "file access redirected"},
        {ARADGATE_PVF_STATUS_NOT_HOOKED, "warn", "file access could not be redirected"},
        {ARADGATE_PVF_STATUS_OPEN_PLAIN, "info", "not encrypted, passed through"},
        {ARADGATE_PVF_STATUS_OPEN_ENCRYPTED, "info", "decrypting"},
        {ARADGATE_PVF_STATUS_OPEN_MISMATCH, "warn", "key and file do not match, passed through"},
        {ARADGATE_PVF_STATUS_FULL, "warn", "opened too many times, not decrypted"},
    };
    static unsigned logged;
    const unsigned status = aradgate_pvf_crypto_status();
    size_t i;
    if (status == logged) return;
    for (i = 0; i < COUNT_OF(messages); i++) {
        if (messages[i].status & status & ~logged) {
            log_line(messages[i].level, "Script.pvf: %s", messages[i].message);
        }
    }
    logged = status;
}

static void log_host_status(void) {
    static int logged, used;
    const char *target = aradgate_host_redirect_target();
    if (!target) return;
    if (!logged) {
        const int hooks = aradgate_host_redirect_hooked();
        logged = 1;
        log_line(hooks ? "info" : "warn", "host_redirect: " ARADGATE_ORIGINAL_HOST " -> %s (hooks=%d)",
                 target, hooks);
    }
    if (!used && aradgate_host_redirect_used()) {
        used = 1;
        log_line("info", "host_redirect: first lookup redirected");
    }
}

DWORD WINAPI aradgate_log_worker(LPVOID module) {
    if (!start_log(module)) return 1;
    log_line("info", "assist features switched off by the launcher");
    for (;; Sleep(1000)) {
        log_host_status();
        log_pvf_status();
    }
}

DWORD WINAPI aradgate_worker(LPVOID module) {
    static AradGateConfig config;
    FILETIME stamp, seen;
    DWORD now, last_reload, last_tick, last_attach;
    int loaded;

    InitializeCriticalSection(&g_config_lock);
    if (!start_log(module)) return 1;

    g_message = RegisterWindowMessageW(L"AradGate.Assist");
    if (!g_message) return 1;
    register_extensions();

    aradgate_config_defaults(&config);
    config_stamp(&seen);
    loaded = load_config(&config);
    if (loaded == 0) {
        write_default_config(&config);
        config_stamp(&seen);
    }
    log_line(loaded < 0 ? "warn" : "info", "config: %s, enabled=%d allow_hotkeys=%d",
             loaded > 0 ? "loaded" : loaded ? "unreadable, using defaults" : "created", config.enabled,
             config.allow_hotkeys);
    if (loaded < 0) memset(&seen, 0, sizeof seen);
    publish_config(&config);

    last_reload = last_tick = GetTickCount();
    last_attach = last_reload - ATTACH_RETRY_MS;
    for (;; Sleep(POLL_MS)) {
        now = GetTickCount();
        log_host_status();
        log_pvf_status();
        if (now - last_reload >= aradgate_config_reload_interval(&config)) {
            last_reload = now;
            if (config_stamp(&stamp) && CompareFileTime(&stamp, &seen) != 0 &&
                load_config(&config) > 0) {
                seen = stamp;
                publish_config(&config);
                log_line("info", "config: reloaded, enabled=%d allow_hotkeys=%d", config.enabled,
                         config.allow_hotkeys);
                if (g_attached) PostMessageW(g_window, g_message, MESSAGE_CONFIG, 0);
            }
        }
        if (!g_attached) {
            if (now - last_attach < ATTACH_RETRY_MS) continue;
            last_attach = now;
            if (!attach()) continue;
            log_line("info", "game window found");
        }
        poll_keys(&config);
        if (now - last_tick >= TICK_MS && !InterlockedExchange(&g_tick_pending, 1)) {
            last_tick = now;
            if (!PostMessageW(g_window, g_message, MESSAGE_TICK, 0)) {
                InterlockedExchange(&g_tick_pending, 0);
            }
        }
    }
}

void aradgate_features_detach(void) {
    aradgate_patch_restore(&g_epic_patch);
}

#ifndef ARADGATE_FEATURES_0725_H
#define ARADGATE_FEATURES_0725_H

/* DNF.exe does not lock its game state: only the thread that owns the game window may
 * touch it, never the worker thread. */

#include <stdint.h>

typedef enum {
    ARADGATE_ACTION_OPEN_WAREHOUSE,
    ARADGATE_ACTION_REPAIR_ALL,
    ARADGATE_ACTION_REPAIR_EQUIPPED,
    ARADGATE_ACTION_DISASSEMBLE,
    ARADGATE_ACTION_SELL,
    ARADGATE_ACTION_AUTO_PICKUP_TOGGLE,
    ARADGATE_ACTION_ROOM_LEFT, /* order of the client's room_move directions */
    ARADGATE_ACTION_ROOM_RIGHT,
    ARADGATE_ACTION_ROOM_UP,
    ARADGATE_ACTION_ROOM_DOWN,
    ARADGATE_ACTION_COUNT
} AradGateAction;

static inline int aradgate_key_edge(uint8_t *was_down, int is_down) {
    int pressed = is_down && !*was_down;
    *was_down = is_down != 0;
    return pressed;
}

#ifdef _WIN32
#include <windows.h>

#include "config_ini.h"

/* Not thread-safe: only for DllMain, before the worker thread starts. */
int aradgate_config_load(HMODULE module, AradGateConfig *config);

DWORD WINAPI aradgate_worker(LPVOID module);

DWORD WINAPI aradgate_log_worker(LPVOID module);

void aradgate_features_detach(void);
#endif

#endif

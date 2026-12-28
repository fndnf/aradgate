#ifndef ARADGATE_CONFIG_INI_H
#define ARADGATE_CONFIG_INI_H

#include <stddef.h>
#include <stdint.h>

#include "offsets_0725.h"

#define ARADGATE_CONFIG_FILE "aradgate_assist.ini"
#define ARADGATE_LOG_FILE "aradgate_assist.log"
#define ARADGATE_DATA_DIR "aradgate"
#ifdef _WIN32
#define ARADGATE_IN_DATA_DIR(file) ARADGATE_DATA_DIR "\\" file
#else
#define ARADGATE_IN_DATA_DIR(file) ARADGATE_DATA_DIR "/" file
#endif
#define ARADGATE_CONFIG_MAX_BYTES (64u * 1024u)
#define ARADGATE_GAME_HOST_SIZE 256

#define ARADGATE_SWITCH_LIST(X)                                                          \
    X(general, enabled)                                                                  \
    X(general, allow_hotkeys)                                                            \
    X(features, skip_room)                                                               \
    X(features, auto_pickup)                                                             \
    X(features, open_warehouse)                                                          \
    X(features, repair_all)                                                              \
    X(features, repair_equipped)                                                         \
    X(features, disassemble)                                                             \
    X(features, sell)                                                                    \
    X(features, epic_no_confirm)                                                         \
    X(features, sss_rating)

#define ARADGATE_HOTKEY_LIST(X)                                                          \
    X(open_warehouse, 113)                                                               \
    X(repair_all, 114)                                                                   \
    X(repair_equipped, 115)                                                              \
    X(disassemble, 116)                                                                  \
    X(sell, 117)                                                                         \
    X(auto_pickup_toggle, 118)

typedef struct {
#define X(section, key) int key;
    ARADGATE_SWITCH_LIST(X)
#undef X
    uint32_t config_reload_ms;
    struct {
#define X(key, vk) uint8_t key;
        ARADGATE_HOTKEY_LIST(X)
#undef X
    } hotkeys;
    struct {
        uint32_t sell_max_rarity;
        uint32_t disassemble_max_rarity;
    } rules;
    AradGateOffsets offsets;
    int skip_signature_check;
    char game_host[ARADGATE_GAME_HOST_SIZE];
} AradGateConfig;

#define ARADGATE_RARITY_DEFAULT 1u
#define ARADGATE_RARITY_LIMIT 3u

typedef int (*AradGateProbe)(const char *path, int directory, void *context);

const char *aradgate_config_location(AradGateProbe exists, void *context);
const char *aradgate_log_location(AradGateProbe exists, void *context);

void aradgate_config_defaults(AradGateConfig *config);

void aradgate_config_parse(AradGateConfig *config, const char *text, size_t length);

size_t aradgate_config_write(const AradGateConfig *config, char *out, size_t size);

uint32_t aradgate_config_reload_interval(const AradGateConfig *config);

#endif

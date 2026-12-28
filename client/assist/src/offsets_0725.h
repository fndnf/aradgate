#ifndef ARADGATE_OFFSETS_0725_H
#define ARADGATE_OFFSETS_0725_H

/* [ref] = known from community source only, not confirmed in the client. Everything
 * untagged is [code] = read from the disassembly of 0725 clients. */

#include <stddef.h>
#include <stdint.h>

/* DNF.exe has no relocations, so it always loads here and the addresses below are absolute. */
#define ARADGATE_IMAGE_BASE 0x00400000u

#define ARADGATE_OFFSET_LIST(X)                                                          \
    X(packet_sender, 0x01AFB37Cu)                                                        \
    X(packet_begin, 0x01132930u)                                                         \
    X(packet_write_u8, 0x01133120u)                                                      \
    X(packet_write_u16, 0x01133150u)                                                     \
    X(packet_write_u32, 0x01133180u)                                                     \
    X(packet_send, 0x01132A90u)                                                          \
    X(decode_int, 0x011A0DE0u)                                                           \
    X(player, 0x01AC790Cu)                                                               \
    X(dungeon_id, 0x02162728u) /* [ref] */                                               \
    X(inventory, 0x01A6F754u)                                                            \
    X(ui_manager, 0x01A6F750u)                                                           \
    X(open_window, 0x00E77470u)                                                          \
    X(cursor_mode_get, 0x011C8070u)                                                      \
    X(cursor_mode_set, 0x011C8060u)                                                      \
    X(stage_manager, 0x01A6F748u)                                                        \
    X(room_move, 0x007D85A0u)                                                            \
    X(stage_score, 0x01A6A874u)                                                          \
    X(epic_accept_test, 0x00F619A6u)

typedef struct {
#define X(name, address) uint32_t name;
    ARADGATE_OFFSET_LIST(X)
#undef X
} AradGateOffsets;

#define ARADGATE_OFFSETS_DEFAULT_INIT                                                    \
    { ARADGATE_OFFSET_LIST(ARADGATE_OFFSET_VALUE_) }
#define ARADGATE_OFFSET_VALUE_(name, address) address,

/* 0725 EXEs in circulation are repacked: hashes, sizes and timestamps differ, only the
 * machine code is stable. ?? masks absolute addresses and relative branches. */
#define ARADGATE_SIG_PACKET_BEGIN                                                        \
    "55 8B EC 83 EC 18 A1 ?? ?? ?? ?? 33 C5 89 45 FC 56 8B F1 80 7E 08 00"
#define ARADGATE_SIG_PACKET_WRITE_U8                                                     \
    "55 8B EC 80 79 08 00 75 09 B8 54 00 00 80 5D C2 04 00 FF 81 58 C2 2B 00 6A 01"
#define ARADGATE_SIG_PACKET_WRITE_U16                                                    \
    "55 8B EC 80 79 08 00 75 09 B8 54 00 00 80 5D C2 04 00 83 81 58 C2 2B 00 02 6A 02"
#define ARADGATE_SIG_PACKET_WRITE_U32                                                    \
    "55 8B EC 80 79 08 00 75 09 B8 54 00 00 80 5D C2 04 00 83 81 58 C2 2B 00 04 6A 04"
#define ARADGATE_SIG_PACKET_SEND "55 8B EC B8 4C 00 04 00 E8 ?? ?? ?? ?? A1 ?? ?? ?? ?? 33 C5"
#define ARADGATE_SIG_DECODE_INT                                                          \
    "55 8B EC 8B 01 56 8B 35 ?? ?? ?? ?? 8B D0 C1 EA 10 8B 54 96 24 25 FF FF 00 00"
#define ARADGATE_SIG_OPEN_WINDOW "55 8B EC 83 EC 2C E9 ?? ?? ?? ?? ?? ?? 53 56 57 89 4D F8 0F 84"
#define ARADGATE_SIG_CURSOR_MODE_GET "A1 ?? ?? ?? ?? C3"
#define ARADGATE_SIG_CURSOR_MODE_SET "55 8B EC 8B 45 08 A3 ?? ?? ?? ?? 5D C3"
#define ARADGATE_SIG_ROOM_MOVE                                                           \
    "E9 ?? ?? ?? ?? 68 ?? ?? ?? ?? 64 A1 00 00 00 00 50 83 EC 08 53 56 57"
#define ARADGATE_SIG_EPIC_ACCEPT_TEST                                                    \
    "84 C0 74 34 8B 0D ?? ?? ?? ?? 68 2D 01 00 00 E8 ?? ?? ?? ?? 8B 0D ?? ?? ?? ?? 6A 00"

static inline int aradgate_signature_matches(const uint8_t *code, size_t size,
                                             const char *pattern) {
    size_t n = 0;
    while (*pattern) {
        unsigned value = 0;
        int i, wildcard = 0;
        if (*pattern == ' ') {
            pattern++;
            continue;
        }
        for (i = 0; i < 2; i++, pattern++) {
            char c = *pattern;
            if (c >= '0' && c <= '9') value = value * 16 + (unsigned)(c - '0');
            else if (c >= 'A' && c <= 'F') value = value * 16 + (unsigned)(c - 'A' + 10);
            else if (c == '?') wildcard = 1;
            else return 0;
        }
        if (n >= size || (!wildcard && code[n] != value)) return 0;
        n++;
    }
    return n > 0;
}

static inline size_t aradgate_signature_size(const char *pattern) {
    size_t n = 0;
    for (; *pattern; pattern++) n += *pattern != ' ';
    return n / 2;
}

#define ARADGATE_SENDER_CONNECTED 0x08u
#define ARADGATE_PLAYER_MAP 0xB8u            /* [ref] */
#define ARADGATE_MAP_OBJECTS_BEGIN 0xB0u     /* [ref] */
#define ARADGATE_MAP_OBJECTS_END 0xB4u       /* [ref] */
#define ARADGATE_OBJECT_TYPE 0x90u
#define ARADGATE_OBJECT_TYPE_ITEM 0x121u
#define ARADGATE_OBJECT_ID 0x98u             /* [ref] */
#define ARADGATE_INVENTORY_BEGIN 0x38u
#define ARADGATE_INVENTORY_END 0x3Cu
#define ARADGATE_EQUIP_SLOT_FIRST 9u         /* [ref] */
#define ARADGATE_EQUIP_SLOT_COUNT 48u        /* [ref] */
#define ARADGATE_ITEM_RARITY 0xF4u           /* [ref] 0 common .. 4 epic */
#define ARADGATE_ITEM_LOCK 0x164u            /* [ref] */
#define ARADGATE_ITEM_SEAL 0x1ECu            /* [ref] */
#define ARADGATE_ITEM_SEALED 128u            /* [ref] */
#define ARADGATE_STAGE_CURRENT 0x20A050u
#define ARADGATE_STAGE_ROOM 0x4Cu
#define ARADGATE_SCORE_STYLE 0x5Cu
#define ARADGATE_OBFUSCATED_VALUE 0x08u

#define ARADGATE_WINDOW_WAREHOUSE 0x39u
#define ARADGATE_CURSOR_NORMAL 0u
#define ARADGATE_CURSOR_REPAIR 6u            /* [ref] */
#define ARADGATE_CMD_SELL 24u                /* [ref] */
#define ARADGATE_CMD_REPAIR 25u              /* [ref] slot 0xFFFF = everything worn */
#define ARADGATE_CMD_DISASSEMBLE 28u         /* [ref] */
#define ARADGATE_CMD_PICK_UP 46u

#define ARADGATE_EPIC_ACCEPT_JE_OFFSET 2u

#endif

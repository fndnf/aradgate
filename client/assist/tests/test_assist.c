#include <stdarg.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/stat.h>
#include <unistd.h>

#include "config_ini.h"
#include "extension.h"
#include "features_0725.h"
#include "host_redirect.h"
#include "pvf_crypto.h"

static int g_checks, g_failures;

#define CHECK(condition)                                                                 \
    do {                                                                                 \
        g_checks++;                                                                      \
        if (!(condition)) {                                                              \
            g_failures++;                                                                \
            fprintf(stderr, "%s:%d: %s: failed: %s\n", __FILE__, __LINE__, __func__,     \
                    #condition);                                                         \
        }                                                                                \
    } while (0)

static AradGateConfig parse(const char *text) {
    AradGateConfig config;
    aradgate_config_parse(&config, text, strlen(text));
    return config;
}

static int same(const AradGateConfig *a, const AradGateConfig *b) {
    return memcmp(a, b, sizeof *a) == 0;
}

static int is_default(const AradGateConfig *config) {
    AradGateConfig defaults;
    aradgate_config_defaults(&defaults);
    return same(config, &defaults);
}

static size_t read_fixture(const char *name, char *out, size_t size) {
    const char *slash = strrchr(__FILE__, '/');
    char path[1024];
    FILE *file;
    size_t n;
    snprintf(path, sizeof path, "%.*sfixtures/%s", slash ? (int)(slash - __FILE__ + 1) : 0, __FILE__,
             name);
    file = fopen(path, "rb");
    CHECK(file != NULL);
    if (!file) return 0;
    n = fread(out, 1, size - 1, file);
    out[n] = '\0';
    fclose(file);
    return n;
}

static void test_defaults(void) {
    AradGateConfig c;
    int switches = 0, on = 0;
    aradgate_config_defaults(&c);
#define X(section, key) switches++, on += c.key;
    ARADGATE_SWITCH_LIST(X)
#undef X
    CHECK(switches == 11 && on == 11);
    CHECK(c.config_reload_ms == 1000);
    CHECK(c.hotkeys.open_warehouse == 113 && c.hotkeys.repair_all == 114);
    CHECK(c.hotkeys.repair_equipped == 115 && c.hotkeys.disassemble == 116);
    CHECK(c.hotkeys.sell == 117 && c.hotkeys.auto_pickup_toggle == 118);
    CHECK(c.rules.sell_max_rarity == 1 && c.rules.disassemble_max_rarity == 1);
    CHECK(c.offsets.packet_begin == 0x01132930 && !c.skip_signature_check);
    c = parse("");
    CHECK(is_default(&c));
}

static void test_launcher_files(void) {
    static char text[8192], out[8192];
    size_t n = read_fixture("default.ini", text, sizeof text);
    AradGateConfig c;
    aradgate_config_parse(&c, text, n);
    CHECK(is_default(&c));
    CHECK(aradgate_config_write(&c, out, sizeof out) == n && strcmp(out, text) == 0);

    n = read_fixture("customized.ini", text, sizeof text);
    aradgate_config_parse(&c, text, n);
    {
        int index = 0;
#define X(section, key)                                                                  \
    CHECK(c.key == (index % 2 == 0));                                                    \
    index++;
        ARADGATE_SWITCH_LIST(X)
#undef X
    }
    CHECK(c.config_reload_ms == 2500);
    CHECK(c.hotkeys.open_warehouse == 0 && c.hotkeys.repair_all == 65);
    CHECK(c.hotkeys.repair_equipped == 192 && c.hotkeys.disassemble == 45);
    CHECK(c.hotkeys.sell == 96 && c.hotkeys.auto_pickup_toggle == 123);
    CHECK(c.rules.sell_max_rarity == 0 && c.rules.disassemble_max_rarity == 2);
    CHECK(c.offsets.packet_begin == 0x01132940);
    CHECK(aradgate_config_write(&c, out, sizeof out) == n && strcmp(out, text) == 0);
}

static void test_each_switch(void) {
#define X(section, key)                                                                  \
    {                                                                                    \
        static char out[8192];                                                           \
        AradGateConfig c = parse("[" #section "]\n" #key "=0\n"), again;                 \
        CHECK(!c.key);                                                                   \
        again = c;                                                                       \
        again.key = 1;                                                                   \
        CHECK(is_default(&again));                                                       \
        aradgate_config_write(&c, out, sizeof out);                                      \
        again = parse(out);                                                              \
        CHECK(same(&again, &c));                                                         \
        c = parse("[other]\n" #key "=0\n");                                              \
        CHECK(is_default(&c));                                                           \
    }
    ARADGATE_SWITCH_LIST(X)
#undef X
}

static void test_lenient_parsing(void) {
    AradGateConfig c = parse(
        "\xEF\xBB\xBF; top\r\n[General]\r\n Enabled = OFF \r\nallow_hotkeys=maybe\r\n"
        "config_reload_ms=250 ; fast\r\ngarbage\r\n[HOTKEYS]\r\nsell=999\r\nrepair_all=65\r\n");
    CHECK(!c.enabled && c.allow_hotkeys && c.config_reload_ms == 250);
    CHECK(c.hotkeys.sell == 117 && c.hotkeys.repair_all == 65);

    c = parse("[features]\nsell=0\n[hotkeys]\nsell=65\n");
    CHECK(!c.sell && c.hotkeys.sell == 65 && c.repair_all);

    c = parse("[features]\nskip_room=no\nskip_room=YES\nsell=False\ndisassemble=2\n# x=1\n=\n[\n");
    CHECK(c.skip_room && !c.sell && c.disassemble);

    c = parse("[general]\nconfig_reload_ms=4294967296\n[hotkeys]\nsell=-1\nrepair_all=0x41\n"
              "disassemble=+66\nopen_warehouse=\nauto_pickup_toggle=1 2");
    CHECK(c.config_reload_ms == 1000 && c.hotkeys.sell == 117 && c.hotkeys.repair_all == 114);
    CHECK(c.hotkeys.disassemble == 66 && c.hotkeys.open_warehouse == 113);
    CHECK(c.hotkeys.auto_pickup_toggle == 118);

    {
        static const char text[] = "[hotkeys]\nsell=65";
        aradgate_config_parse(&c, text, sizeof text - 2);
        CHECK(c.hotkeys.sell == 6);
    }
    {
        char noise[4096];
        unsigned i, x = 1;
        for (i = 0; i < sizeof noise; i++) {
            x = x * 1103515245u + 12345u;
            noise[i] = (char)(x >> 16);
        }
        aradgate_config_parse(&c, noise, sizeof noise);
        CHECK(is_default(&c));
    }
}

static void test_reload(void) {
    AradGateConfig c = parse("[general]\nenabled=0\n[hotkeys]\nsell=65\n");
    CHECK(!c.enabled && c.hotkeys.sell == 65);
    aradgate_config_parse(&c, "[general]\nallow_hotkeys=0\n", 26);
    CHECK(c.enabled && !c.allow_hotkeys && c.hotkeys.sell == 117);

    c.config_reload_ms = 0;
    CHECK(aradgate_config_reload_interval(&c) == 200);
    c.config_reload_ms = 1500;
    CHECK(aradgate_config_reload_interval(&c) == 1500);
    c.config_reload_ms = UINT32_MAX;
    CHECK(aradgate_config_reload_interval(&c) == 60000);
}

static void test_optional_sections(void) {
    AradGateConfig c = parse("[rules]\nsell_max_rarity=4\ndisassemble_max_rarity=x\n");
    CHECK(c.rules.sell_max_rarity == 3 && c.rules.disassemble_max_rarity == 1);

    c = parse("[offsets_override]\npacket_send=0x0112ABCD\nplayer=4194304\ndecode_int=0\n"
              "open_window=0x\nroom_move=0x100000000\nskip_signature_check=1\n");
    CHECK(c.offsets.packet_send == 0x0112ABCD && c.offsets.player == 0x00400000);
    CHECK(c.offsets.decode_int == 0x011A0DE0 && c.offsets.open_window == 0x00E77470);
    CHECK(c.offsets.room_move == 0x007D85A0 && c.skip_signature_check);
}

static void test_network_section(void) {
    static char out[8192], expected[8192], text[512];
    AradGateConfig c = parse("[Network]\r\n Game_Host = game.example.com ; note\r\n"), again;
    size_t n;
    CHECK(strcmp(c.game_host, "game.example.com") == 0);
    n = read_fixture("default.ini", expected, sizeof expected);
    snprintf(expected + n, sizeof expected - n, "\r\n[network]\r\ngame_host=game.example.com\r\n");
    CHECK(aradgate_config_write(&c, out, sizeof out) == strlen(expected));
    CHECK(strcmp(out, expected) == 0);
    again = parse(out);
    CHECK(same(&again, &c));

    again = parse("[network]\ngame_host=a-much-longer.example.com\ngame_host=game.example.com\n");
    CHECK(same(&again, &c));
    c = parse("[network]\ngame_host=game.example.com\ngame_host=\n[general]\ngame_host=x\n");
    CHECK(is_default(&c));

    n = (size_t)snprintf(text, sizeof text, "[network]\ngame_host=");
    memset(text + n, 'a', 255);
    text[n + 255] = '\0';
    c = parse(text);
    CHECK(strlen(c.game_host) == 255);
    text[n + 255] = 'a';
    text[n + 256] = '\0';
    c = parse(text);
    CHECK(is_default(&c));
}

static void test_host_validation(void) {
    static const char *const good[] = {
        "a", "203.0.113.7", "255.255.255.255", "game.example.com", "1.example.com", "a-b.C2",
        "start.dnf.tw.example.com", "xstart.dnf.tw",
    };
    static const char *const bad[] = {
        "", ".", "a..b", ".a", "a.", "-a", "a-", "a-.b", "a.-b", "a b", " a", "a\n", "a:1",
        "203.0.113.7:80", "http://a", "a/b", "a_b", "\xE6\xB8\xB8.example.com", "256.0.0.1", "1.2.3",
        "1.2.3.4.5", "01.2.3.4", "1.2.3.0004", "7", "example.7", "start.dnf.tw", "START.dnf.TW",
        "start.dnf.tw.",
    };
    char host[300];
    size_t i;
    for (i = 0; i < sizeof good / sizeof good[0]; i++) CHECK(aradgate_host_valid(good[i]));
    for (i = 0; i < sizeof bad / sizeof bad[0]; i++) CHECK(!aradgate_host_valid(bad[i]));
    CHECK(!aradgate_host_valid(NULL));

    memset(host, 'a', sizeof host);
    host[63] = '\0';
    CHECK(aradgate_host_valid(host));
    host[63] = 'a', host[64] = '\0';
    CHECK(!aradgate_host_valid(host));
    host[63] = host[127] = host[191] = '.';
    host[64] = 'a', host[253] = '\0';
    CHECK(aradgate_host_valid(host));
    host[253] = 'a', host[254] = '\0';
    CHECK(!aradgate_host_valid(host));
}

static void test_host_rewrite(void) {
    static const char *const match[] = {"start.dnf.tw", "start.dnf.tw.", "START.Dnf.tW", "Start.DNF.TW."};
    static const char *const other[] = {
        "", ".", "start.dnf.t", "start.dnf.tw..", "start.dnf.tw ", "xstart.dnf.tw", "start.dnf.twx",
        "start.dnf.tw.example.com", "start-dnf.tw", "dnf.tw",
    };
    static const char target[] = "game.example.com";
    size_t i;
    for (i = 0; i < sizeof match / sizeof match[0]; i++) {
        CHECK(aradgate_host_should_redirect(match[i]));
        CHECK(aradgate_host_rewrite(match[i], target) == target);
        CHECK(aradgate_host_rewrite(match[i], "bad host") == match[i]);
        CHECK(aradgate_host_rewrite(match[i], "") == match[i]);
        CHECK(aradgate_host_rewrite(match[i], NULL) == match[i]);
    }
    for (i = 0; i < sizeof other / sizeof other[0]; i++) {
        CHECK(!aradgate_host_should_redirect(other[i]));
        CHECK(aradgate_host_rewrite(other[i], target) == other[i]);
    }
    CHECK(!aradgate_host_should_redirect(NULL));
    CHECK(aradgate_host_rewrite(NULL, target) == NULL);
}

static void test_write_is_bounded(void) {
    char out[32];
    AradGateConfig c;
    size_t full;
    aradgate_config_defaults(&c);
    full = aradgate_config_write(&c, NULL, 0);
    memset(out, 'x', sizeof out);
    CHECK(aradgate_config_write(&c, out, 16) == full && full > sizeof out);
    CHECK(strlen(out) == 15 && out[16] == 'x');
}

static int probe_directory(const char *path, int directory, void *root) {
    char full[1024];
    struct stat info;
    snprintf(full, sizeof full, "%s/%s", (const char *)root, path);
    return stat(full, &info) == 0 && !S_ISDIR(info.st_mode) == !directory;
}

static void touch(const char *root, const char *path) {
    char full[1024];
    FILE *file;
    snprintf(full, sizeof full, "%s/%s", root, path);
    file = fopen(full, "wb");
    CHECK(file != NULL);
    if (file) fclose(file);
}

static void test_file_locations(void) {
    static const char inside[] = "aradgate/aradgate_assist.ini", outside[] = "aradgate_assist.ini";
    char root[] = "/tmp/aradgate-test-XXXXXX", path[1024];
#define CONFIG_IS(expected) \
    CHECK(strcmp(aradgate_config_location(probe_directory, root), expected) == 0)
#define LOG_IS(expected) \
    CHECK(strcmp(aradgate_log_location(probe_directory, root), expected) == 0)
    CHECK(mkdtemp(root) != NULL);

    CONFIG_IS(outside);
    LOG_IS("aradgate_assist.log");
    touch(root, outside);
    CONFIG_IS(outside);

    snprintf(path, sizeof path, "%s/aradgate", root);
    CHECK(mkdir(path, 0700) == 0);
    CONFIG_IS(outside);
    LOG_IS("aradgate/aradgate_assist.log");
    touch(root, inside);
    CONFIG_IS(inside);

    snprintf(path, sizeof path, "%s/%s", root, outside);
    CHECK(unlink(path) == 0);
    CONFIG_IS(inside);
    snprintf(path, sizeof path, "%s/%s", root, inside);
    CHECK(unlink(path) == 0);
    CONFIG_IS(inside);

    snprintf(path, sizeof path, "%s/aradgate", root);
    CHECK(rmdir(path) == 0);
    touch(root, "aradgate");
    CONFIG_IS(outside);
    LOG_IS("aradgate_assist.log");
    CHECK(unlink(path) == 0 && rmdir(root) == 0);
#undef CONFIG_IS
#undef LOG_IS
}

static AradGatePvfKey make_key(const char *nonce) {
    char text[ARADGATE_PVF_KEY_TEXT_LENGTH + 1];
    AradGatePvfKey key;
    snprintf(text, sizeof text, "%s:%s",
             "000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f", nonce);
    CHECK(aradgate_pvf_key_parse(text, &key));
    return key;
}

static void test_rfc8439_section_2_3_2_block(void) {
    static const uint8_t expected[64] = {
        0x10, 0xf1, 0xe7, 0xe4, 0xd1, 0x3b, 0x59, 0x15, 0x50, 0x0f, 0xdd, 0x1f, 0xa3,
        0x20, 0x71, 0xc4, 0xc7, 0xd1, 0xf4, 0xc7, 0x33, 0xc0, 0x68, 0x03, 0x04, 0x22,
        0xaa, 0x9a, 0xc3, 0xd4, 0x6c, 0x4e, 0xd2, 0x82, 0x64, 0x46, 0x07, 0x9f, 0xaa,
        0x09, 0x14, 0xc2, 0xd7, 0x05, 0xd9, 0x8b, 0x02, 0xa2, 0xb5, 0x12, 0x9c, 0xd1,
        0xde, 0x16, 0x4e, 0xb9, 0xcb, 0xd0, 0x83, 0xe8, 0xa2, 0x50, 0x3c, 0x4e,
    };
    const AradGatePvfKey key = make_key("000000090000004a00000000");
    uint8_t block[64];
    aradgate_chacha20_block(&key, 1, block);
    CHECK(memcmp(block, expected, sizeof block) == 0);
}

static void test_rfc8439_section_2_4_2_encryption(void) {
    static const char text[] =
        "Ladies and Gentlemen of the class of '99: If I could offer you only one tip for the "
        "future, sunscreen would be it.";
    static const uint8_t expected[114] = {
        0x6e, 0x2e, 0x35, 0x9a, 0x25, 0x68, 0xf9, 0x80, 0x41, 0xba, 0x07, 0x28, 0xdd,
        0x0d, 0x69, 0x81, 0xe9, 0x7e, 0x7a, 0xec, 0x1d, 0x43, 0x60, 0xc2, 0x0a, 0x27,
        0xaf, 0xcc, 0xfd, 0x9f, 0xae, 0x0b, 0xf9, 0x1b, 0x65, 0xc5, 0x52, 0x47, 0x33,
        0xab, 0x8f, 0x59, 0x3d, 0xab, 0xcd, 0x62, 0xb3, 0x57, 0x16, 0x39, 0xd6, 0x24,
        0xe6, 0x51, 0x52, 0xab, 0x8f, 0x53, 0x0c, 0x35, 0x9f, 0x08, 0x61, 0xd8, 0x07,
        0xca, 0x0d, 0xbf, 0x50, 0x0d, 0x6a, 0x61, 0x56, 0xa3, 0x8e, 0x08, 0x8a, 0x22,
        0xb6, 0x5e, 0x52, 0xbc, 0x51, 0x4d, 0x16, 0xcc, 0xf8, 0x06, 0x81, 0x8c, 0xe9,
        0x1a, 0xb7, 0x79, 0x37, 0x36, 0x5a, 0xf9, 0x0b, 0xbf, 0x74, 0xa3, 0x5b, 0xe6,
        0xb4, 0x0b, 0x8e, 0xed, 0xf2, 0x78, 0x5e, 0x42, 0x87, 0x4d,
    };
    const AradGatePvfKey key = make_key("000000000000004a00000000");
    uint8_t data[sizeof text - 1];
    CHECK(sizeof data == sizeof expected);
    memcpy(data, text, sizeof data);
    aradgate_chacha20_xor(&key, 64, data, sizeof data);
    CHECK(memcmp(data, expected, sizeof data) == 0);
    aradgate_chacha20_xor(&key, 64, data, sizeof data);
    CHECK(memcmp(data, text, sizeof data) == 0);
}

static void test_chacha20_random_access(void) {
    static uint8_t plain[5000], cipher[sizeof plain], work[sizeof plain];
    const AradGatePvfKey key = make_key("a1a2a3a4a5a6a7a8a9aaabac");
    static const size_t chunks[] = {1, 3, 63, 64, 65, 127, 128, 1000, sizeof plain};
    size_t i, offset, length;
    int wrong = 0;
    for (i = 0; i < sizeof plain; i++) plain[i] = (uint8_t)(i * 31 + i / 256);
    memcpy(cipher, plain, sizeof plain);
    aradgate_chacha20_xor(&key, 0, cipher, sizeof cipher);

    aradgate_chacha20_block(&key, 0, work);
    for (i = 0; i < 64; i++) wrong += (cipher[i] ^ plain[i]) != work[i];
    CHECK(!wrong);

    for (i = 0; i < sizeof chunks / sizeof chunks[0]; i++) {
        memcpy(work, cipher, sizeof work);
        for (offset = 0; offset < sizeof work; offset += length) {
            length = sizeof work - offset < chunks[i] ? sizeof work - offset : chunks[i];
            aradgate_chacha20_xor(&key, offset, work + offset, length);
        }
        CHECK(memcmp(work, plain, sizeof work) == 0);
    }
    for (offset = 0; offset <= 130; offset++) {
        for (length = 0; length <= 130; length++) {
            memcpy(work, cipher, 512);
            aradgate_chacha20_xor(&key, offset, work + offset, length);
            wrong += memcmp(work, cipher, offset) != 0;
            wrong += memcmp(work + offset, plain + offset, length) != 0;
            wrong += memcmp(work + offset + length, cipher + offset + length,
                            512 - offset - length) != 0;
        }
    }
    CHECK(!wrong);

    memset(work, 0, 64);
    aradgate_chacha20_xor(&key, (UINT64_C(5) << 30) + 7, work, 10);
    aradgate_chacha20_block(&key, (uint32_t)((UINT64_C(5) << 30) / 64), work + 64);
    CHECK(memcmp(work, work + 64 + 7, 10) == 0);
}

static void test_pvf_detection(void) {
    static const uint8_t plain[4] = {0x24, 0, 0, 0};
    static const uint8_t other[4] = {'P', 'K', 3, 4};
    const AradGatePvfKey key = make_key("000000000000004a00000000");
    const AradGatePvfKey wrong = make_key("000000000000004b00000000");
    uint8_t encrypted[4];
    memcpy(encrypted, plain, sizeof plain);
    aradgate_chacha20_xor(&key, 0, encrypted, sizeof encrypted);
    CHECK(aradgate_pvf_detect(&key, plain) == ARADGATE_PVF_PLAIN);
    CHECK(aradgate_pvf_detect(&key, encrypted) == ARADGATE_PVF_ENCRYPTED);
    CHECK(aradgate_pvf_detect(&wrong, plain) == ARADGATE_PVF_PLAIN);
    CHECK(aradgate_pvf_detect(&wrong, encrypted) == ARADGATE_PVF_UNKNOWN);
    CHECK(aradgate_pvf_detect(&key, other) == ARADGATE_PVF_UNKNOWN);
}

static void test_pvf_key_parser(void) {
#define KEY62 "112233445566778899aabbccddeeffFFEEDDCCBBAA99887766554433221100"
#define KEY64 "00" KEY62
    static const char *const bad[] = {
        "",
        ":",
        KEY64,
        KEY64 ":",
        KEY64 ":0102030405060708090a0b",
        KEY64 ":0102030405060708090a0b0c0d",
        KEY64 ":0102030405060708090a0b0c ",
        "0" KEY64 ":0102030405060708090a0b0",
        KEY64 "-0102030405060708090a0b0c",
        KEY64 ":0102030405060708090a0b0g",
        "0x" KEY62 ":0102030405060708090a0b0c",
    };
    AradGatePvfKey key, zero;
    size_t i;
    memset(&zero, 0, sizeof zero);
    CHECK(aradgate_pvf_key_parse(KEY64 ":0102030405060708090a0b0C", &key));
    CHECK(key.key[0] == 0x00 && key.key[1] == 0x11 && key.key[15] == 0xff && key.key[16] == 0xff);
    CHECK(key.key[31] == 0x00 && key.nonce[0] == 1 && key.nonce[11] == 12);
    for (i = 0; i < sizeof bad / sizeof bad[0]; i++) {
        memset(&key, 0xAA, sizeof key);
        CHECK(!aradgate_pvf_key_parse(bad[i], &key));
        CHECK(memcmp(&key, &zero, sizeof key) == 0);
    }
    CHECK(!aradgate_pvf_key_parse(NULL, &key));
#undef KEY62
#undef KEY64
}

static void test_pvf_file_name(void) {
    static const struct {
        const char *path;
        int matches;
    } cases[] = {
        {"Script.pvf", 1},          {"SCRIPT.PVF", 1},       {".\\script.pvf", 1},
        {"C:\\DNF\\Script.pvf", 1}, {"C:/DNF/Script.pvf", 1}, {"C:Script.pvf", 1},
        {"\xC4\x5CScript.pvf", 1}, {"", 0},                 {"Script.pvf.bak", 0},
        {"MyScript.pvf", 0},        {"Script.pv", 0},        {"Script.pvf\\a.npk", 0},
        {"sound.npk", 0},
    };
    size_t i, k;
    for (i = 0; i < sizeof cases / sizeof cases[0]; i++) {
        uint16_t wide[64] = {0};
        for (k = 0; cases[i].path[k]; k++) wide[k] = (uint8_t)cases[i].path[k];
        CHECK(aradgate_is_script_pvf_a(cases[i].path) == cases[i].matches);
        CHECK(aradgate_is_script_pvf_w(wide) == cases[i].matches);
    }
    CHECK(!aradgate_is_script_pvf_a(NULL) && !aradgate_is_script_pvf_w(NULL));
}

static void test_signatures(void) {
    static const uint8_t code[] = {0x55, 0x8B, 0xEC, 0x12};
    static const char *const all[] = {
        ARADGATE_SIG_PACKET_BEGIN,    ARADGATE_SIG_PACKET_WRITE_U8, ARADGATE_SIG_PACKET_WRITE_U16,
        ARADGATE_SIG_PACKET_WRITE_U32, ARADGATE_SIG_PACKET_SEND,    ARADGATE_SIG_DECODE_INT,
        ARADGATE_SIG_OPEN_WINDOW,     ARADGATE_SIG_CURSOR_MODE_GET, ARADGATE_SIG_CURSOR_MODE_SET,
        ARADGATE_SIG_ROOM_MOVE,       ARADGATE_SIG_EPIC_ACCEPT_TEST,
    };
    size_t i, k;
    CHECK(aradgate_signature_matches(code, 4, "55 8B ?? 12"));
    CHECK(aradgate_signature_matches(code, 4, "55 8B"));
    CHECK(!aradgate_signature_matches(code, 4, "55 8C"));
    CHECK(!aradgate_signature_matches(code, 3, "55 8B EC 12"));
    CHECK(!aradgate_signature_matches(code, 4, ""));
    CHECK(!aradgate_signature_matches(code, 4, "55 8"));
    CHECK(!aradgate_signature_matches(code, 4, "55 zz"));
    CHECK(aradgate_signature_size("55 ?? EC") == 3);

    for (i = 0; i < sizeof all / sizeof all[0]; i++) {
        uint8_t bytes[64] = {0};
        size_t size = aradgate_signature_size(all[i]);
        CHECK(size > 0 && size <= sizeof bytes && strlen(all[i]) == size * 3 - 1);
        for (k = 0; k < size; k++) {
            unsigned value = 0xA5;
            if (all[i][k * 3] != '?') sscanf(all[i] + k * 3, "%2x", &value);
            bytes[k] = (uint8_t)value;
        }
        CHECK(aradgate_signature_matches(bytes, size, all[i]));
        CHECK(!aradgate_signature_matches(bytes, size - 1, all[i]));
    }
}

static void test_key_edges(void) {
    static const int down[] = {0, 1, 1, 1, 0, 0, 1, 0, 0x8000};
    static const int edge[] = {0, 1, 0, 0, 0, 0, 1, 0, 1};
    uint8_t state = 0;
    size_t i;
    for (i = 0; i < sizeof down / sizeof down[0]; i++) {
        CHECK(aradgate_key_edge(&state, down[i]) == edge[i]);
    }
}

static char g_events[256];

static void event(const char *what) {
    strncat(g_events, what, sizeof g_events - strlen(g_events) - 1);
}

static int a_init(const AradGateExtensionContext *context) {
    CHECK(context->config->config_reload_ms == 1000);
    event("+a ");
    return 0;
}
static void a_tick(const AradGateExtensionContext *context) { (void)context; event("a "); }
static void a_stop(const AradGateExtensionContext *context) { (void)context; event("-a "); }
static int b_init(const AradGateExtensionContext *context) { (void)context; event("+b "); return 0; }
static void b_stop(const AradGateExtensionContext *context) { (void)context; event("-b "); }
static int bad_init(const AradGateExtensionContext *context) { (void)context; event("!bad "); return 1; }
static void bad_call(const AradGateExtensionContext *context) { (void)context; event("BAD "); }

static int g_log_lines;
static void count_log(const char *level, const char *format, ...) {
    (void)level, (void)format;
    g_log_lines++;
}

static void test_extensions(void) {
    static const AradGateExtension a = {"a", a_init, a_tick, a_stop};
    static const AradGateExtension bad = {"bad", bad_init, bad_call, bad_call};
    static const AradGateExtension b = {"b", b_init, NULL, b_stop};
    static const AradGateExtension unnamed = {"", a_init, NULL, NULL};
    static const AradGateExtension no_init = {"x", NULL, a_tick, NULL};
    static const AradGateExtension late = {"late", b_init, NULL, NULL};
    static AradGateExtension many[ARADGATE_MAX_EXTENSIONS];
    static char names[ARADGATE_MAX_EXTENSIONS][8];
    AradGateConfig config;
    AradGateExtensionContext context = {&config, NULL, count_log};
    size_t i;

    aradgate_config_defaults(&config);
    CHECK(aradgate_extensions_init(&context) == 0);
    aradgate_extensions_tick(&context);
    aradgate_extensions_shutdown(&context);

    CHECK(aradgate_extension_register(NULL) == -1);
    CHECK(aradgate_extension_register(&unnamed) == -1);
    CHECK(aradgate_extension_register(&no_init) == -1);
    CHECK(aradgate_extension_register(&a) == 0);
    CHECK(aradgate_extension_register(&a) == -1);
    CHECK(aradgate_extension_register(&bad) == 0);
    CHECK(aradgate_extension_register(&b) == 0);
    CHECK(aradgate_extension_count() == 3);

    aradgate_extensions_tick(&context);
    CHECK(strcmp(g_events, "") == 0);
    CHECK(aradgate_extensions_init(&context) == 2);
    CHECK(aradgate_extensions_init(&context) == 2);
    CHECK(aradgate_extension_register(&late) == -1);
    aradgate_extensions_tick(&context);
    aradgate_extensions_tick(&context);
    aradgate_extensions_shutdown(&context);
    aradgate_extensions_shutdown(&context);
    aradgate_extensions_tick(&context);
    CHECK(strcmp(g_events, "+a !bad +b a a -b -a ") == 0);
    CHECK(g_log_lines == 3);

    g_events[0] = '\0';
    CHECK(aradgate_extensions_init(&context) == 2);
    aradgate_extensions_shutdown(&context);
    CHECK(strcmp(g_events, "+a !bad +b -b -a ") == 0);

    for (i = 3; i < ARADGATE_MAX_EXTENSIONS; i++) {
        snprintf(names[i], sizeof names[i], "n%u", (unsigned)i);
        many[i].name = names[i];
        many[i].init = b_init;
        CHECK(aradgate_extension_register(&many[i]) == 0);
    }
    CHECK(aradgate_extension_register(&late) == -1);
    CHECK(aradgate_extension_count() == ARADGATE_MAX_EXTENSIONS);
}

int main(void) {
#define RUN(test)                                                                        \
    do {                                                                                 \
        int before = g_failures;                                                         \
        test();                                                                          \
        printf("%s %s\n", g_failures == before ? "ok  " : "FAIL", #test);                \
    } while (0)
    RUN(test_defaults);
    RUN(test_launcher_files);
    RUN(test_each_switch);
    RUN(test_lenient_parsing);
    RUN(test_reload);
    RUN(test_optional_sections);
    RUN(test_network_section);
    RUN(test_host_validation);
    RUN(test_host_rewrite);
    RUN(test_write_is_bounded);
    RUN(test_file_locations);
    RUN(test_rfc8439_section_2_3_2_block);
    RUN(test_rfc8439_section_2_4_2_encryption);
    RUN(test_chacha20_random_access);
    RUN(test_pvf_detection);
    RUN(test_pvf_key_parser);
    RUN(test_pvf_file_name);
    RUN(test_signatures);
    RUN(test_key_edges);
    RUN(test_extensions);
    printf("%d checks, %d failed\n", g_checks, g_failures);
    return g_failures != 0;
}

#include "config_ini.h"

#include <stdarg.h>
#include <stdio.h>
#include <string.h>

typedef struct {
    const char *begin;
    const char *end;
} Slice;

static int is_space(char c) {
    return c == ' ' || (c >= '\t' && c <= '\r');
}

static char lower(char c) {
    return c >= 'A' && c <= 'Z' ? (char)(c - 'A' + 'a') : c;
}

static Slice trim(Slice s) {
    while (s.begin < s.end && is_space(*s.begin)) s.begin++;
    while (s.end > s.begin && is_space(s.end[-1])) s.end--;
    return s;
}

static int equals(Slice s, const char *name) {
    size_t i, n = strlen(name);
    if ((size_t)(s.end - s.begin) != n) return 0;
    for (i = 0; i < n; i++) {
        if (lower(s.begin[i]) != name[i]) return 0;
    }
    return 1;
}

static const char *find(Slice s, char c) {
    return s.begin < s.end ? memchr(s.begin, c, (size_t)(s.end - s.begin)) : NULL;
}

static void parse_bool(Slice value, int *out) {
    if (equals(value, "1") || equals(value, "true") || equals(value, "yes") || equals(value, "on")) {
        *out = 1;
    } else if (equals(value, "0") || equals(value, "false") || equals(value, "no") ||
               equals(value, "off")) {
        *out = 0;
    }
}

static int parse_number(Slice value, uint32_t max, int allow_hex, uint32_t *out) {
    uint64_t result = 0;
    unsigned base = 10;
    if (allow_hex && value.end - value.begin > 2 && value.begin[0] == '0' &&
        lower(value.begin[1]) == 'x') {
        base = 16;
        value.begin += 2;
    } else if (value.begin < value.end && *value.begin == '+') {
        value.begin++;
    }
    if (value.begin == value.end) return 0;
    for (; value.begin < value.end; value.begin++) {
        char c = lower(*value.begin);
        unsigned digit;
        if (c >= '0' && c <= '9') digit = (unsigned)(c - '0');
        else if (base == 16 && c >= 'a' && c <= 'f') digit = (unsigned)(c - 'a' + 10);
        else return 0;
        result = result * base + digit;
        if (result > max) return 0;
    }
    *out = (uint32_t)result;
    return 1;
}

static void parse_text(Slice value, char *out, size_t size) {
    const size_t length = (size_t)(value.end - value.begin);
    if (length >= size) return;
    memset(out, 0, size);
    memcpy(out, value.begin, length);
}

static void apply(AradGateConfig *config, Slice section, Slice key, Slice value) {
    uint32_t number;

#define X(section_, key_)                                                                \
    if (equals(section, #section_) && equals(key, #key_)) {                              \
        parse_bool(value, &config->key_);                                                \
        return;                                                                          \
    }
    ARADGATE_SWITCH_LIST(X)
#undef X

    if (equals(section, "general")) {
        if (equals(key, "config_reload_ms") && parse_number(value, UINT32_MAX, 0, &number)) {
            config->config_reload_ms = number;
        }
    } else if (equals(section, "hotkeys")) {
#define X(key_, vk)                                                                      \
    if (equals(key, #key_) && parse_number(value, UINT8_MAX, 0, &number)) {              \
        config->hotkeys.key_ = (uint8_t)number;                                          \
    }
        ARADGATE_HOTKEY_LIST(X)
#undef X
    } else if (equals(section, "network")) {
        if (equals(key, "game_host")) {
            parse_text(value, config->game_host, sizeof config->game_host);
        }
    } else if (equals(section, "rules")) {
        if (!parse_number(value, UINT32_MAX, 0, &number)) return;
        if (number > ARADGATE_RARITY_LIMIT) number = ARADGATE_RARITY_LIMIT;
        if (equals(key, "sell_max_rarity")) config->rules.sell_max_rarity = number;
        if (equals(key, "disassemble_max_rarity")) config->rules.disassemble_max_rarity = number;
    } else if (equals(section, "offsets_override")) {
        if (equals(key, "skip_signature_check")) parse_bool(value, &config->skip_signature_check);
#define X(name, address)                                                                 \
    if (equals(key, #name) && parse_number(value, UINT32_MAX, 1, &number) && number) {   \
        config->offsets.name = number;                                                   \
    }
        ARADGATE_OFFSET_LIST(X)
#undef X
    }
}

const char *aradgate_config_location(AradGateProbe exists, void *context) {
    static const char inside[] = ARADGATE_IN_DATA_DIR(ARADGATE_CONFIG_FILE);
    if (exists(inside, 0, context)) return inside;
    if (exists(ARADGATE_CONFIG_FILE, 0, context)) return ARADGATE_CONFIG_FILE;
    return exists(ARADGATE_DATA_DIR, 1, context) ? inside : ARADGATE_CONFIG_FILE;
}

const char *aradgate_log_location(AradGateProbe exists, void *context) {
    return exists(ARADGATE_DATA_DIR, 1, context) ? ARADGATE_IN_DATA_DIR(ARADGATE_LOG_FILE)
                                                 : ARADGATE_LOG_FILE;
}

void aradgate_config_defaults(AradGateConfig *config) {
    static const AradGateOffsets offsets = ARADGATE_OFFSETS_DEFAULT_INIT;
    memset(config, 0, sizeof *config);
#define X(section, key) config->key = 1;
    ARADGATE_SWITCH_LIST(X)
#undef X
    config->config_reload_ms = 1000;
#define X(key, vk) config->hotkeys.key = vk;
    ARADGATE_HOTKEY_LIST(X)
#undef X
    config->rules.sell_max_rarity = ARADGATE_RARITY_DEFAULT;
    config->rules.disassemble_max_rarity = ARADGATE_RARITY_DEFAULT;
    config->offsets = offsets;
}

void aradgate_config_parse(AradGateConfig *config, const char *text, size_t length) {
    Slice rest = {text, text + length};
    Slice section = {text, text};

    aradgate_config_defaults(config);
    if (length >= 3 && memcmp(text, "\xEF\xBB\xBF", 3) == 0) rest.begin += 3;

    while (rest.begin < rest.end) {
        const char *newline = find(rest, '\n');
        const char *split;
        Slice line = {rest.begin, newline ? newline : rest.end};
        Slice key, value;
        rest.begin = newline ? newline + 1 : rest.end;

        line = trim(line);
        if (line.begin == line.end || *line.begin == ';' || *line.begin == '#') continue;
        if (*line.begin == '[') {
            line.begin++;
            split = find(line, ']');
            section.begin = line.begin;
            section.end = split ? split : line.end;
            section = trim(section);
            continue;
        }
        split = find(line, '=');
        if (!split) continue;
        key.begin = line.begin;
        key.end = split;
        value.begin = split + 1;
        value.end = line.end;
        for (split = value.begin; split + 1 < value.end; split++) {
            if (split[0] == ' ' && split[1] == ';') {
                value.end = split;
                break;
            }
        }
        apply(config, section, trim(key), trim(value));
    }
}

typedef struct {
    char *out;
    size_t size;
    size_t length;
} Writer;

#if defined(__GNUC__)
__attribute__((format(printf, 2, 3)))
#endif
static void
put(Writer *w, const char *format, ...) {
    va_list args;
    int n;
    size_t room = w->length < w->size ? w->size - w->length : 0;
    va_start(args, format);
    n = vsnprintf(room ? w->out + w->length : NULL, room, format, args);
    va_end(args);
    if (n > 0) w->length += (size_t)n;
}

size_t aradgate_config_write(const AradGateConfig *config, char *out, size_t size) {
    Writer w = {out, size, 0};
    AradGateConfig defaults;
    aradgate_config_defaults(&defaults);
    if (size) out[0] = '\0';

    put(&w, "[general]\r\n");
#define X(section, key)                                                                  \
    if (strcmp(#section, "general") == 0) put(&w, #key "=%d\r\n", config->key != 0);
    ARADGATE_SWITCH_LIST(X)
#undef X
    put(&w, "config_reload_ms=%lu\r\n", (unsigned long)config->config_reload_ms);

    put(&w, "\r\n[features]\r\n");
#define X(section, key)                                                                  \
    if (strcmp(#section, "features") == 0) put(&w, #key "=%d\r\n", config->key != 0);
    ARADGATE_SWITCH_LIST(X)
#undef X

    put(&w, "\r\n[hotkeys]\r\n"
            "; Windows Virtual-Key codes (e.g. VK_F1=112 .. VK_F8=119), 0 = unset\r\n");
#define X(key, vk) put(&w, #key "=%d\r\n", config->hotkeys.key);
    ARADGATE_HOTKEY_LIST(X)
#undef X
    put(&w, "; skip_room uses ALT + Arrow keys (Up/Down/Left/Right) inside dungeon\r\n");

    if (config->game_host[0]) {
        put(&w, "\r\n[network]\r\ngame_host=%s\r\n", config->game_host);
    }
    if (memcmp(&config->rules, &defaults.rules, sizeof config->rules) != 0) {
        put(&w, "\r\n[rules]\r\nsell_max_rarity=%lu\r\ndisassemble_max_rarity=%lu\r\n",
            (unsigned long)config->rules.sell_max_rarity,
            (unsigned long)config->rules.disassemble_max_rarity);
    }
    if (config->skip_signature_check ||
        memcmp(&config->offsets, &defaults.offsets, sizeof config->offsets) != 0) {
        put(&w, "\r\n[offsets_override]\r\n");
        if (config->skip_signature_check) put(&w, "skip_signature_check=1\r\n");
#define X(name, address)                                                                 \
    if (config->offsets.name != defaults.offsets.name) {                                 \
        put(&w, #name "=0x%08lX\r\n", (unsigned long)config->offsets.name);              \
    }
        ARADGATE_OFFSET_LIST(X)
#undef X
    }
    return w.length;
}

uint32_t aradgate_config_reload_interval(const AradGateConfig *config) {
    if (config->config_reload_ms < 200) return 200;
    if (config->config_reload_ms > 60000) return 60000;
    return config->config_reload_ms;
}

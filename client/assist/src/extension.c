#include "extension.h"

#include <string.h>

static struct {
    const AradGateExtension *extension;
    int running;
} g_slots[ARADGATE_MAX_EXTENSIONS];
static size_t g_count;
static int g_started;

int aradgate_extension_register(const AradGateExtension *extension) {
    size_t i;
    if (g_started || g_count == ARADGATE_MAX_EXTENSIONS) return -1;
    if (!extension || !extension->name || !extension->name[0] || !extension->init) return -1;
    for (i = 0; i < g_count; i++) {
        if (strcmp(g_slots[i].extension->name, extension->name) == 0) return -1;
    }
    g_slots[g_count].extension = extension;
    g_slots[g_count].running = 0;
    g_count++;
    return 0;
}

size_t aradgate_extension_count(void) {
    return g_count;
}

size_t aradgate_extensions_init(const AradGateExtensionContext *context) {
    size_t i, running = 0;
    for (i = 0; i < g_count; i++) {
        if (!g_started) {
            g_slots[i].running = g_slots[i].extension->init(context) == 0;
            if (context->log) {
                context->log(g_slots[i].running ? "info" : "warn", "extension %s: %s",
                             g_slots[i].extension->name,
                             g_slots[i].running ? "started" : "init failed, disabled");
            }
        }
        running += (size_t)g_slots[i].running;
    }
    g_started = 1;
    return running;
}

void aradgate_extensions_tick(const AradGateExtensionContext *context) {
    size_t i;
    for (i = 0; i < g_count; i++) {
        if (g_slots[i].running && g_slots[i].extension->tick) {
            g_slots[i].extension->tick(context);
        }
    }
}

void aradgate_extensions_shutdown(const AradGateExtensionContext *context) {
    size_t i;
    for (i = g_count; i-- > 0;) {
        if (g_slots[i].running && g_slots[i].extension->shutdown) {
            g_slots[i].extension->shutdown(context);
        }
        g_slots[i].running = 0;
    }
    g_started = 0;
}

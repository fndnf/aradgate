#ifndef ARADGATE_EXTENSION_H
#define ARADGATE_EXTENSION_H

#include "config_ini.h"

#define ARADGATE_MAX_EXTENSIONS 16

typedef struct {
    const AradGateConfig *config;
    void *game_window;
    void (*log)(const char *level, const char *format, ...);
} AradGateExtensionContext;

typedef struct {
    const char *name;
    int (*init)(const AradGateExtensionContext *context);
    void (*tick)(const AradGateExtensionContext *context);
    void (*shutdown)(const AradGateExtensionContext *context);
} AradGateExtension;

int aradgate_extension_register(const AradGateExtension *extension);
size_t aradgate_extension_count(void);

size_t aradgate_extensions_init(const AradGateExtensionContext *context);
void aradgate_extensions_tick(const AradGateExtensionContext *context);
void aradgate_extensions_shutdown(const AradGateExtensionContext *context);

#endif

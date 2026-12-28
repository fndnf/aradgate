#ifndef ARADGATE_HOST_REDIRECT_H
#define ARADGATE_HOST_REDIRECT_H

#define ARADGATE_GAME_HOST_ENV "ARADGATE_GAME_HOST"
#define ARADGATE_ORIGINAL_HOST "start.dnf.tw"

int aradgate_host_valid(const char *host);
int aradgate_host_should_redirect(const char *name);
const char *aradgate_host_rewrite(const char *name, const char *target);

#ifdef _WIN32
#include <windows.h>

/* Runs in DllMain under the loader lock: must not load libraries or wait. The hooks need
 * this DLL to stay loaded. */
void aradgate_host_redirect_init(HMODULE self);

const char *aradgate_host_redirect_target(void); /* NULL if nothing is redirected */
int aradgate_host_redirect_hooked(void);
int aradgate_host_redirect_used(void);
#endif

#endif

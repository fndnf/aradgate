#ifndef ARADGATE_PVF_CRYPTO_H
#define ARADGATE_PVF_CRYPTO_H

#include <stddef.h>
#include <stdint.h>

#define ARADGATE_PVF_KEY_ENV "ARADGATE_PVF_KEY"
#define ARADGATE_PVF_KEY_TEXT_LENGTH (64 + 1 + 24)

typedef struct {
    uint8_t key[32];
    uint8_t nonce[12];
} AradGatePvfKey;

int aradgate_pvf_key_parse(const char *text, AradGatePvfKey *out);

void aradgate_chacha20_block(const AradGatePvfKey *key, uint32_t counter, uint8_t out[64]);

void aradgate_chacha20_xor(const AradGatePvfKey *key, uint64_t offset, uint8_t *data,
                           size_t length);

typedef enum {
    ARADGATE_PVF_PLAIN,
    ARADGATE_PVF_ENCRYPTED,
    ARADGATE_PVF_UNKNOWN
} AradGatePvfKind;

AradGatePvfKind aradgate_pvf_detect(const AradGatePvfKey *key, const uint8_t header[4]);

int aradgate_is_script_pvf_a(const char *path);
int aradgate_is_script_pvf_w(const uint16_t *path);

#ifdef _WIN32

enum {
    ARADGATE_PVF_STATUS_KEY = 1,
    ARADGATE_PVF_STATUS_BAD_KEY = 2,
    ARADGATE_PVF_STATUS_HOOKED = 4,
    ARADGATE_PVF_STATUS_NOT_HOOKED = 8,
    ARADGATE_PVF_STATUS_OPEN_PLAIN = 16,
    ARADGATE_PVF_STATUS_OPEN_ENCRYPTED = 32,
    ARADGATE_PVF_STATUS_OPEN_MISMATCH = 64,
    ARADGATE_PVF_STATUS_FULL = 128
};

/* Runs in DllMain under the loader lock: must not load libraries or wait. Hooks need
 * this DLL to stay loaded, hence `may_hook`. */
void aradgate_pvf_crypto_init(int may_hook);

void aradgate_pvf_crypto_detach(void);

unsigned aradgate_pvf_crypto_status(void);

#endif

#endif

#include <stdio.h>
#include <string.h>
#include <winsock2.h>
#include <ws2tcpip.h>
#include <windows.h>

#include "host_redirect.h"
#include "pvf_crypto.h"

__declspec(dllimport) const void *__stdcall ijlGetLibVersion(void);

#define KEY_TEXT "000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f:0102030405060708090a0b0c"
#define BAD_TEXT "ff0102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f:0102030405060708090a0b0c"
#define SIZE 20000

static int g_checks, g_failures;
static uint8_t g_expected[SIZE];

#define CHECK(condition)                                                                 \
    do {                                                                                 \
        g_checks++;                                                                      \
        if (!(condition)) {                                                              \
            g_failures++;                                                                \
            printf("%s:%d: failed: %s (error %lu)\n", __func__, __LINE__, #condition,    \
                   GetLastError());                                                      \
        }                                                                                \
    } while (0)

static void make_plain(uint8_t *out) {
    size_t i;
    for (i = 0; i < SIZE; i++) out[i] = (uint8_t)(i * 7 + i / 251);
    out[0] = 0x24, out[1] = out[2] = out[3] = 0;
}

static void write_file(const char *name, const uint8_t *data) {
    FILE *file = fopen(name, "wb");
    CHECK(file != NULL);
    if (!file) return;
    CHECK(fwrite(data, 1, SIZE, file) == SIZE);
    fclose(file);
}

static void read_and_compare(HANDLE file, DWORD offset, DWORD size) {
    static uint8_t data[SIZE];
    DWORD read = 0;
    CHECK(ReadFile(file, data, size, &read, NULL) && read == size);
    CHECK(memcmp(data, g_expected + offset, size) == 0);
}

static void use_file(HANDLE file) {
    CHECK(file != INVALID_HANDLE_VALUE);
    read_and_compare(file, 0, 4);
    read_and_compare(file, 4, 61);
    read_and_compare(file, 65, 5000);
    CHECK(SetFilePointer(file, 12345, NULL, FILE_BEGIN) == 12345);
    read_and_compare(file, 12345, SIZE - 12345);
    {
        uint8_t byte;
        DWORD read = 9;
        CHECK(ReadFile(file, &byte, 1, &read, NULL) && read == 0);
    }
}

static void test_synchronous(void) {
    HANDLE file, other;
    static uint8_t raw[SIZE];
    DWORD read;
    SetLastError(1234);
    file = CreateFileA("Script.pvf", GENERIC_READ, FILE_SHARE_READ, NULL, OPEN_EXISTING, 0, NULL);
    use_file(file);
    other = CreateFileW(L".\\SCRIPT.PVF", GENERIC_READ, FILE_SHARE_READ, NULL, OPEN_EXISTING, 0,
                        NULL);
    use_file(other);
    CHECK(CloseHandle(other));
    CHECK(SetFilePointer(file, 100, NULL, FILE_BEGIN) == 100);
    read_and_compare(file, 100, 300);
    CHECK(CloseHandle(file));

    file = CreateFileA("other.bin", GENERIC_READ, FILE_SHARE_READ, NULL, OPEN_EXISTING, 0, NULL);
    CHECK(ReadFile(file, raw, SIZE, &read, NULL) && read == SIZE);
    make_plain(g_expected);
    CHECK(memcmp(raw, g_expected, SIZE) == 0);
    CHECK(CloseHandle(file));
}

static void test_positioned(DWORD flags) {
    static uint8_t data[8192] __attribute__((aligned(4096)));
    HANDLE file = CreateFileA("Script.pvf", GENERIC_READ, FILE_SHARE_READ, NULL, OPEN_EXISTING, flags,
                              NULL);
    OVERLAPPED at;
    DWORD read = 0;
    BOOL ok;
    CHECK(file != INVALID_HANDLE_VALUE);
    memset(&at, 0, sizeof at);
    at.hEvent = CreateEventW(NULL, FALSE, FALSE, NULL);
    at.Offset = 4096;
    ok = ReadFile(file, data, 8192, flags & FILE_FLAG_OVERLAPPED ? NULL : &read, &at);
    CHECK(ok || GetLastError() == ERROR_IO_PENDING);
    CHECK(WaitForSingleObject(at.hEvent, 5000) == WAIT_OBJECT_0);
    CHECK(GetOverlappedResult(file, &at, &read, FALSE) && read == 8192);
    CHECK(memcmp(data, g_expected + 4096, 8192) == 0);
    CloseHandle(at.hEvent);
    CloseHandle(file);
}

static void test_c_runtime(void) {
    static uint8_t data[SIZE];
    FILE *file = fopen("Script.pvf", "rb");
    CHECK(file != NULL);
    if (!file) return;
    CHECK(fread(data, 1, SIZE, file) == SIZE && memcmp(data, g_expected, SIZE) == 0);
    CHECK(fseek(file, 7777, SEEK_SET) == 0);
    CHECK(fread(data, 1, 3333, file) == 3333 && memcmp(data, g_expected + 7777, 3333) == 0);
    fclose(file);
}

static void test_many_handles(void) {
    HANDLE files[16];
    int i;
    for (i = 0; i < 16; i++) {
        files[i] = CreateFileA("Script.pvf", GENERIC_READ, FILE_SHARE_READ, NULL, OPEN_EXISTING, 0, NULL);
    }
    for (i = 15; i >= 0; i--) use_file(files[i]);
    for (i = 0; i < 16; i++) CloseHandle(files[i]);
}

static int child(int expect_raw) {
    char value[128];
    CHECK(ijlGetLibVersion() != NULL);
    CHECK(GetEnvironmentVariableA(ARADGATE_PVF_KEY_ENV, value, sizeof value) == 0);
    make_plain(g_expected);
    if (expect_raw) {
        AradGatePvfKey key;
        aradgate_pvf_key_parse(KEY_TEXT, &key);
        aradgate_chacha20_xor(&key, 0, g_expected, SIZE);
    }
    test_c_runtime();
    test_many_handles();
    test_positioned(0);
    test_positioned(FILE_FLAG_OVERLAPPED);
    test_positioned(FILE_FLAG_OVERLAPPED | FILE_FLAG_NO_BUFFERING);
    test_positioned(FILE_FLAG_NO_BUFFERING);
    test_synchronous();
    printf("  %d checks, %d failed\n", g_checks, g_failures);
    fflush(stdout);
    return g_failures;
}

/* 203.0.113.7 is reserved for documentation and resolves without any network. */
#define TEST_HOST "203.0.113.7"

static int host_child(int redirected) {
    WSADATA data;
    const struct hostent *entry;
    struct addrinfo hints, *info = NULL;
    memset(&hints, 0, sizeof hints);
    hints.ai_flags = AI_NUMERICHOST;
    CHECK(ijlGetLibVersion() != NULL);
    CHECK(WSAStartup(MAKEWORD(2, 2), &data) == 0);
    CHECK((getaddrinfo("Start.dnf.tw.", "80", &hints, &info) == 0) == redirected);
    if (info) {
        const struct sockaddr_in *address = (const struct sockaddr_in *)info->ai_addr;
        CHECK(strcmp(inet_ntoa(address->sin_addr), TEST_HOST) == 0);
        CHECK(ntohs(address->sin_port) == 80);
        freeaddrinfo(info);
    }
    if (redirected) {
        entry = gethostbyname("start.dnf.tw");
        CHECK(entry && strcmp(inet_ntoa(*(struct in_addr *)entry->h_addr_list[0]), TEST_HOST) == 0);
    }
    entry = gethostbyname("127.0.0.1");
    CHECK(entry && strcmp(inet_ntoa(*(struct in_addr *)entry->h_addr_list[0]), "127.0.0.1") == 0);
    WSACleanup();
    printf("  %d checks, %d failed\n", g_checks, g_failures);
    fflush(stdout);
    return g_failures;
}

static void write_ini(const char *host) {
    FILE *file = fopen("aradgate_assist.ini", "wb");
    CHECK(file != NULL);
    if (!file) return;
    fprintf(file, "[network]\r\ngame_host=%s\r\n", host);
    fclose(file);
}

static void run(const char *name, const char *mode, const char *key) {
    char exe[MAX_PATH], command[MAX_PATH + 16];
    STARTUPINFOA startup;
    PROCESS_INFORMATION process;
    DWORD code = 1;
    printf("%s\n", name);
    fflush(stdout);
    memset(&startup, 0, sizeof startup);
    startup.cb = sizeof startup;
    GetModuleFileNameA(NULL, exe, sizeof exe);
    snprintf(command, sizeof command, "\"%s\" %s", exe, mode);
    SetEnvironmentVariableA(ARADGATE_PVF_KEY_ENV, key);
    SetEnvironmentVariableA("ARADGATE_ASSIST", "off");
    CHECK(CreateProcessA(NULL, command, NULL, NULL, FALSE, 0, NULL, NULL, &startup, &process));
    SetEnvironmentVariableA(ARADGATE_PVF_KEY_ENV, NULL);
    WaitForSingleObject(process.hProcess, INFINITE);
    GetExitCodeProcess(process.hProcess, &code);
    CHECK(code == 0);
}

int main(int argc, char **argv) {
    static uint8_t plain[SIZE], cipher[SIZE];
    AradGatePvfKey key;
    if (argc > 1 && strcmp(argv[1], "redirected") == 0) return host_child(1);
    if (argc > 1 && strcmp(argv[1], "direct") == 0) return host_child(0);
    if (argc > 1) return child(strcmp(argv[1], "raw") == 0);

    make_plain(plain);
    memcpy(cipher, plain, SIZE);
    aradgate_pvf_key_parse(KEY_TEXT, &key);
    aradgate_chacha20_xor(&key, 0, cipher, SIZE);
    write_file("other.bin", plain);

    write_file("Script.pvf", cipher);
    run("encrypted file, right key", "plain", KEY_TEXT);
    run("encrypted file, wrong key", "raw", BAD_TEXT);
    run("encrypted file, malformed key", "raw", "123");
    run("encrypted file, no key", "raw", NULL);
    write_file("Script.pvf", plain);
    run("plain file, with key", "plain", KEY_TEXT);
    run("plain file, no key", "plain", NULL);
    remove("Script.pvf");
    remove("other.bin");

    run("no game host", "direct", NULL);
    write_ini(TEST_HOST);
    run("game host from the INI file", "redirected", NULL);
    write_ini("bad host");
    run("invalid game host", "direct", NULL);
    SetEnvironmentVariableA(ARADGATE_GAME_HOST_ENV, TEST_HOST);
    run("game host from the environment", "redirected", NULL);
    SetEnvironmentVariableA(ARADGATE_GAME_HOST_ENV, NULL);
    remove("aradgate_assist.ini");
    printf(g_failures ? "FAILED\n" : "all passed\n");
    return g_failures != 0;
}
